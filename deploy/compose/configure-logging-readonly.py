#!/usr/bin/env python3
"""Provision an existing Loki Service connection's dedicated Kubernetes identity.

Run with Python 3 and kubectl on an administrator's machine. Only the generated
ServiceAccount credential is written to the output directory; the administrator's
kubeconfig is never copied. No OpsHub database or Loki data is modified.
"""

import argparse
import base64
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import time
from urllib.parse import urlsplit


SCHEMA = "capability-readonly-executors/v1"
MOUNT = "/run/secrets/opshub/capability-readonly"
MANAGER = "opshub-logging-readonly"


def kubectl(config, context, args, document=None):
    command = ["kubectl", "--kubeconfig", str(config), "--request-timeout=15s"]
    if context:
        command += ["--context", context]
    result = subprocess.run(
        command + args, input=json.dumps(document) if document else None,
        text=True, capture_output=True, timeout=30, check=False,
    )
    if result.returncode:
        # kubectl errors can contain a submitted Secret or kubeconfig. Do not echo them.
        raise ValueError("kubectl operation failed; check API connectivity, context and administrator permissions")
    return result.stdout


def private_json(path, data):
    if path.is_symlink():
        raise ValueError("refusing a symbolic-link output file")
    descriptor, temporary = tempfile.mkstemp(prefix=".readonly-", dir=path.parent)
    try:
        with os.fdopen(descriptor, "w") as output:
            os.fchmod(output.fileno(), 0o600)
            json.dump(data, output, indent=2)
            output.write("\n")
            output.flush()
            os.fsync(output.fileno())
        os.replace(temporary, path)
    finally:
        if os.path.exists(temporary):
            os.unlink(temporary)


def objects_for(namespace, name, service, port):
    role_name = name + "-" + namespace
    subject = {"kind": "ServiceAccount", "name": name, "namespace": namespace}

    def resource(kind, object_name, namespaced=True, **fields):
        metadata = {"name": object_name, "labels": {"app.kubernetes.io/managed-by": MANAGER}}
        if namespaced:
            metadata["namespace"] = namespace
        return {
            "apiVersion": "v1" if kind in ("ServiceAccount", "Secret") else "rbac.authorization.k8s.io/v1",
            "kind": kind, "metadata": metadata, **fields,
        }

    account = resource("ServiceAccount", name, automountServiceAccountToken=False)
    cluster_role = resource("ClusterRole", role_name, False, rules=[{
        "apiGroups": [""], "resources": ["namespaces"],
        "resourceNames": ["kube-system"], "verbs": ["get"],
    }])
    cluster_binding = resource("ClusterRoleBinding", role_name, False, subjects=[subject], roleRef={
        "apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": role_name,
    })
    role = resource("Role", name, rules=[{
        "apiGroups": [""], "resources": ["services/proxy"],
        "resourceNames": [f"{service}:{port}", f"http:{service}:{port}"], "verbs": ["get"],
    }])
    binding = resource("RoleBinding", name, subjects=[subject], roleRef={
        "apiGroup": "rbac.authorization.k8s.io", "kind": "Role", "name": name,
    })
    secret = resource("Secret", name + "-token", type="kubernetes.io/service-account-token")
    secret["metadata"]["annotations"] = {"kubernetes.io/service-account.name": name}
    return [account, cluster_role, cluster_binding, role, binding, secret]


def configure(args, directory):
    admin = lambda argv, document=None: kubectl(args.kubeconfig, args.context, argv, document)
    registry_path = directory / "executors.json"
    if registry_path.is_symlink():
        raise ValueError("refusing a symbolic-link registry")
    registry = json.loads(registry_path.read_text()) if registry_path.exists() else {"schemaVersion": SCHEMA, "executors": []}
    if registry.get("schemaVersion") != SCHEMA or not isinstance(registry.get("executors"), list):
        raise ValueError("existing registry has an unsupported schema; it was not overwritten")
    entries = registry["executors"]
    ids = [entry["clusterId"] for entry in entries]
    if len(set(ids)) != len(ids):
        raise ValueError("existing registry contains duplicate cluster IDs")

    raw = json.loads(admin(["config", "view", "--raw", "--minify", "--flatten", "-o", "json"]))
    cluster = raw["clusters"][0]["cluster"]
    api_server = args.api_server or cluster["server"]
    parsed = urlsplit(api_server)
    if (parsed.scheme != "https" or not parsed.hostname or parsed.username or parsed.password
            or parsed.path not in ("", "/") or parsed.query or parsed.fragment
            or cluster.get("insecure-skip-tls-verify") or cluster.get("proxy-url")):
        raise ValueError("the API server must use HTTPS with a trusted embedded CA and no proxy override")
    ca = cluster["certificate-authority-data"]
    ca_hash = hashlib.sha256(base64.b64decode(ca, validate=True)).hexdigest()
    uid = json.loads(admin(["get", "namespace", "kube-system", "-o", "json"]))["metadata"]["uid"]
    service = json.loads(admin(["-n", args.namespace, "get", "service", args.service, "-o", "json"]))
    if not any(p.get("port") == args.port and p.get("protocol", "TCP") == "TCP" for p in service["spec"]["ports"]):
        raise ValueError("the selected Service does not expose the requested TCP port")

    name = f"opshub-loki-reader-{args.cluster_id}"
    executor_ref = f"kubeconfig://opshub-logging/{uid}/{args.cluster_id}"
    target = {"namespace": args.namespace, "name": args.service, "port": str(args.port)}
    previous = next((entry for entry in entries if entry["clusterId"] == args.cluster_id), None)
    if previous and any(previous.get(key) != expected for key, expected in {
        "clusterUid": uid, "apiServer": api_server, "caSha256": ca_hash,
        "executorRef": executor_ref, "context": name, "lokiServices": [target],
    }.items()):
        raise ValueError("clusterId is already registered with a different identity or Loki target; existing configuration was preserved")

    objects = objects_for(args.namespace, name, args.service, args.port)
    # Check ownership of every object before performing the first write.
    for item in objects:
        metadata = item["metadata"]
        flags = ["-n", metadata["namespace"]] if "namespace" in metadata else []
        existing = admin(flags + ["get", item["kind"], metadata["name"], "--ignore-not-found=true", "-o", "json"])
        if existing and json.loads(existing).get("metadata", {}).get("labels", {}).get("app.kubernetes.io/managed-by") != MANAGER:
            raise ValueError("a required Kubernetes object already exists and is not managed by this helper")
    for item in objects:
        admin(["apply", "-f", "-"], item)

    for _ in range(30):
        secret = json.loads(admin(["-n", args.namespace, "get", "secret", name + "-token", "-o", "json"]))
        if secret.get("data", {}).get("token"):
            break
        time.sleep(1)
    else:
        raise ValueError("the ServiceAccount token was not populated; check the Kubernetes token controller")
    token = base64.b64decode(secret["data"]["token"], validate=True).decode()
    if not token or token.strip() != token or "\n" in token or "\r" in token:
        raise ValueError("invalid ServiceAccount token")
    version = "token-" + hashlib.sha256(token.encode()).hexdigest()[:16]
    filename = f"cluster-{args.cluster_id}-{version}.kubeconfig.json"
    observer_cluster = {"server": api_server, "certificate-authority-data": ca}
    if cluster.get("tls-server-name"):
        observer_cluster["tls-server-name"] = cluster["tls-server-name"]
    config = {
        "apiVersion": "v1", "kind": "Config", "current-context": name,
        "clusters": [{"name": name, "cluster": observer_cluster}],
        "contexts": [{"name": name, "context": {"cluster": name, "user": name}}],
        "users": [{"name": name, "user": {"token": token}}],
    }
    # Versioned credential files let registry replacement be atomic across rotation.
    private_json(directory / filename, config)
    observer = lambda argv: kubectl(directory / filename, None, argv)
    observed_uid = json.loads(observer(["get", "namespace", "kube-system", "-o", "json"]))["metadata"]["uid"]
    if observed_uid != uid:
        raise ValueError("the read-only identity reached a different cluster")
    proxy = f"/api/v1/namespaces/{args.namespace}/services/{args.service}:{args.port}/proxy"
    observer(["get", "--raw", proxy + "/ready"])
    labels = json.loads(observer(["get", "--raw", proxy + "/loki/api/v1/labels"]))
    if labels.get("status") != "success" or not isinstance(labels.get("data"), list):
        raise ValueError("Loki did not return a valid labels response")
    entry = dict(previous or {})
    entry.update({
        "clusterId": args.cluster_id, "clusterUid": uid, "executorRef": executor_ref,
        "credentialVersion": version, "kubeconfigPath": f"{MOUNT}/{filename}", "context": name,
        "apiServer": api_server, "caSha256": ca_hash, "lokiServices": [target],
    })
    registry["executors"] = [entry if e["clusterId"] == args.cluster_id else e for e in entries]
    if previous is None:
        registry["executors"].append(entry)
    private_json(registry_path, registry)
    print(f"Configured clusterId={args.cluster_id}, Loki={args.namespace}/{args.service}:{args.port}.")
    print(f"Credential directory: {directory} (files 0600). Transfer this directory through your secure deployment channel.")
    print("Set OPSHUB_CAPABILITY_READONLY_DIR to that host directory and OPSHUB_CAPABILITY_READONLY_REQUIRED=true.")
    logging_ids = sorted(entry["clusterId"] for entry in registry["executors"] if entry.get("lokiServices"))
    print("Set OPSHUB_LOGGING_REQUIRED_CLUSTER_IDS=" + ",".join(str(value) for value in logging_ids) + " to check every intended logging cluster before deployment.")
    print("Deploy the matching backend image, then test and save the connection in OpsHub. Restart the backend after credential updates.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--kubeconfig", required=True, help="administrator kubeconfig used only for provisioning")
    parser.add_argument("--context", help="explicit administrator kubeconfig context")
    parser.add_argument("--cluster-id", required=True, type=int, help="cluster ID in the target OpsHub database")
    parser.add_argument("--namespace", required=True, help="existing Loki namespace")
    parser.add_argument("--service", required=True, help="existing Loki Service")
    parser.add_argument("--port", type=int, default=3100)
    parser.add_argument("--api-server", help="HTTPS API address reachable from the OpsHub deployment node")
    parser.add_argument("--output-dir", default=os.environ.get("OPSHUB_CAPABILITY_READONLY_DIR", "/etc/opshub/capability-readonly"))
    args = parser.parse_args()
    if not 0 < args.cluster_id < 2**64 or not 0 < args.port <= 65535:
        parser.error("cluster ID and port must be positive and in range")
    for value in (args.namespace, args.service):
        if len(value) > 63 or re.fullmatch(r"[a-z0-9]([-a-z0-9]*[a-z0-9])?", value) is None:
            parser.error("namespace and Service must be DNS labels")
    directory = Path(args.output_dir)
    if not directory.is_absolute() or directory.is_symlink():
        parser.error("output directory must be an absolute, non-symlink path outside the repository")
    repository = Path(__file__).resolve().parents[2]
    if directory.resolve() == repository or repository in directory.resolve().parents:
        parser.error("credentials must be stored outside the repository or deployment bundle")
    os.umask(0o077)
    directory.mkdir(parents=True, exist_ok=True, mode=0o700)
    if directory.stat().st_mode & 0o077:
        parser.error("output directory must have mode 0700")
    with open(directory / ".configure.lock", "a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        configure(args, directory)


if __name__ == "__main__":
    try:
        main()
    except (ValueError, KeyError, TypeError, IndexError, OSError, subprocess.SubprocessError) as error:
        # Only our own validation errors contain safe, actionable text.
        message = str(error) if type(error) is ValueError else "configuration failed; verify kubectl, input files and permissions"
        print("[opshub-readonly] ERROR: " + message, file=sys.stderr)
        sys.exit(1)
