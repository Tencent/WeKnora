#!/usr/bin/env bash
# Read-only WeCom smoke test. Never pass credentials on the command line.
set -euo pipefail

if [[ $# -ne 0 ]]; then
  echo "用法：$0   在终端按提示输入 Bot ID 和 Secret，无需命令行参数。"
  [[ $1 == --help || $1 == -h ]] && exit 0
  exit 2
fi
cd "$(dirname "$0")/.."
echo "准备企微微盘只读测试，首次编译可能需要一点时间。"
exec go test -count=1 -timeout=0 -run '^TestWeComDriveLive$' \
  ./internal/datasource/connector/wecomdrive -args -wecom-live
