#!/usr/bin/env python3
"""Add a configurable existing Tempo Service to an existing read-only executor.

Uses the registered ServiceAccount credential; never replaces it or the Loki
configuration. Administrator credentials are used only for provisioning RBAC.
"""

import argparse
import base64
import fcntl
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import re
import sys


spec = importlib.util.spec_from_file_location("logging_readonly", Path(__file__).with_name("configure-logging-readonly.py"))
common = importlib.util.module_from_spec(spec)
spec.loader.exec_module(common)
MANAGER = "opshub-tempo-readonly"


def configure(args, directory):
    admin = lambda argv, document=None: common.kubectl(args.kubeconfig, args.context, argv, document)
    registry_path = directory / "executors.json"
    if registry_path.is_symlink():
        raise ValueError("refusing a symbolic-link registry")
    registry = json.loads(registry_path.read_text())
    entries = registry.get("executors", [])
    if registry.get("schemaVersion") != common.SCHEMA or len({e["clusterId"] for e in entries}) != len(entries):
        raise ValueError("invalid or duplicate executor registry")
    entry = next((e for e in entries if e["clusterId"] == args.cluster_id), None)
    if entry is None:
        raise ValueError("register the cluster's dedicated read-only executor before adding Tempo")
    mounted = Path(entry["kubeconfigPath"])
    if mounted.parent != Path(common.MOUNT):
        raise ValueError("the registered credential must use the standard read-only mount")
    credential = directory / mounted.name
    if credential.is_symlink() or not credential.is_file() or credential.stat().st_mode & 0o077:
        raise ValueError("the registered credential must be a private regular file (0600)")
    config = json.loads(common.kubectl(credential, entry["context"], ["config", "view", "--raw", "--minify", "--flatten", "-o", "json"]))
    context = next(c["context"] for c in config["contexts"] if c["name"] == entry["context"])
    cluster = next(c["cluster"] for c in config["clusters"] if c["name"] == context["cluster"])
    user = next(u["user"] for u in config["users"] if u["name"] == context["user"])
    if (config.get("current-context") != entry["context"] or set(user) != {"token"}
            or cluster.get("server") != entry["apiServer"] or cluster.get("insecure-skip-tls-verify")
            or cluster.get("proxy-url") or cluster.get("certificate-authority")):
        raise ValueError("the registered credential does not match its trusted executor")
    if hashlib.sha256(base64.b64decode(cluster["certificate-authority-data"], validate=True)).hexdigest() != entry["caSha256"]:
        raise ValueError("the registered credential CA does not match the executor")
    observer = lambda argv: common.kubectl(credential, entry["context"], argv)
    for caller in (admin, observer):
        uid = json.loads(caller(["get", "namespace", "kube-system", "-o", "json"]))["metadata"]["uid"]
        if uid != entry["clusterUid"]:
            raise ValueError("the administrator or observer reached a different cluster")
    target = {"namespace": args.namespace, "name": args.service, "port": str(args.port)}
    service = json.loads(admin(["-n", args.namespace, "get", "service", args.service, "-o", "json"]))
    if not any(p.get("port") == args.port and p.get("protocol", "TCP") == "TCP" for p in service["spec"]["ports"]):
        raise ValueError("the selected Service does not expose the requested TCP port")
    # Resolve the existing token's actual identity, including on older clusters
    # without SelfSubjectReview. Never infer ownership from unsigned JWT claims.
    review = json.loads(admin(["create", "-f", "-", "-o", "json"], {
        "apiVersion": "authentication.k8s.io/v1", "kind": "TokenReview", "spec": {"token": user["token"]},
    })).get("status", {})
    principal = review.get("user", {}).get("username", "").split(":")
    if not review.get("authenticated") or len(principal) != 4 or principal[:2] != ["system", "serviceaccount"]:
        raise ValueError("the registered token is not an authenticated ServiceAccount")
    account_namespace, account_name = principal[2:]
    targets = list(entry.get("tempoServices", []))
    existing_target = next((registered for registered in targets if all(registered.get(k) == v for k, v in target.items())), None)
    if existing_target is None:
        targets.append(target)
        existing_target = target
    if args.apm_signals:
        if any(registered.get("apmSignals") and registered is not existing_target for registered in targets):
            raise ValueError("the cluster already has an APM evidence source")
        existing_target["apmSignals"] = True
        if args.apm_signals_dedicated:
            existing_target["apmSignalsDataScope"] = {"mode": "dedicated"}
    resource_names = sorted({t["name"] + ":" + t["port"] for t in targets if t["namespace"] == args.namespace})
    role_name = "opshub-tempo-reader-" + str(args.cluster_id)
    metadata = {"namespace": args.namespace, "name": role_name, "labels": {"app.kubernetes.io/managed-by": MANAGER}}
    objects = [
        {"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "Role", "metadata": metadata,
         "rules": [{"apiGroups": [""], "resources": ["services/proxy"], "resourceNames": resource_names, "verbs": ["get"]}]},
        {"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "RoleBinding", "metadata": metadata,
         "subjects": [{"kind": "ServiceAccount", "namespace": account_namespace, "name": account_name}],
         "roleRef": {"apiGroup": "rbac.authorization.k8s.io", "kind": "Role", "name": role_name}},
    ]
    for item in objects:
        current = admin(["-n", args.namespace, "get", item["kind"], role_name, "--ignore-not-found=true", "-o", "json"])
        if current and json.loads(current).get("metadata", {}).get("labels", {}).get("app.kubernetes.io/managed-by") != MANAGER:
            raise ValueError("a required RBAC object is not managed by this helper")
    for item in objects:
        admin(["apply", "-f", "-"], item)
    base = f"/api/v1/namespaces/{args.namespace}/services/{args.service}:{args.port}/proxy/"
    for path in ("ready", "api/echo"):
        observer(["get", "--raw", base + path])
    entry["tempoServices"] = targets
    common.private_json(registry_path, registry)
    print(f"Configured clusterId={args.cluster_id}, Tempo={args.namespace}/{args.service}:{args.port}.")
    print("Existing credentials and Loki targets were preserved. Restart the backend, then select, test and save this Tempo connection in OpsHub.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--kubeconfig", required=True, help="administrator kubeconfig used only for provisioning")
    parser.add_argument("--context")
    parser.add_argument("--cluster-id", required=True, type=int)
    parser.add_argument("--namespace", required=True, help="existing Tempo namespace")
    parser.add_argument("--service", required=True, help="existing Tempo HTTP query Service")
    parser.add_argument("--port", type=int, default=3200)
    parser.add_argument("--apm-signals", action="store_true", help="use this registered target for browser and topology trace evidence")
    parser.add_argument("--apm-signals-dedicated", action="store_true", help="attest that the signal Tempo receives data for this cluster only")
    parser.add_argument("--output-dir", default=os.environ.get("OPSHUB_CAPABILITY_READONLY_DIR", "/etc/opshub/capability-readonly"))
    args = parser.parse_args()
    if args.apm_signals_dedicated and not args.apm_signals:
        parser.error("--apm-signals-dedicated requires --apm-signals")
    if not 0 < args.cluster_id < 2**64 or not 0 < args.port <= 65535:
        parser.error("cluster ID and HTTP query port must be in range")
    for value in (args.namespace, args.service):
        if len(value) > 63 or re.fullmatch(r"[a-z0-9]([-a-z0-9]*[a-z0-9])?", value) is None:
            parser.error("namespace and Service must be DNS labels")
    directory = Path(args.output_dir)
    if not directory.is_absolute() or directory.is_symlink() or not directory.is_dir() or directory.stat().st_mode & 0o077:
        parser.error("output directory must be an existing absolute private directory (0700)")
    repository = Path(__file__).resolve().parents[2]
    if directory.resolve() == repository or repository in directory.resolve().parents:
        parser.error("credentials must be stored outside the repository")
    os.umask(0o077)
    with open(directory / ".configure.lock", "a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        configure(args, directory)


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, KeyError, StopIteration, common.subprocess.SubprocessError):
        # Never print exceptions that may embed a token or an upstream body.
        print("Tempo provisioning failed; verify the cluster, private registry, Service and administrator permissions.", file=sys.stderr)
        sys.exit(1)
