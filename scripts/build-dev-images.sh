#!/usr/bin/env bash
set -euo pipefail
set +x

ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
die() { printf '[dev-build] %s\n' "$*" >&2; exit 1; }
[[ $(git -C "$ROOT_DIR" branch --show-current) == dev ]] || die 'build from dev only'
[[ -z $(git -C "$ROOT_DIR" status --porcelain) ]] || die 'commit source changes before building'
REVISION=$(git -C "$ROOT_DIR" rev-parse HEAD)
TAG="dev-$(git -C "$ROOT_DIR" rev-parse --short=12 HEAD)"
GATEWAY_SIGNING=()
DEFAULT_GATEWAY_SIGNING_KEY=/var/lib/opshub/secrets/site-gateway-release-ed25519.pem
if [[ -z ${OPSHUB_GATEWAY_RELEASE_SIGNING_KEY+x} && -f "$DEFAULT_GATEWAY_SIGNING_KEY" ]]; then
  OPSHUB_GATEWAY_RELEASE_SIGNING_KEY=$DEFAULT_GATEWAY_SIGNING_KEY
fi
if [[ -n ${OPSHUB_GATEWAY_RELEASE_SIGNING_KEY:-} ]]; then
  GATEWAY_SIGNING_KEY=$(realpath -- "$OPSHUB_GATEWAY_RELEASE_SIGNING_KEY")
  [[ -f "$GATEWAY_SIGNING_KEY" ]] || die 'gateway release signing key is missing'
  GATEWAY_SIGNING=(--mount "type=bind,src=$GATEWAY_SIGNING_KEY,dst=/run/opshub-gateway-release-key,readonly"
    -e OPSHUB_GATEWAY_RELEASE_SIGNING_KEY=/run/opshub-gateway-release-key)
fi
GATEWAY_VERSION=()
if [[ -n ${OPSHUB_GATEWAY_RELEASE_VERSION:-} ]]; then
  GATEWAY_VERSION=(-e "OPSHUB_GATEWAY_RELEASE_VERSION=$OPSHUB_GATEWAY_RELEASE_VERSION")
fi
SOURCE_HASH=$(git -C "$ROOT_DIR" archive HEAD | sha256sum | cut -d' ' -f1)
BACKEND_REPOSITORY=${BACKEND_REPOSITORY:-opshub-api}
FRONTEND_REPOSITORY=${FRONTEND_REPOSITORY:-opshub-web}
# Dedicated runtime images contain OS tools only. Never use a previous business
# release as the base: its superseded application layers would accumulate.
BACKEND_RUNTIME=${OPSHUB_BACKEND_RUNTIME_IMAGE:-opshub-backend-runtime:dev-v1}
FRONTEND_RUNTIME=${OPSHUB_FRONTEND_RUNTIME_IMAGE:-opshub-frontend-runtime:dev-v1}
for role in backend frontend; do
  if [[ $role == backend ]]; then runtime=$BACKEND_RUNTIME; else runtime=$FRONTEND_RUNTIME; fi
  kind=$(docker image inspect --format '{{index .Config.Labels "org.opshub.runtime.kind"}}' "$runtime")
  [[ $kind == "$role-v1" ]] || die "prepare a dedicated $role runtime with scripts/prepare-dev-runtimes.sh"
done
BACKEND_BASE=$(docker image inspect --format '{{.Id}}' "$BACKEND_RUNTIME")
FRONTEND_BASE=$(docker image inspect --format '{{.Id}}' "$FRONTEND_RUNTIME")
BUILDER=$(docker image inspect --format '{{.Id}}' "${OPSHUB_BUILD_IMAGE:-golang:1.26-bookworm}")
GO_ROOT=${OPSHUB_GO_ROOT:-$(go env GOROOT)}
GO_CACHE=${OPSHUB_GO_CACHE:-$(go env GOCACHE)}
GO_PATH=${OPSHUB_GO_PATH:-$(go env GOPATH)}
NODE_ROOT=${OPSHUB_NODE_ROOT:-$(dirname "$(dirname "$(command -v node)")")}
NPM_CACHE=${OPSHUB_NPM_CACHE:-$(npm config get cache)}
[[ -x "$GO_ROOT/bin/go" && -x "$NODE_ROOT/bin/node" ]] || die 'Go and Node toolchains are required'
for repository in "$BACKEND_REPOSITORY" "$FRONTEND_REPOSITORY"; do
  if docker image inspect "$repository:$TAG" >/dev/null 2>&1; then
    die "immutable release image already exists: $repository:$TAG"
  fi
done
BUILD_DIR=$(mktemp -d "${TMPDIR:-/tmp}/opshub-dev-build.XXXXXXXX")
trap 'rm -rf -- "$BUILD_DIR"' EXIT
mkdir -p "$BUILD_DIR/src" "$BUILD_DIR/backend/agent-bundles" "$BUILD_DIR/frontend" "$GO_CACHE" "$GO_PATH" "$NPM_CACHE"
git -C "$ROOT_DIR" archive HEAD | tar -x -C "$BUILD_DIR/src"
printf '[dev-build] building %s in Docker\n' "$TAG"
bash "$BUILD_DIR/src/scripts/build-java17-toolkit.sh" "$BUILD_DIR/backend/diagnostic-bundles"
docker run --rm --network host \
  --mount "type=bind,src=$BUILD_DIR,dst=/build" \
  --mount "type=bind,src=$GO_ROOT,dst=/usr/local/go,readonly" \
  --mount "type=bind,src=$GO_CACHE,dst=/root/.cache/go-build" \
  --mount "type=bind,src=$GO_PATH,dst=/go" \
  --mount "type=bind,src=$NODE_ROOT,dst=/opt/node,readonly" \
  --mount "type=bind,src=$NPM_CACHE,dst=/root/.npm" \
  "${GATEWAY_SIGNING[@]}" "${GATEWAY_VERSION[@]}" \
  -e CGO_ENABLED=0 -e GOTOOLCHAIN=local -e GOMAXPROCS=2 \
  -e GOPROXY="${GOPROXY:-https://goproxy.cn,https://proxy.golang.org,direct}" \
  "$BUILDER" bash -ceu '
    export PATH=/usr/local/go/bin:/opt/node/bin:$PATH
    cd /build/src
    go version
    node --version
    GOOS=linux GOARCH=amd64 go build -mod=readonly -p=2 -ldflags="-s -w" -o /build/backend/opshub .
    GOOS=linux GOARCH=amd64 go build -mod=readonly -p=2 -ldflags="-s -w" -o /build/backend/storage-maintenance ./cmd/storage-maintenance
    for target in linux/amd64 linux/arm64 windows/amd64 windows/arm64; do
      os=${target%/*}; arch=${target#*/}
      printf "Building Agent %s\n" "$target"
      GOOS=$os GOARCH=$arch go build -mod=readonly -p=2 -ldflags="-s -w" -o "/build/backend/agent-bundles/opshub-agent-$os-$arch" ./cmd/agent
    done
    gateway_ldflags="-s -w"
    if [[ -n ${OPSHUB_GATEWAY_RELEASE_VERSION:-} ]]; then
      gateway_ldflags="$gateway_ldflags -X main.gatewayReleaseVersion=$OPSHUB_GATEWAY_RELEASE_VERSION"
    fi
    for arch in amd64 arm64; do
      printf "Building site gateway linux/%s\n" "$arch"
      GOOS=linux GOARCH=$arch go build -mod=readonly -p=2 -ldflags="$gateway_ldflags" -o "/build/backend/agent-bundles/opshub-site-gateway-linux-$arch" ./cmd/site-gateway
    done
    python3 scripts/build-windows-site-gateway.py /build/backend/agent-bundles 2
    GOOS=linux GOARCH=amd64 go build -mod=readonly -p=2 -ldflags="-s -w" -o /build/backend/diagnostic-bundles/arthas-client-linux-amd64 ./cmd/arthas-client
    sha256sum /build/backend/diagnostic-bundles/arthas-client-linux-amd64 | cut -d" " -f1 > /build/backend/diagnostic-bundles/arthas-client-linux-amd64.sha256
    cp config/config.yaml.example /build/backend/config.yaml
    cp nginx.conf /build/frontend/nginx.conf
    cd web
    npm ci --prefer-offline --no-audit --no-fund
    npm run build
    mv dist /build/frontend/dist
  '
[[ $(git -C "$ROOT_DIR" rev-parse HEAD) == "$REVISION" && -z $(git -C "$ROOT_DIR" status --porcelain) ]] || die 'source changed during build'
LABELS=(--label "org.opencontainers.image.revision=$REVISION" --label "org.opencontainers.image.version=$TAG"
  --label org.opshub.source.branch=dev --label org.opshub.source.dirty=false
  --label "org.opshub.source.sha256=$SOURCE_HASH" --label "opshub.release=$TAG"
  --label "opshub.workspace.sha256=$SOURCE_HASH" --label org.opshub.feature=integrated-dev)
docker build --pull=false "${LABELS[@]}" --label "org.opshub.source.base=$BACKEND_BASE" \
  --build-arg "RUNTIME_IMAGE=$BACKEND_RUNTIME" -f "$ROOT_DIR/deploy/dev/Dockerfile.backend" \
  -t "$BACKEND_REPOSITORY:$TAG" "$BUILD_DIR/backend"
docker build --pull=false "${LABELS[@]}" --label "org.opshub.source.base=$FRONTEND_BASE" \
  --build-arg "RUNTIME_IMAGE=$FRONTEND_RUNTIME" -f "$ROOT_DIR/deploy/dev/Dockerfile.frontend" \
  -t "$FRONTEND_REPOSITORY:$TAG" "$BUILD_DIR/frontend"
[[ $(docker image inspect --format '{{.Id}}' "$BACKEND_RUNTIME") == "$BACKEND_BASE" ]] || die 'backend runtime changed during build'
[[ $(docker image inspect --format '{{.Id}}' "$FRONTEND_RUNTIME") == "$FRONTEND_BASE" ]] || die 'frontend runtime changed during build'
printf '[dev-build] ready: %s:%s and %s:%s\n' "$BACKEND_REPOSITORY" "$TAG" "$FRONTEND_REPOSITORY" "$TAG"
if ! python3 "$ROOT_DIR/scripts/prune-dev-images.py" --apply; then
  printf '[dev-build] old image cleanup failed; release images are ready\n' >&2
fi
# Keep recently used build state; bound older unused cache after each release.
# Shared layers still referenced by images or containers are retained by Docker.
if ! docker buildx prune --force --filter until=24h \
  --max-used-space "${OPSHUB_BUILD_CACHE_MAX_USED_SPACE:-32GB}" --reserved-space 8GB; then
  printf '[dev-build] cache cleanup failed; release images are ready\n' >&2
fi
