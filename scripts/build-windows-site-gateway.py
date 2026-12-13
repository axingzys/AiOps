#!/usr/bin/env python3
"""Build the Windows site gateway installation package inside the builder image."""

import base64
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
from zipfile import ZIP_DEFLATED, ZipFile


if len(sys.argv) not in (2, 3):
    raise SystemExit("usage: build-windows-site-gateway.py BUNDLE_DIRECTORY [GO_PARALLELISM]")

def read_default_version(repo_root: Path) -> str:
    content = (repo_root / "pkg/agentgateway/upgrade.go").read_text(encoding="utf-8")
    match = re.search(r'^\s*CurrentVersion\s*=\s*"([^"]+)"', content, re.MULTILINE)
    return match.group(1) if match else ""


source = Path(__file__).resolve().parent.parent
destination = Path(sys.argv[1]).resolve()
parallelism = sys.argv[2] if len(sys.argv) == 3 else "2"
signing_key = os.environ.get("OPSHUB_GATEWAY_RELEASE_SIGNING_KEY")
version = os.environ.get("OPSHUB_GATEWAY_RELEASE_VERSION", "").strip() or read_default_version(source)
bundle_name = "opshub-site-gateway-windows-amd64"
public_key_name = "upgrade-public-key.pem"
if version and not re.fullmatch(r"[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}", version):
    raise SystemExit("invalid Windows site gateway release version")
if signing_key and not version:
    raise SystemExit("a signed release needs OPSHUB_GATEWAY_RELEASE_VERSION")
destination.mkdir(parents=True, exist_ok=True)

with tempfile.TemporaryDirectory(prefix="opshub-windows-gateway-") as directory:
    workspace = Path(directory)
    binary = workspace / "opshub-site-gateway.exe"
    flags = "-s -w"
    if version:
        flags += f" -X main.gatewayReleaseVersion={version}"
    subprocess.run(
        ["go", "build", "-mod=readonly", f"-p={parallelism}", f"-ldflags={flags}",
         "-o", str(binary), "./cmd/site-gateway"],
        cwd=source,
        env={**os.environ, "CGO_ENABLED": "0", "GOOS": "windows", "GOARCH": "amd64"},
        check=True,
    )
    with binary.open("rb") as handle:
        digest = hashlib.file_digest(handle, "sha256").hexdigest()
    filesums = [f"{digest}  {binary.name}"]
    archive = workspace / (f"{bundle_name}-release.zip" if signing_key else f"{bundle_name}.zip")
    if signing_key:
        public_key = subprocess.check_output(["openssl", "pkey", "-in", signing_key, "-pubout"])
        filesums.append(f"{hashlib.sha256(public_key).hexdigest()}  {public_key_name}")
    with ZipFile(archive, "w", ZIP_DEFLATED) as package:
        package.write(binary, binary.name)
        package.write(source / "deploy/site-gateway/install-windows.ps1", "install-windows.ps1")
        package.write(source / "deploy/site-gateway/config.windows.example.json", "config.example.json")
        if signing_key:
            package.writestr(public_key_name, public_key)
        package.writestr("SHA256SUMS", "\n".join(filesums) + "\n")

    shutil.copyfile(archive, destination / archive.name)
    if signing_key:
        with archive.open("rb") as handle:
            archive_digest = hashlib.file_digest(handle, "sha256").hexdigest()
        manifest = workspace / "manifest.json"
        manifest.write_bytes(json.dumps({
            "product": "opshub-site-gateway",
            "protocol": 1,
            "os": "windows",
            "arch": "amd64",
            "version": version,
            "size": binary.stat().st_size,
            "sha256": digest,
            "installerSha256": archive_digest,
        }, separators=(",", ":")).encode("ascii"))
        signature = subprocess.check_output(
            ["openssl", "pkeyutl", "-sign", "-rawin", "-inkey", signing_key, "-in", str(manifest)]
        )
        (destination / public_key_name).write_bytes(public_key)
        (destination / f"{bundle_name}-release.json").write_text(json.dumps({
            "manifest": base64.b64encode(manifest.read_bytes()).decode("ascii"),
            "signature": base64.b64encode(signature).decode("ascii"),
        }, separators=(",", ":")), encoding="ascii")
        shutil.copyfile(binary, destination / f"{bundle_name}.exe")
