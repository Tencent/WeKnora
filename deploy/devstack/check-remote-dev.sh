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
# 多网卡 Mac：默认路由可能走另一网卡（如 en7），源 IP 不在防火墙白名单内。
# 可用 DEV_SOURCE_IP 指定白名单内的本机 IP（如 en0 的地址）。
SRC_OPT=()
[ -n "${DEV_SOURCE_IP:-}" ] && SRC_OPT=(-s "$DEV_SOURCE_IP")
require_port() {
  local name="$1" port="$2"
  if nc -z -G 3 "${SRC_OPT[@]}" "$HOST" "$port" >/dev/null 2>&1 || nc -z -w 3 "${SRC_OPT[@]}" "$HOST" "$port" >/dev/null 2>&1; then
    echo "OK   $name $HOST:$port"
  else
    echo "FAIL $name $HOST:$port" >&2
    fail=1
  fi
}
[ -n "${HOST:-}" ] || { echo "DEV_REMOTE_HOST is required" >&2; exit 1; }
# 直连模式：校验开发端口约定；DEV_VIA_FORWARD=1 时地址指向本机转发（端口可重映射），跳过端口断言。
if [ "${DEV_VIA_FORWARD:-0}" != 1 ]; then
  [ "${DB_PORT:-}" = 5434 ] || { echo "DB_PORT must be 5434 for the Windows dev stack" >&2; fail=1; }
  [[ "${REDIS_ADDR:-}" == *:6380 ]] || { echo "REDIS_ADDR must use port 6380" >&2; fail=1; }
  [[ "${DOCREADER_ADDR:-}" == *:50051 ]] || { echo "DOCREADER_ADDR must use port 50051" >&2; fail=1; }
  [[ "${NEO4J_URI:-}" == *:7689 ]] || { echo "NEO4J_URI must use port 7689" >&2; fail=1; }
  [[ "${MINIO_ENDPOINT:-}" == *:9000 ]] || { echo "MINIO_ENDPOINT must use port 9000" >&2; fail=1; }
fi
[ "${STORAGE_TYPE:-}" = minio ] || { echo "STORAGE_TYPE must be minio so both Mac and Windows see the same files" >&2; fail=1; }
redis_port="${REDIS_ADDR##*:}"; doc_port="${DOCREADER_ADDR##*:}"
neo4j_port="${NEO4J_URI##*:}"; minio_port="${MINIO_ENDPOINT##*:}"
probe_host() { case "$1" in 127.0.0.1|localhost) echo 127.0.0.1;; *) echo "$HOST";; esac; }
for spec in "PostgreSQL:$(probe_host "${DB_HOST:-}"):${DB_PORT}" "Redis:$(probe_host "${REDIS_ADDR%:*}"):${redis_port}" "DocReader:$(probe_host "${DOCREADER_ADDR%:*}"):${doc_port}" "Neo4j:$(probe_host "$(echo "${NEO4J_URI#bolt://}" | cut -d: -f1)"):${neo4j_port}" "MinIO:$(probe_host "${MINIO_ENDPOINT%:*}"):${minio_port}"; do
  name="${spec%%:*}"; rest="${spec#*:}"; h="${rest%:*}"; p="${rest##*:}"
  save="$HOST"; HOST="$h"; require_port "$name" "$p"; HOST="$save"
done
[ "$fail" -eq 0 ] || exit 1
echo "remote dev stack is reachable; run make dev-app and make dev-frontend"
