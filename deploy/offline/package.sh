#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
ROOT_DIR=$(cd "${SCRIPT_DIR}/../.." && pwd)
TAG=${1:-offline-20261012-30}
SQL_DIR=${2:-${SCRIPT_DIR}/sql}
OUTPUT=${3:-${ROOT_DIR}/dist/opshub-${TAG}.tar.gz}
[[ ${TAG} =~ ^[A-Za-z0-9._-]+$ ]] || { echo 'invalid release tag' >&2; exit 1; }
[[ -f ${SQL_DIR}/bootstrap.sql && -f ${SQL_DIR}/baseline-report.json ]] || {
  echo 'generate and verify the clean database baseline first' >&2; exit 1;
}
COMPOSE_BINARY=${OPSHUB_COMPOSE_BINARY:-/usr/libexec/docker/cli-plugins/docker-compose}
[[ -x ${COMPOSE_BINARY} ]] || { echo 'missing Linux amd64 Compose plugin' >&2; exit 1; }

IMAGES=("opshub-api:${TAG}" "opshub-web:${TAG}" mysql:8.0.44 redis:7-alpine
  devolutions/devolutions-gateway:2026.3.2 prom/prometheus:v2.54.1)
for image in "${IMAGES[@]}"; do
  platform=$(docker image inspect --format '{{.Os}}/{{.Architecture}}' "${image}")
  [[ ${platform} == linux/amd64 ]] || { echo "unexpected image platform: ${image} ${platform}" >&2; exit 1; }
done

mkdir -p "$(dirname "${OUTPUT}")"
STAGING_BASE=${OPSHUB_PACKAGE_STAGING_DIR:-${ROOT_DIR}/.docker-build}
mkdir -p "${STAGING_BASE}"
STAGING=$(mktemp -d "${STAGING_BASE}/offline-package.XXXXXX")
trap 'rm -rf -- "${STAGING}"' EXIT
PACKAGE_NAME="opshub-${TAG}"
PACKAGE_ROOT="${STAGING}/${PACKAGE_NAME}"
mkdir -p "${PACKAGE_ROOT}/sql" "${PACKAGE_ROOT}/tools"
for file in docker-compose.yml .env.example nginx.conf prometheus.yml install.sh README.md verify-database.py; do
  cp "${SCRIPT_DIR}/${file}" "${PACKAGE_ROOT}/${file}"
done
cp "${ROOT_DIR}/deploy/compose/ensure-credential-keyring.sh" "${PACKAGE_ROOT}/ensure-credential-keyring.sh"
cp "${ROOT_DIR}/deploy/compose/ensure-desktop-gateway.sh" "${PACKAGE_ROOT}/ensure-desktop-gateway.sh"
cp "${SQL_DIR}/schema.sql" "${SQL_DIR}/seed.sql" "${SQL_DIR}/bootstrap.sql" \
   "${SQL_DIR}/baseline-report.json" "${PACKAGE_ROOT}/sql/"
cp "${COMPOSE_BINARY}" "${PACKAGE_ROOT}/tools/docker-compose"
chmod 755 "${PACKAGE_ROOT}/install.sh" "${PACKAGE_ROOT}/ensure-credential-keyring.sh" "${PACKAGE_ROOT}/tools/docker-compose"

cat > "${PACKAGE_ROOT}/release.env" <<EOF
BACKEND_IMAGE=opshub-api:${TAG}
FRONTEND_IMAGE=opshub-web:${TAG}
MYSQL_IMAGE=mysql:8.0.44
REDIS_IMAGE=redis:7-alpine
DESKTOP_GATEWAY_IMAGE=devolutions/devolutions-gateway:2026.3.2
PROMETHEUS_IMAGE=prom/prometheus:v2.54.1
EOF

python3 - "${ROOT_DIR}" "${PACKAGE_ROOT}/release.json" "${TAG}" "${IMAGES[@]}" <<'PY'
import datetime, json, subprocess, sys
root, output, tag, *images = sys.argv[1:]
def run(*args):
    return subprocess.check_output(args, cwd=root, text=True).strip()
metadata = {
    'version': tag,
    'createdAt': datetime.datetime.now(datetime.timezone.utc).isoformat(),
    'sourceRevision': run('git', 'rev-parse', 'HEAD'),
    'sourceHasUncommittedChanges': bool(run('git', 'status', '--porcelain')),
    'goToolchain': run('go', 'version'),
    'platform': 'linux/amd64',
    'databaseMode': 'clean-schema-and-system-seed',
    'sourceBusinessDataIncluded': False,
    'ports': {'frontend': 42880, 'backend': 42881, 'mysql': 42882,
              'redis': 42883, 'prometheus': 42885},
    'images': [{'name': image, 'id': run('docker', 'image', 'inspect', '--format', '{{.Id}}', image)}
               for image in images],
}
with open(output, 'w', encoding='utf-8') as handle:
    json.dump(metadata, handle, ensure_ascii=False, indent=2)
    handle.write('\n')
PY

echo '[opshub-package] saving application and dependency images'
docker save "${IMAGES[@]}" | gzip -1 > "${PACKAGE_ROOT}/images.tar.gz"
(cd "${PACKAGE_ROOT}" && find . -type f ! -name checksums.sha256 -print0 | sort -z | xargs -0 sha256sum > checksums.sha256)
echo '[opshub-package] creating the complete offline archive'
tar -C "${STAGING}" -czf "${OUTPUT}" "${PACKAGE_NAME}"
(cd "$(dirname "${OUTPUT}")" && sha256sum "$(basename "${OUTPUT}")" > "$(basename "${OUTPUT}").sha256")
echo "[opshub-package] archive: ${OUTPUT}"
