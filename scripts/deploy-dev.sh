#!/usr/bin/env bash
set -euo pipefail
set +x

ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
die() { printf '[dev-deploy] %s\n' "$*" >&2; exit 1; }
[[ $# == 1 ]] || die 'usage: scripts/deploy-dev.sh EXISTING_RUNTIME_DIRECTORY'
RUNTIME_DIR=$(realpath "$1")
[[ -f "$RUNTIME_DIR/.env" ]] || die 'existing runtime .env is required'
[[ $(git -C "$ROOT_DIR" branch --show-current) == dev ]] || die 'deploy from dev only'
[[ -z $(git -C "$ROOT_DIR" status --porcelain) ]] || die 'commit source changes before deploying'
REVISION=$(git -C "$ROOT_DIR" rev-parse HEAD)
TAG="dev-$(git -C "$ROOT_DIR" rev-parse --short=12 HEAD)"
SOURCE_HASH=$(git -C "$ROOT_DIR" archive HEAD | sha256sum | cut -d' ' -f1)
export OPSHUB_DEV_REVISION="$REVISION" OPSHUB_DEV_SOURCE_DIR="$ROOT_DIR"
export OPSHUB_DEV_BACKEND_IMAGE="${BACKEND_REPOSITORY:-opshub-api}:$TAG"
export OPSHUB_DEV_FRONTEND_IMAGE="${FRONTEND_REPOSITORY:-opshub-web}:$TAG"
for image in "$OPSHUB_DEV_BACKEND_IMAGE" "$OPSHUB_DEV_FRONTEND_IMAGE"; do
  [[ $(docker image inspect --format '{{index .Config.Labels "org.opencontainers.image.revision"}}' "$image") == "$REVISION" ]] || die "revision mismatch: $image"
  [[ $(docker image inspect --format '{{index .Config.Labels "org.opshub.source.branch"}}' "$image") == dev ]] || die "branch mismatch: $image"
  [[ $(docker image inspect --format '{{index .Config.Labels "org.opshub.source.dirty"}}' "$image") == false ]] || die "uncommitted source: $image"
  [[ $(docker image inspect --format '{{index .Config.Labels "org.opshub.source.sha256"}}' "$image") == "$SOURCE_HASH" ]] || die "source mismatch: $image"
done
# This entry point upgrades the existing installation only. It never starts,
# replaces or restores the database, Redis, Gateway or their volumes.
PROJECT=$(docker inspect --format '{{index .Config.Labels "com.docker.compose.project"}}' opshub-backend)
[[ -n "$PROJECT" && "$PROJECT" != '<no value>' ]] || die 'existing Compose project is required'
[[ $(docker inspect --format '{{index .Config.Labels "com.docker.compose.project"}}' opshub-frontend) == "$PROJECT" ]] || die 'frontend belongs to another project'
EXISTING_LOGS=$(docker inspect --format '{{range .Mounts}}{{if eq .Destination "/app/logs"}}{{.Source}}{{end}}{{end}}' opshub-backend)
[[ "$EXISTING_LOGS" == "$RUNTIME_DIR/logs" ]] || die 'runtime directory does not match the running backend'
exec 9>"$RUNTIME_DIR/.opshub-dev-release.lock"
flock -n 9 || die 'another dev deployment is running'
COMPOSE=(docker compose -p "$PROJECT" --project-directory "$RUNTIME_DIR" --env-file "$RUNTIME_DIR/.env"
  -f "$ROOT_DIR/docker-compose.yml" -f "$ROOT_DIR/deploy/dev/compose.override.yml")
"${COMPOSE[@]}" config --quiet
[[ $(git -C "$ROOT_DIR" rev-parse HEAD) == "$REVISION" && -z $(git -C "$ROOT_DIR" status --porcelain) ]] || die 'source changed before deployment'
"${COMPOSE[@]}" up -d --no-deps --pull never --force-recreate --wait --wait-timeout 180 backend frontend
# Pin the old checkout's normal Compose invocation to the same release too.
# Edit this one non-secret setting without sourcing, logging or copying .env.
python3 - "$RUNTIME_DIR/.env" "$TAG" <<'PY'
import pathlib, re, sys
path = pathlib.Path(sys.argv[1])
lines = path.read_text().splitlines()
lines = [line for line in lines if not re.match(r'^\s*(?:export\s+)?IMAGE_TAG\s*=', line)]
lines.append('IMAGE_TAG=' + sys.argv[2])
path.write_text('\n'.join(lines) + '\n')
PY
"${COMPOSE[@]}" ps backend frontend
printf '[dev-deploy] deployed %s\n' "$TAG"
