#!/usr/bin/env bash
# 检查 Mac -> Windows 开发栈的端口与开发专用凭据是否自洽。
# 只读探测，不启动服务。用法: bash deploy/devstack/check-remote-dev.sh
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
ENV_FILE="${WEKNORA_REMOTE_ENV_FILE:-$ROOT/.env.local}"
[ -f "$ENV_FILE" ] || { echo "missing $ENV_FILE; copy deploy/devstack/.env.windows-remote.example" >&2; exit 1; }
set -a
# shellcheck disable=SC1090
source "$ENV_FILE"
set +a

HOST="${DEV_REMOTE_HOST:-${DB_HOST%:*}}"
fail=0
require_port() {
  local name="$1" port="$2"
  if nc -z -G 3 "$HOST" "$port" >/dev/null 2>&1 || nc -z -w 3 "$HOST" "$port" >/dev/null 2>&1; then
    echo "OK   $name $HOST:$port"
  else
    echo "FAIL $name $HOST:$port" >&2
    fail=1
  fi
}
[ -n "${HOST:-}" ] || { echo "DEV_REMOTE_HOST is required" >&2; exit 1; }
[ "${DB_PORT:-}" = 5434 ] || { echo "DB_PORT must be 5434 for the Windows dev stack" >&2; fail=1; }
[[ "${REDIS_ADDR:-}" == *:6380 ]] || { echo "REDIS_ADDR must use port 6380" >&2; fail=1; }
[[ "${DOCREADER_ADDR:-}" == *:50051 ]] || { echo "DOCREADER_ADDR must use port 50051" >&2; fail=1; }
[[ "${NEO4J_URI:-}" == *:7689 ]] || { echo "NEO4J_URI must use port 7689" >&2; fail=1; }
[[ "${MINIO_ENDPOINT:-}" == *:9000 ]] || { echo "MINIO_ENDPOINT must use port 9000" >&2; fail=1; }
[ "${STORAGE_TYPE:-}" = minio ] || { echo "STORAGE_TYPE must be minio so both Mac and Windows see the same files" >&2; fail=1; }
for spec in "PostgreSQL:${DB_PORT}" "Redis:6380" "DocReader:50051" "Neo4j:7689" "MinIO:9000"; do
  require_port "${spec%%:*}" "${spec##*:}"
done
[ "$fail" -eq 0 ] || exit 1
echo "remote dev stack is reachable; run make dev-app and make dev-frontend"
