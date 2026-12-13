#!/usr/bin/env bash
set -euo pipefail
set +x
umask 077

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
cd "${SCRIPT_DIR}"
ENV_FILE="${SCRIPT_DIR}/.env"
DISABLE_DESKTOP=0
DISABLE_MONITORING=0
PUBLIC_HOST=""
WAIT_SECONDS=900

log() { printf '[opshub-install] %s\n' "$*"; }
die() { printf '[opshub-install] ERROR: %s\n' "$*" >&2; exit 1; }
usage() {
  cat <<'EOF'
Usage: bash install.sh [--host HOST] [--without-desktop] [--without-monitoring]

Installs the complete offline release. Existing .env, keyring and data volumes
are reused. Images are never pulled; databases are never dropped or reimported.
Optional services are enabled by default on the first installation.
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --host)
      [[ $# -ge 2 ]] || die '--host requires a host or IP'
      PUBLIC_HOST="$2"
      [[ "${PUBLIC_HOST}" =~ ^[A-Za-z0-9.-]+$ ]] || die 'unsupported public host'
      shift 2
      ;;
    --without-desktop) DISABLE_DESKTOP=1; shift ;;
    --without-monitoring) DISABLE_MONITORING=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) die "unknown option: $1" ;;
  esac
done

for dependency in docker openssl sha256sum gzip curl flock python3; do
  command -v "${dependency}" >/dev/null 2>&1 || die "missing command: ${dependency}"
done
docker info >/dev/null 2>&1 || die 'Docker daemon is not accessible'
[[ "$(docker info --format '{{.Architecture}}')" =~ ^(x86_64|amd64)$ ]] || die 'this release requires a Linux x86_64 Docker host'

exec 9>"${SCRIPT_DIR}/.install.lock"
flock -n 9 || die 'another installation is running in this directory'

for packaged_file in checksums.sha256 images.tar.gz release.env docker-compose.yml .env.example nginx.conf prometheus.yml sql/bootstrap.sql ensure-credential-keyring.sh ensure-desktop-gateway.sh; do
  [[ -f "${packaged_file}" ]] || die "missing packaged file: ${packaged_file}"
done
log 'verifying release checksums'
sha256sum --check --strict checksums.sha256 >/dev/null || die 'release checksum verification failed'

if ! docker compose version >/dev/null 2>&1; then
  [[ -f tools/docker-compose ]] || die 'Docker Compose v2 plugin is missing and no bundled plugin was found'
  log 'installing the bundled Docker Compose v2 plugin'
  install -d -m 755 /usr/local/lib/docker/cli-plugins
  install -m 755 tools/docker-compose /usr/local/lib/docker/cli-plugins/docker-compose
  docker compose version >/dev/null 2>&1 || die 'bundled Docker Compose v2 plugin could not start'
fi

# release.env contains only fixed image references. Load it after verification.
set -a
source "${SCRIPT_DIR}/release.env"
set +a
release_images=("${BACKEND_IMAGE:?}" "${FRONTEND_IMAGE:?}" "${MYSQL_IMAGE:?}" "${REDIS_IMAGE:?}" "${DESKTOP_GATEWAY_IMAGE:?}" "${PROMETHEUS_IMAGE:?}")
for release_image in "${release_images[@]}"; do
  [[ "${release_image}" == *@sha256:* || "${release_image##*/}" == *:* ]] || die "release image must have an explicit tag or digest: ${release_image}"
  [[ "${release_image##*:}" != latest ]] || die "release image cannot use latest: ${release_image}"
done

log 'loading bundled images (no registry access)'
gzip -dc images.tar.gz | docker load
for release_image in "${release_images[@]}"; do
  docker image inspect "${release_image}" >/dev/null 2>&1 || die "bundled image is missing: ${release_image}"
  [[ "$(docker image inspect --format '{{.Architecture}}' "${release_image}")" == amd64 ]] || die "bundled image is not amd64: ${release_image}"
done

mkdir -p runtime/logs runtime/nginx-logs runtime/database-backups runtime/terminal-recordings \
  runtime/guacamole/recordings runtime/desktop-recordings runtime/prometheus/file_sd runtime/capability-readonly
# Docker bind mounts expose the leaf directory; host parent directories can
# remain private. Prometheus reads file_sd as nobody. Legacy recordings are
# retained read-only while new desktop recordings use their own directory.
chmod 700 runtime
chmod 755 runtime/prometheus/file_sd

upsert_env() {
  local key="$1" value="$2" temporary_env
  temporary_env=$(mktemp "${SCRIPT_DIR}/.env.tmp.XXXXXX")
  awk -v key="${key}" -v value="${value}" '
    BEGIN { found = 0 }
    index($0, key "=") == 1 { print key "=" value; found = 1; next }
    { print }
    END { if (!found) print key "=" value }
  ' "${ENV_FILE}" >"${temporary_env}"
  chmod 600 "${temporary_env}"
  mv -f "${temporary_env}" "${ENV_FILE}"
}

if [[ ! -e "${ENV_FILE}" ]]; then
  keyring_path="${SCRIPT_DIR}/secrets/credential-keyring.json"
  bash ensure-credential-keyring.sh "${keyring_path}"
  temporary_env=$(mktemp "${SCRIPT_DIR}/.env.tmp.XXXXXX")
  cp .env.example "${temporary_env}"
  chmod 600 "${temporary_env}"
  mv "${temporary_env}" "${ENV_FILE}"
  upsert_env MYSQL_ROOT_PASSWORD "$(openssl rand -hex 24)"
  upsert_env REDIS_PASSWORD "$(openssl rand -hex 24)"
  upsert_env OPSHUB_SERVER_JWT_SECRET "$(openssl rand -hex 32)"
  upsert_env OPSHUB_CREDENTIAL_KEYRING_HOST_FILE "${keyring_path}"
  log 'generated independent deployment secrets and keyring'
else
  [[ -f "${ENV_FILE}" && ! -L "${ENV_FILE}" ]] || die '.env must be a regular file, not a symbolic link'
  chmod 600 "${ENV_FILE}"
  log 'reusing existing .env and credential keyring'
fi

set -a
source "${ENV_FILE}"
set +a
for secret_name in MYSQL_ROOT_PASSWORD REDIS_PASSWORD OPSHUB_SERVER_JWT_SECRET; do
  [[ -n "${!secret_name:-}" ]] || die "${secret_name} is empty in .env"
done
[[ "${OPSHUB_CREDENTIAL_KEYRING_HOST_FILE:-}" == /* ]] || die 'keyring host path must be absolute'
bash ensure-credential-keyring.sh --check "${OPSHUB_CREDENTIAL_KEYRING_HOST_FILE}"
[[ "${COMPOSE_PROJECT_NAME:-}" == opshub-clean30 ]] || die 'COMPOSE_PROJECT_NAME must remain opshub-clean30 to keep the installation isolated'

# The verified release SQL remains immutable. Create a private installation
# baseline containing a fresh administrator hash before MySQL's first start.
# Repeated installations reuse both this SQL and the original password file.
ADMIN_PASSWORD_FILE="${SCRIPT_DIR}/secrets/initial-admin-password"
BOOTSTRAP_FILE="${SCRIPT_DIR}/runtime/bootstrap.sql"
if [[ -e "${BOOTSTRAP_FILE}" ]]; then
  [[ -f "${BOOTSTRAP_FILE}" && ! -L "${BOOTSTRAP_FILE}" ]] || die 'runtime/bootstrap.sql must be a regular file'
  [[ -f "${ADMIN_PASSWORD_FILE}" && ! -L "${ADMIN_PASSWORD_FILE}" ]] || die 'initial admin password file is missing; restore it before proceeding'
else
  install -d -m 700 "${SCRIPT_DIR}/secrets"
  if [[ ! -e "${ADMIN_PASSWORD_FILE}" ]]; then
    temporary_password=$(mktemp "${SCRIPT_DIR}/secrets/.initial-admin-password.XXXXXX")
    openssl rand -hex 16 >"${temporary_password}"
    chmod 600 "${temporary_password}"
    mv "${temporary_password}" "${ADMIN_PASSWORD_FILE}"
  fi
  [[ -f "${ADMIN_PASSWORD_FILE}" && ! -L "${ADMIN_PASSWORD_FILE}" ]] || die 'initial admin password must be a regular file'
  chmod 600 "${ADMIN_PASSWORD_FILE}"
  admin_password=$(cat "${ADMIN_PASSWORD_FILE}")
  [[ -n "${admin_password}" ]] || die 'initial admin password file is empty'
  bootstrap_hash=$(printf '%s' "${admin_password}" | docker run --rm -i --pull never --network none \
    --entrypoint /app/opshub-passwordhash "${BACKEND_IMAGE}")
  unset admin_password
  OPSHUB_BOOTSTRAP_HASH="${bootstrap_hash}" python3 - "${SCRIPT_DIR}/sql/bootstrap.sql" "${BOOTSTRAP_FILE}" <<'PY'
import os
from pathlib import Path
import re
import tempfile
import sys

source, destination = map(Path, sys.argv[1:])
password_hash = os.environ["OPSHUB_BOOTSTRAP_HASH"].strip()
hash_pattern = r"\$2[aby]\$\d{2}\$[./A-Za-z0-9]{53}"
if not re.fullmatch(hash_pattern, password_hash):
    sys.exit("Password hashing tool returned an invalid bcrypt hash")
sql = source.read_text(encoding="utf-8")
user_inserts = list(re.finditer(r"^INSERT INTO `sys_user`[^\n]*", sql, re.MULTILINE))
if len(user_inserts) != 1 or len(re.findall(hash_pattern, user_inserts[0].group())) != 1:
    sys.exit("Bootstrap must contain exactly one sys_user administrator bcrypt hash")
user_insert = user_inserts[0]
replacement = re.sub(hash_pattern, lambda _: password_hash, user_insert.group())
result = sql[:user_insert.start()] + replacement + sql[user_insert.end():]
fd, temporary_name = tempfile.mkstemp(prefix=".bootstrap.", dir=destination.parent)
try:
    with os.fdopen(fd, "w", encoding="utf-8") as output:
        output.write(result)
        output.flush()
        os.fsync(output.fileno())
    # The MySQL entrypoint drops to its mysql user before reading init scripts.
    # The parent runtime directory is private on the host; this read-only file
    # contains a password hash, and must be readable by the container user.
    os.chmod(temporary_name, 0o644)
    os.replace(temporary_name, destination)
finally:
    if os.path.exists(temporary_name):
        os.unlink(temporary_name)
PY
  unset bootstrap_hash
  log 'prepared clean database bootstrap with a random administrator password'
fi
chmod 644 "${BOOTSTRAP_FILE}"
chmod 600 "${ADMIN_PASSWORD_FILE}"

if [[ -n "${PUBLIC_HOST}" ]]; then
  upsert_env OPSHUB_SERVER_FRONTEND_URL "http://${PUBLIC_HOST}:${FRONTEND_PORT}"
  upsert_env OPSHUB_SERVER_EXTERNAL_URL "http://${PUBLIC_HOST}:${BACKEND_PORT}"
fi

profiles=()
if [[ ",${COMPOSE_PROFILES:-}," == *,desktop,* && "${DISABLE_DESKTOP}" == 0 ]]; then
  profiles+=(desktop)
  upsert_env OPSHUB_DESKTOP_ENABLED true
  bash "${SCRIPT_DIR}/ensure-desktop-gateway.sh" "${SCRIPT_DIR}/runtime/desktop-gateway"
else
  upsert_env OPSHUB_DESKTOP_ENABLED false
fi
if [[ ",${COMPOSE_PROFILES:-}," == *,monitoring,* && "${DISABLE_MONITORING}" == 0 ]]; then
  profiles+=(monitoring)
  upsert_env OPSHUB_MONITORING_PROMETHEUS_ENABLED true
else
  upsert_env OPSHUB_MONITORING_PROMETHEUS_ENABLED false
fi
profiles_csv=$(IFS=,; printf '%s' "${profiles[*]}")
upsert_env COMPOSE_PROFILES "${profiles_csv}"
set -a
source "${ENV_FILE}"
# Image references always come from the verified release manifest.
source "${SCRIPT_DIR}/release.env"
set +a

compose_args=(--project-name "${COMPOSE_PROJECT_NAME}" --env-file "${SCRIPT_DIR}/release.env" --env-file "${ENV_FILE}" -f "${SCRIPT_DIR}/docker-compose.yml")
compose() { docker compose "${compose_args[@]}" "$@"; }
compose config --quiet

if [[ ",${COMPOSE_PROFILES}," != *,desktop,* ]]; then
  compose --profile desktop stop desktop-gateway
fi
if [[ ",${COMPOSE_PROFILES}," != *,monitoring,* ]]; then
  compose --profile monitoring stop prometheus
fi

log "starting project ${COMPOSE_PROJECT_NAME}; database bootstrap runs only for an empty MySQL volume"
compose up -d --pull never --wait --wait-timeout "${WAIT_SECONDS}"
compose ps
curl --fail --silent --show-error "http://127.0.0.1:${BACKEND_PORT}/health" >/dev/null || die 'backend HTTP health check failed'
curl --fail --silent --show-error "http://127.0.0.1:${FRONTEND_PORT}/health" >/dev/null || die 'frontend proxy health check failed'
if [[ ",${COMPOSE_PROFILES}," == *,monitoring,* ]]; then
  curl --retry 30 --retry-delay 2 --retry-connrefused --fail --silent --show-error \
    "http://127.0.0.1:${PROMETHEUS_PORT}/-/ready" >/dev/null || die 'Prometheus readiness check failed'
fi
if [[ ",${COMPOSE_PROFILES}," == *,desktop,* ]]; then
  compose exec -T desktop-gateway curl -fsS http://127.0.0.1:7171/jet/health >/dev/null || die 'Desktop Gateway readiness check failed'
fi
log "deployment completed: ${OPSHUB_SERVER_FRONTEND_URL}"
log 'keep .env and secrets private; back up the database and keyring together'
log "administrator username: admin; initial password file: ${ADMIN_PASSWORD_FILE}"
