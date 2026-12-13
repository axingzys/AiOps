#!/usr/bin/env bash
set -euo pipefail
ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
[[ $# == 1 ]] || { printf 'usage: build-java17-toolkit.sh OUTPUT_DIRECTORY\n' >&2; exit 1; }
mkdir -p "$1"
docker build --pull=false --platform linux/amd64 --target artifacts \
  --output "type=local,dest=$1" -f "$ROOT_DIR/deploy/diagnostics/Dockerfile.java17" "$ROOT_DIR"
