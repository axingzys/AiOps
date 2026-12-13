#!/usr/bin/env bash
set -euo pipefail

namespace_arg="${1:-}"
selector="opshub.io/addon=volume-browser"

scope_args=(-A)
if [[ -n "$namespace_arg" && "$namespace_arg" != "-A" && "$namespace_arg" != "--all-namespaces" ]]; then
  scope_args=(-n "$namespace_arg")
fi

echo "Listing legacy volume-browser helper pods..."
kubectl get pods "${scope_args[@]}" -l "$selector" || true

echo "Deleting legacy volume-browser helper pods..."
kubectl delete pods "${scope_args[@]}" -l "$selector" --ignore-not-found

echo "Listing legacy volume-browser RBAC objects. Review before deleting them manually."
kubectl get role,rolebinding,sa "${scope_args[@]}" -l "$selector" || true
