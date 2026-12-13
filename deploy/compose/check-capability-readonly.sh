#!/usr/bin/env bash
set -euo pipefail
set +x

# After optional --require-loki, arguments are the caller's Compose global
# options. Validation uses the backend's image, mounts, environment and network.
directory="${OPSHUB_CAPABILITY_READONLY_DIR:-/etc/opshub/capability-readonly}"
required="${OPSHUB_CAPABILITY_READONLY_REQUIRED:-false}"
cluster_ids="${OPSHUB_LOGGING_REQUIRED_CLUSTER_IDS:-}"
require_loki=0
if [[ "${1:-}" == --require-loki ]]; then
  require_loki=1
  required=true
  shift
fi
die() { printf '[opshub-readonly] ERROR: %s\n' "$*" >&2; exit 1; }
if [[ -n "${cluster_ids}" ]]; then
  [[ "${cluster_ids}" =~ ^[1-9][0-9]*(,[1-9][0-9]*)*$ ]] || die "OPSHUB_LOGGING_REQUIRED_CLUSTER_IDS must be comma-separated positive cluster IDs, e.g. 1,2"
  require_loki=1
  required=true
fi
[[ "${directory}" == /* ]] || die "OPSHUB_CAPABILITY_READONLY_DIR must be an absolute path"
case "${required}" in true|false|1|0) ;; *) die "OPSHUB_CAPABILITY_READONLY_REQUIRED must be true or false" ;; esac
if [[ ! -e "${directory}/executors.json" ]]; then
  if [[ "${required}" == true || "${required}" == 1 ]]; then
    die "missing ${directory}/executors.json; restore the read-only credential directory or run configure-logging-readonly.py before deploying"
  fi
  printf '[opshub-readonly] Logging is not configured. To enable it, run configure-logging-readonly.py and deploy.sh --with-logging.\n'
  exit 0
fi
[[ -f "${directory}/executors.json" ]] || die "executors.json must be a regular file"
export OPSHUB_CAPABILITY_READONLY_DIR="${directory}"
check_args=(--probe)
if [[ "${require_loki}" == 1 ]]; then
  check_args+=(--require-loki)
fi
if [[ -n "${cluster_ids}" ]]; then
  check_args+=(--cluster-ids "${cluster_ids}")
fi
docker compose "$@" run --rm --no-deps -T --entrypoint /app/opshub backend capability-readonly check "${check_args[@]}" ||
  die "read-only executor validation failed; check the mounted registry, kubeconfig permissions, cluster identity and Loki RBAC (a matching new backend image is required)"
