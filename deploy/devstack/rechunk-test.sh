#!/usr/bin/env bash
# A 阶段：3 个文档用 chunk_size=1024 重切，对比块数与召回
#
# 前置：token 写在 F:\WorkBuddyProjects\docker\.weknora-token 的 TOKEN= 后面
# 用法：bash deploy/devstack/rechunk-test.sh [--apply]
#   不加 --apply 只打印将要提交的请求，不真的重切

set -euo pipefail

# 宿主访问 LAN IP 有 hairpin 限制（返 000），必须用回环地址
BASE_URL="${BASE_URL:-http://127.0.0.1:8080}"
TOKEN_FILE="${TOKEN_FILE:-F:/WorkBuddyProjects/docker/.weknora-token}"
KB_ID="${KB_ID:-3e33cfc3-05b9-4144-83c4-b42a1e10835a}"     # 六爻项目知识库
PG="WeKnora-postgres"

APPLY=0
[ "${1:-}" = "--apply" ] && APPLY=1

# 用真实 doc id 覆盖样本（脚本内置的是占位，实际从 DB 取）
mapfile -t IDS < <(docker exec "$PG" psql -U postgres -d WeKnora -tAc \
  "select k.id from knowledges k join knowledge_bases kb on k.knowledge_base_id=kb.id
   where kb.name='六爻项目知识库' and k.file_type='xlsx'
     and k.file_size between 2000000 and 6000000
   order by k.file_size limit 3")

echo "=== 样本（3 个 xlsx）==="
for id in "${IDS[@]}"; do
    docker exec "$PG" psql -U postgres -d WeKnora -tAc \
      "select '  ' || left(id,8) || '  ' || title || '  块数=' ||
       (select count(*) from chunks c where c.knowledge_id=k.id and c.chunk_type='text')
       from knowledges k where id='$id'"
done

IDS_JSON=$(printf '"%s",' "${IDS[@]}" | sed 's/,$//')
BODY=$(cat <<JSON
{"kb_id":"$KB_ID","ids":[$IDS_JSON],
 "process_config":{"chunking_config":{"chunk_size":${CHUNK_SIZE:-512},"chunk_overlap":${CHUNK_OVERLAP:-50}},
   "parser_engine_rules":[{"file_types":["xlsx"],"engine":"${ENGINE:-mineru}"}],
   "graph_enabled":false,"enable_multimodel":${MULTIMODAL:-false}}}
JSON
)

if [ "$APPLY" -eq 0 ]; then
    echo "=== DRY RUN，将提交 ==="
    echo "$BODY"
    echo "加 --apply 实际执行"
    exit 0
fi

TOKEN=$(grep -E '^TOKEN=' "$TOKEN_FILE" | head -1 | cut -d= -f2- | tr -d ' 
')
if [ -z "$TOKEN" ]; then
    echo "ERROR: $TOKEN_FILE 的 TOKEN= 为空，先填 token" >&2
    exit 1
fi

echo "=== 提交重切 ==="
curl -sS -X POST "$BASE_URL/api/v1/knowledge/batch-reparse" \
    -H "Authorization: Bearer $TOKEN" \
    -H "Content-Type: application/json" \
    -d "$BODY" | head -c 400
echo

echo "=== 轮询状态（最多 15 分钟）==="
for i in $(seq 1 60); do
    sleep 15
    LEFT=$(docker exec "$PG" psql -U postgres -d WeKnora -tAc \
      "select count(*) from knowledges where id in ($(printf "'%s'," "${IDS[@]}" | sed 's/,$//'))
       and parse_status not in ('completed','failed')")
    echo "  [$((i*15))s] 未完成: $LEFT"
    [ "$LEFT" = "0" ] && break
done

echo "=== 结果 ==="
for id in "${IDS[@]}"; do
    docker exec "$PG" psql -U postgres -d WeKnora -tAc \
      "select '  ' || left(id,8) || '  ' || title || '  块数=' ||
       (select count(*) from chunks c where c.knowledge_id=k.id and c.chunk_type='text') ||
       '  状态=' || parse_status
       from knowledges k where id='$id'"
done
