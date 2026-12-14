#!/usr/bin/env bash
# Read-only WeCom smoke test. Never pass credentials on the command line.
set -euo pipefail

if [[ $# -ne 0 ]]; then
  echo "用法：$0   在终端按提示输入 Bot ID 和 Secret，无需命令行参数。"
  echo "输入 s 列出空间，r 查看最近浏览，/关键词 搜索。n 下一页或重试，p 上一页，b 返回。"
  echo "输入编号可进入目录、预览在线内容或下载普通文件。下载只保存到本机私有临时目录，显示路径、大小和 SHA-256。"
  echo "不会修改微盘或写入知识库。退出后下载文件保留，请自行清理。"
  echo "输入 u 可验证已知在线文档或表格链接，q 查看验证结果并退出。"
  echo "遇到 850005 或 HTTP 429 会等待 30 秒后重试，最多重试两次。"
  [[ $1 == --help || $1 == -h ]] && exit 0
  exit 2
fi
cd "$(dirname "$0")/.."
echo "准备企微微盘与文档只读测试，首次编译可能需要一点时间。"
exec go test -count=1 -timeout=0 -run '^TestWeComDriveLive$' \
  ./internal/datasource/connector/wecomdrive -args -wecom-live
