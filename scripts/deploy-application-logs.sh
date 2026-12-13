#!/usr/bin/env bash
set -euo pipefail
set +x
ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
[[ $# == 1 ]] || { printf 'usage: %s EXISTING_RUNTIME_DIRECTORY\n' "$0" >&2; exit 1; }
RUNTIME_DIR=$(realpath "$1")
[[ -f "$RUNTIME_DIR/.env" ]] || exit 1
PROJECT=$(docker inspect --format '{{index .Config.Labels "com.docker.compose.project"}}' opshub-backend)
[[ -n "$PROJECT" && "$PROJECT" != '<no value>' ]] || exit 1
export OPSHUB_APPLICATION_LOGS_NETWORK=$(docker inspect --format '{{range $key, $value := .NetworkSettings.Networks}}{{$key}}{{println}}{{end}}' opshub-backend | head -1)
[[ -n "$OPSHUB_APPLICATION_LOGS_NETWORK" ]] || exit 1
export OPSHUB_APPLICATION_LOGS_CONFIG="$ROOT_DIR/deploy/application-logs/loki.yaml"
docker compose -p "${PROJECT}-application-logs" --project-directory "$RUNTIME_DIR" --env-file "$RUNTIME_DIR/.env" -f "$ROOT_DIR/deploy/application-logs/compose.yml" up -d application-logs-loki
printf 'OpsCenter 专属日志存储已启动，仅使用平台内部网络。\n'
