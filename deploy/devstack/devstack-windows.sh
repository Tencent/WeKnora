#!/usr/bin/env bash
# 在 Windows 的 Git Bash/WSL 中管理独立开发依赖栈。
# 用法: bash deploy/devstack/devstack-windows.sh <up|down|ps|logs|restart|config>
set -euo pipefail
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ENV_FILE="${WEKNORA_DEV_ENV_FILE:-$HERE/.env.windows-dev}"
COMPOSE_FILE="$HERE/docker-compose.windows.yml"
DC=(docker compose -p weknora-dev -f "$COMPOSE_FILE" --env-file "$ENV_FILE")
cmd="${1:-up}"
shift || true
case "$cmd" in
  up)       "${DC[@]}" up -d ;;
  down)     "${DC[@]}" down ;;
  ps)       "${DC[@]}" ps ;;
  logs)     "${DC[@]}" logs -f --tail=80 "${@:-}" ;;
  restart)  "${DC[@]}" restart "${@:-}" ;;
  config)   "${DC[@]}" config ;;
  *) echo "unknown command: $cmd" >&2; sed -n '2,8p' "$0"; exit 1 ;;
esac
