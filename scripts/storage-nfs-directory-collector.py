#!/usr/bin/env python3
"""Bounded, read-only directory accounting for node_exporter's textfile collector.

Only direct child directories of explicitly configured NFS exports are scanned.
Kubernetes identities are resolved by OpsHub from authorized PVC/PV bindings;
this host collector needs no Kubernetes credentials and never reads file contents.
"""
import argparse
import fcntl
import json
import os
from pathlib import Path
import stat
import subprocess
import tempfile
import time


STATUS = {"ok": 0, "timeout": 1, "permission_denied": 2, "missing": 3,
          "replaced": 4, "io_error": 5, "budget_exhausted": 6}


def atomic_write(path, content, mode=0o644):
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    fd, temporary = tempfile.mkstemp(prefix="." + path.name, dir=path.parent)
    try:
        with os.fdopen(fd, "w") as stream:
            stream.write(content)
            stream.flush()
            os.fsync(stream.fileno())
        os.chmod(temporary, mode)
        os.replace(temporary, path)
    finally:
        if os.path.exists(temporary):
            os.unlink(temporary)


def directory_identity(info):
    return f"{info.st_dev}:{info.st_ino}"


def measure(path, timeout):
    """Hold the directory inode while du runs; never follow child symlinks."""
    fd = None
    try:
        fd = os.open(path, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
        identity = directory_identity(os.fstat(fd))
        result = subprocess.run(
            ["du", "--summarize", "--block-size=1", "--one-file-system",
             "--dereference-args", "--", f"/proc/self/fd/{fd}"],
            pass_fds=(fd,), capture_output=True, timeout=timeout,
            env={**os.environ, "LC_ALL": "C"}, check=False)
        if result.returncode:
            return None, identity, "permission_denied" if b"Permission denied" in result.stderr else "io_error"
        current = os.stat(path, follow_symlinks=False)
        if not stat.S_ISDIR(current.st_mode) or directory_identity(current) != identity:
            return None, identity, "replaced"
        used = int(result.stdout.split(b"\t", 1)[0])
        if used < 0:
            raise ValueError("negative directory usage")
        return used, identity, "ok"
    except subprocess.TimeoutExpired:
        return None, None, "timeout"
    except PermissionError:
        return None, None, "permission_denied"
    except FileNotFoundError:
        return None, None, "missing"
    except (OSError, ValueError):
        return None, None, "io_error"
    finally:
        if fd is not None:
            os.close(fd)


def collect(config, previous, measure_fn=measure, monotonic=time.monotonic, now=time.time):
    deadline = monotonic() + config.get("cycle_timeout_seconds", 600)
    entries = {}
    for export in config["exports"]:
        root = Path(export["local_path"])
        if not root.is_absolute() or root.is_symlink() or root.resolve() != root:
            raise ValueError("export local_path must be an absolute, canonical directory")
        server = str(export["server"])
        export_path = str(export["export_path"]).rstrip("/")
        if not export_path.startswith("/") or not server:
            raise ValueError("server and absolute export_path are required")
        with os.scandir(root) as children:
            paths = sorted((Path(child.path) for child in children if child.is_dir(follow_symlinks=False)))
        if len(paths) > config.get("max_directories", 1000):
            raise ValueError("export exceeds configured directory budget")
        # Oldest observations first, so a cycle budget cannot starve later paths.
        paths.sort(key=lambda p: previous.get(server + "\n" + export_path + "/" + p.name, {}).get("last_success", 0))
        for path in paths:
            remote_path = export_path + "/" + path.name
            key = server + "\n" + remote_path
            identity = directory_identity(path.stat(follow_symlinks=False))
            old = previous.get(key, {})
            entry = {"server": server, "path": remote_path, "identity": identity}
            if old.get("identity") == identity:
                for field in ("used", "last_success"):
                    if field in old:
                        entry[field] = old[field]
            remaining = deadline - monotonic()
            if remaining <= 0:
                status = "budget_exhausted"
            else:
                used, measured_identity, status = measure_fn(str(path), min(remaining, config.get("directory_timeout_seconds", 60)))
                if status == "ok" and measured_identity == identity:
                    entry.update(used=used, last_success=int(now()))
                elif status == "ok":
                    status = "replaced"
                if status in ("replaced", "missing"):
                    entry.pop("used", None)
                    entry.pop("last_success", None)
            entry["status"] = STATUS[status]
            entries[key] = entry
    # Removed/renamed directories are absent from the next atomic snapshot.
    return entries


def render(entries):
    fields = {
        "used_bytes": ("used", "Allocated disk bytes in this NFS directory; not a quota or filesystem total."),
        "last_success_timestamp_seconds": ("last_success", "Unix time of the last complete directory scan."),
        "scan_status": ("status", "Last scan: 0 success, 1 timeout, 2 permission, 3 missing, 4 replaced, 5 I/O error, 6 cycle budget."),
    }
    lines = []
    for suffix, (field, help_text) in fields.items():
        metric = "opshub_nfs_directory_" + suffix
        lines.extend([f"# HELP {metric} {help_text}", f"# TYPE {metric} gauge"])
        for key in sorted(entries):
            entry = entries[key]
            if field in entry:
                labels = ",".join(f"{k}={json.dumps(v, ensure_ascii=False)}" for k, v in
                                  (("nfs_server", entry["server"]), ("nfs_path", entry["path"])))
                lines.append(f"{metric}{{{labels}}} {entry[field]}")
    return "\n".join(lines) + "\n"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--config", required=True)
    args = parser.parse_args()
    config = json.loads(Path(args.config).read_text())
    state_path = Path(config["state_file"])
    state_path.parent.mkdir(parents=True, exist_ok=True)
    with open(str(state_path) + ".lock", "w") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        previous = json.loads(state_path.read_text()) if state_path.exists() else {}
        entries = collect(config, previous)
        atomic_write(state_path, json.dumps(entries), mode=0o600)
        atomic_write(config["metrics_file"], render(entries))
        print(json.dumps({"directories": len(entries), "collected": sum(v["status"] == 0 for v in entries.values()),
                          "failed": sum(v["status"] != 0 for v in entries.values())}))


if __name__ == "__main__":
    main()
