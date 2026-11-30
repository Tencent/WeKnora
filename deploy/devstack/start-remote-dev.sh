#!/usr/bin/env bash
# Mac 侧启动宿主机开发进程；基础设施在 Windows。
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
export WEKNORA_REMOTE_ENV_FILE="${WEKNORA_REMOTE_ENV_FILE:-$ROOT/.env.local}"
[ -f "$WEKNORA_REMOTE_ENV_FILE" ] || {
  echo "missing $WEKNORA_REMOTE_ENV_FILE; copy deploy/devstack/.env.windows-remote.example" >&2
  exit 1
}
bash "$ROOT/deploy/devstack/check-remote-dev.sh"
cd "$ROOT"
exec ./scripts/dev.sh app
