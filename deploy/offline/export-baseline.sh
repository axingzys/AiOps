#!/usr/bin/env bash
# Create a fresh-install baseline from the exact backend image being shipped.
set -euo pipefail
set +x
umask 077

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
BACKEND_IMAGE=opshub-api:offline-20261012-30
MYSQL_IMAGE=mysql:8.0.44
REDIS_IMAGE=redis:7-alpine
OUTPUT_DIR=""
TEMP_DIR=""
NETWORK=""
MYSQL_CONTAINER=""
REDIS_CONTAINER=""
BACKEND_CONTAINER=""
TIMEOUT=300

log() { printf '[opshub-baseline] %s\n' "$*"; }
die() { printf '[opshub-baseline] ERROR: %s\n' "$*" >&2; exit 1; }
usage() {
  cat <<'EOF'
Usage: export-baseline.sh --output-dir DIRECTORY [options]
  --backend-image IMAGE  Final backend image (default: opshub-api:offline-20261012-30)
  --mysql-image IMAGE    Local MySQL image (default: mysql:8.0.44)
  --redis-image IMAGE    Local Redis image (default: redis:7-alpine)
  --timeout SECONDS      Backend startup timeout (default: 300)

Creates schema.sql, seed.sql, bootstrap.sql and baseline-report.json from isolated
temporary containers. No existing database or source SQL is read or changed.
Images must already be available locally. Temporary passwords and keyring are
created independently and removed at exit. The temporary administrator password
is random; the installer must set the target node's administrator password.
EOF
}
while [[ $# -gt 0 ]]; do
  case "$1" in
    --backend-image|--mysql-image|--redis-image|--output-dir|--timeout)
      [[ $# -ge 2 ]] || die "$1 requires a value"
      case "$1" in
        --backend-image) BACKEND_IMAGE=$2 ;;
        --mysql-image) MYSQL_IMAGE=$2 ;;
        --redis-image) REDIS_IMAGE=$2 ;;
        --output-dir) OUTPUT_DIR=$2 ;;
        --timeout) TIMEOUT=$2 ;;
      esac
      shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) die "unknown option: $1" ;;
  esac
done
[[ -n "$OUTPUT_DIR" ]] || die "--output-dir is required"
[[ "$TIMEOUT" =~ ^[0-9]+$ && "$TIMEOUT" -gt 0 ]] || die "timeout must be positive"
command -v docker >/dev/null || die "docker is required"
command -v python3 >/dev/null || die "python3 is required"
[[ -f "$SCRIPT_DIR/verify-database.py" ]] || die "database verifier is missing"
for image in "$BACKEND_IMAGE" "$MYSQL_IMAGE" "$REDIS_IMAGE"; do
  docker image inspect "$image" >/dev/null 2>&1 || die "local image is missing: $image"
done
mkdir -p "$OUTPUT_DIR"
OUTPUT_DIR=$(cd "$OUTPUT_DIR" && pwd)
for file in schema.sql seed.sql bootstrap.sql baseline-report.json; do
  [[ ! -e "$OUTPUT_DIR/$file" ]] || die "refusing to overwrite $OUTPUT_DIR/$file"
done
TEMP_DIR=$(mktemp -d "${TMPDIR:-/tmp}/opshub-baseline.XXXXXXXX")
PREFIX="opshub-baseline-$(python3 -c 'import secrets; print(secrets.token_hex(6))')"
cleanup() {
  local status=$?
  trap - EXIT INT TERM
  for container in "$BACKEND_CONTAINER" "$REDIS_CONTAINER" "$MYSQL_CONTAINER"; do
    if [[ -n "$container" ]]; then docker rm -fv "$container" >/dev/null 2>&1 || true; fi
  done
  if [[ -n "$NETWORK" ]]; then docker network rm "$NETWORK" >/dev/null 2>&1 || true; fi
  if [[ -n "$TEMP_DIR" ]]; then rm -rf -- "$TEMP_DIR"; fi
  exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

python3 - "$TEMP_DIR" <<'PY'
import base64, hashlib, json, pathlib, secrets, sys
root = pathlib.Path(sys.argv[1])
password = secrets.token_hex(24)
redis_password = secrets.token_hex(24)
jwt = secrets.token_hex(32)
key = secrets.token_bytes(32)
keyring = {"activeKeyId": "baseline", "keys": {"baseline": base64.b64encode(key).decode()},
           "keyFingerprints": {"baseline": base64.b64encode(hashlib.sha256(key).digest()).decode()}}
(root / "credential-keyring.json").write_text(json.dumps(keyring))
(root / "mysql.env").write_text(f"MYSQL_ROOT_PASSWORD={password}\nMYSQL_DATABASE=opshub\nTZ=Asia/Shanghai\n")
(root / "redis.env").write_text(f"REDIS_PASSWORD={redis_password}\nTZ=Asia/Shanghai\n")
(root / "backend.env").write_text("\n".join([
    "OPSHUB_SERVER_MODE=release", "OPSHUB_SERVER_HTTP_PORT=9876", f"OPSHUB_SERVER_JWT_SECRET={jwt}",
    "OPSHUB_SERVER_EXTERNAL_URL=http://backend:9876", "OPSHUB_SERVER_FRONTEND_URL=http://localhost",
    "OPSHUB_DATABASE_HOST=mysql", "OPSHUB_DATABASE_PORT=3306", "OPSHUB_DATABASE_DATABASE=opshub",
    "OPSHUB_DATABASE_USERNAME=root", f"OPSHUB_DATABASE_PASSWORD={password}",
    f"OPSHUB_BOOTSTRAP_ADMIN_PASSWORD={secrets.token_urlsafe(24)}",
    "OPSHUB_REDIS_HOST=redis", "OPSHUB_REDIS_PORT=6379", f"OPSHUB_REDIS_PASSWORD={redis_password}",
    "OPSHUB_CREDENTIAL_KEYRING_FILE=/run/secrets/opshub/credential-keyring.json",
    "OPSHUB_DESKTOP_ENABLED=false", "OPSHUB_VIRTUALIZATION_SYNC_ENABLED=false",
    "OPSHUB_MONITORING_PROMETHEUS_ENABLED=false", "TZ=Asia/Shanghai",
]) + "\n")
PY

log "creating isolated temporary MySQL and Redis"
NETWORK=$(docker network create --internal "$PREFIX")
MYSQL_CONTAINER=$(docker run -d --name "$PREFIX-mysql" --network "$NETWORK" --network-alias mysql \
  --env-file "$TEMP_DIR/mysql.env" "$MYSQL_IMAGE" --default-authentication-plugin=mysql_native_password \
  --character-set-server=utf8mb4 --collation-server=utf8mb4_unicode_ci)
REDIS_CONTAINER=$(docker run -d --name "$PREFIX-redis" --network "$NETWORK" --network-alias redis \
  --env-file "$TEMP_DIR/redis.env" "$REDIS_IMAGE" sh -c \
  'exec redis-server --appendonly no --requirepass "$REDIS_PASSWORD"')
mysql_ready=0
redis_ready=0
for ((elapsed=0; elapsed<TIMEOUT; elapsed+=2)); do
  if docker exec "$MYSQL_CONTAINER" sh -c \
    'MYSQL_PWD="$MYSQL_ROOT_PASSWORD" mysql --protocol=TCP -h127.0.0.1 -uroot -Nse "SELECT 1"' >/dev/null 2>&1; then mysql_ready=1; fi
  if [[ "$(docker exec "$REDIS_CONTAINER" sh -c \
    'REDISCLI_AUTH="$REDIS_PASSWORD" redis-cli ping' 2>/dev/null || true)" == PONG ]]; then redis_ready=1; fi
  [[ "$mysql_ready" -eq 1 && "$redis_ready" -eq 1 ]] && break
  sleep 2
done
[[ "$mysql_ready" -eq 1 && "$redis_ready" -eq 1 ]] || die "temporary dependencies did not become ready"

log "starting final backend image against the empty database"
BACKEND_CONTAINER=$(docker run -d --name "$PREFIX-backend" --network "$NETWORK" --network-alias backend \
  --env-file "$TEMP_DIR/backend.env" \
  --mount "type=bind,src=$TEMP_DIR/credential-keyring.json,dst=/run/secrets/opshub/credential-keyring.json,readonly" \
  "$BACKEND_IMAGE")
backend_ready=0
for ((elapsed=0; elapsed<TIMEOUT; elapsed+=2)); do
  if docker exec "$BACKEND_CONTAINER" curl -fsS http://127.0.0.1:9876/health >/dev/null 2>&1; then backend_ready=1; break; fi
  [[ "$(docker inspect --format '{{.State.Running}}' "$BACKEND_CONTAINER")" == true ]] || break
  sleep 2
done
if [[ "$backend_ready" -ne 1 ]]; then
  # Surface migration errors while excluding secret-bearing SQL and auth messages.
  docker logs "$BACKEND_CONTAINER" 2>&1 | python3 -c '
import re, sys
lines = [x for x in sys.stdin if re.search(r"\"level\"\s*:\s*\"(error|fatal)\"|启动服务失败|panic:|Error [0-9]{4}", x, re.I)
         and not re.search(r"password|secret|INSERT INTO|管理员密码", x, re.I)]
sys.stderr.writelines(lines[-15:])'
  die "backend failed to initialize the empty database"
fi
# Stop writers before verification and export so both files describe one state.
docker stop --time 15 "$BACKEND_CONTAINER" >/dev/null
log "checking structure, plugin state, administrator grants and empty business tables"
python3 "$SCRIPT_DIR/verify-database.py" --mysql-container "$MYSQL_CONTAINER" --database opshub \
  --output "$TEMP_DIR/baseline-report.json" --summary

mapfile -t SEED_TABLES < <(python3 -B - "$SCRIPT_DIR/verify-database.py" <<'PY'
import importlib.util, sys
spec = importlib.util.spec_from_file_location("verify_database", sys.argv[1])
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)
print("\n".join(module.SYSTEM_SEED_TABLES))
PY
)
dump() {
  docker exec "$MYSQL_CONTAINER" sh -c \
    'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysqldump --single-transaction --set-gtid-purged=OFF --default-character-set=utf8mb4 --no-tablespaces --skip-dump-date -uroot "$@"' \
    opshub-dump "$@"
}
log "exporting schema and system initialization rows"
dump --no-data opshub > "$TEMP_DIR/schema.sql"
dump --no-create-info --skip-triggers --complete-insert opshub "${SEED_TABLES[@]}" > "$TEMP_DIR/seed.sql"
cat "$TEMP_DIR/schema.sql" "$TEMP_DIR/seed.sql" > "$TEMP_DIR/bootstrap.sql"
for file in schema.sql seed.sql bootstrap.sql baseline-report.json; do
  mv "$TEMP_DIR/$file" "$OUTPUT_DIR/$file"
done
log "baseline exported to $OUTPUT_DIR; temporary containers and keyring will be removed"
