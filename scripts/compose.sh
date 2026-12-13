#!/usr/bin/env bash

set -euo pipefail
set +x

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
ROOT_DIR=$(cd "${SCRIPT_DIR}/.." && pwd)
COMPOSE_FILE="${ROOT_DIR}/docker-compose.yml"
KEYRING_SCRIPT="${ROOT_DIR}/deploy/compose/ensure-credential-keyring.sh"

die() {
  printf '[opshub-compose] ERROR: %s\n' "$*" >&2
  exit 1
}

command -v docker >/dev/null 2>&1 || die "docker is not installed"
docker compose version >/dev/null 2>&1 || die "docker compose is not available"
command -v realpath >/dev/null 2>&1 || die "realpath is required"
[[ -f "${KEYRING_SCRIPT}" ]] || die "missing keyring helper: ${KEYRING_SCRIPT}"

# Read-only commands remain available; releases go through the dev entry point.
case "${1:-up}" in
  ps|logs|config|images|version|ls) ;;
  *)
    source "${ROOT_DIR}/scripts/guard-dev-deployment.sh"
    guard_dev_deployment "${ROOT_DIR}"
    ;;
esac

STATE_HOME="${XDG_STATE_HOME:-${HOME:?HOME must be set}/.local/state}"
STATE_KEYRING_FILE="${STATE_HOME}/opshub/secrets/credential-keyring.json"
SYSTEM_KEYRING_FILE="/var/lib/opshub/secrets/credential-keyring.json"

# Keep existing installations on the keyring that encrypted their database.
# Fresh installs still use the per-user state directory unless an explicit path
# is configured. This avoids silently generating a different key during an
# upgrade from the original Compose default under /var/lib/opshub.
if [[ -n "${OPSHUB_CREDENTIAL_KEYRING_HOST_FILE:-}" ]]; then
  KEYRING_FILE="${OPSHUB_CREDENTIAL_KEYRING_HOST_FILE}"
elif [[ -f "${SYSTEM_KEYRING_FILE}" && -r "${SYSTEM_KEYRING_FILE}" && -w "${SYSTEM_KEYRING_FILE}" ]]; then
  KEYRING_FILE="${SYSTEM_KEYRING_FILE}"
else
  KEYRING_FILE="${STATE_KEYRING_FILE}"
fi
KEYRING_FILE=$(realpath -m -- "${KEYRING_FILE}")

case "${KEYRING_FILE}" in
  "${ROOT_DIR}"|"${ROOT_DIR}"/*)
    die "credential keyring must be stored outside the source repository"
    ;;
esac

bash "${KEYRING_SCRIPT}" "${KEYRING_FILE}"
export OPSHUB_CREDENTIAL_KEYRING_HOST_FILE="${KEYRING_FILE}"

if [[ $# -eq 0 ]]; then
  set -- up -d
fi

exec docker compose --project-directory "${ROOT_DIR}" -f "${COMPOSE_FILE}" "$@"
