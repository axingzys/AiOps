#!/usr/bin/env bash
# Sourced by ordinary deployment entry points before any mutation.
guard_dev_deployment() {
  local owner
  owner=$(docker inspect --format '{{index .Config.Labels "org.opshub.deployment.branch"}}' opshub-backend 2>/dev/null || true)
  if [[ "$owner" == dev ]]; then
    printf '[opshub-deploy] This installation is managed by dev. Use the dev checkout: scripts/deploy-dev.sh EXISTING_RUNTIME_DIRECTORY\n' >&2
    return 1
  fi
}
