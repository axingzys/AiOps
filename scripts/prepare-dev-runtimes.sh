#!/usr/bin/env bash
set -euo pipefail
set +x

ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
BACKEND_RUNTIME=${OPSHUB_BACKEND_RUNTIME_IMAGE:-opshub-backend-runtime:dev-v1}
FRONTEND_RUNTIME=${OPSHUB_FRONTEND_RUNTIME_IMAGE:-opshub-frontend-runtime:dev-v1}

prepare_runtime() {
  local role=$1 target=$2 container=$3 seed=$4 kind
  if docker image inspect "$target" >/dev/null 2>&1; then
    kind=$(docker image inspect --format '{{index .Config.Labels "org.opshub.runtime.kind"}}' "$target")
    [[ $kind == "$role-v1" ]] || {
      printf '[dev-runtime] refusing to overwrite non-runtime image: %s\n' "$target" >&2
      return 1
    }
    printf '[dev-runtime] using existing %s\n' "$target"
    return
  fi
  if [[ -z $seed ]]; then
    seed=$(docker inspect --format '{{.Config.Image}}' "$container")
  fi
  # Resolve an existing local image before the build; no registry pull is needed.
  docker image inspect "$seed" >/dev/null
  docker build --pull=false --build-arg "SEED_IMAGE=$seed" \
    -f "$ROOT_DIR/deploy/dev/Dockerfile.$role-runtime" \
    -t "$target" "$ROOT_DIR/deploy/dev"
}

prepare_runtime backend "$BACKEND_RUNTIME" opshub-backend "${OPSHUB_BACKEND_RUNTIME_SEED:-}"
prepare_runtime frontend "$FRONTEND_RUNTIME" opshub-frontend "${OPSHUB_FRONTEND_RUNTIME_SEED:-}"
printf '[dev-runtime] ready: %s and %s\n' "$BACKEND_RUNTIME" "$FRONTEND_RUNTIME"
