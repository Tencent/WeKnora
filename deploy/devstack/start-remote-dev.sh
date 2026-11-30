#!/usr/bin/env bash
# Mac 侧启动宿主机开发进程；基础设施在 Windows。
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
export WEKNORA_REMOTE_ENV_FILE="${WEKNORA_REMOTE_ENV_FILE:-$ROOT/.env.local}"
[ -f "$WEKNORA_REMOTE_ENV_FILE" ] || {
  echo "missing $WEKNORA_REMOTE_ENV_FILE; copy deploy/devstack/.env.windows-remote.example" >&2
  exit 1
}
# 多网卡 Mac 默认路由可能走非白名单网卡：起本机转发（绑定 en0），经 127.0.0.1 访问。
# 直连可达（单网卡/已加路由）时设 DEV_VIA_FORWARD=0 跳过。
if [ "${DEV_VIA_FORWARD:-1}" = 1 ]; then
  if ! nc -z 127.0.0.1 "${DEV_FWD_PG_PORT:-5434}" 2>/dev/null; then
    nohup python3 "$ROOT/deploy/devstack/mac-portfwd.py" > /tmp/weknora-portfwd.log 2>&1 &
    echo "port-forward pid=$! (log /tmp/weknora-portfwd.log)"
    sleep 2
  fi
fi
bash "$ROOT/deploy/devstack/check-remote-dev.sh"
cd "$ROOT"
exec ./scripts/dev.sh app
