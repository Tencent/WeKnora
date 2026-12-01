#!/usr/bin/env bash
# A 阶段：3 个文档重切，验证「改切块参数 → 解析缓存命中」
#
# 基线 = KB 当前生效配置（parent-child 开、child_chunk_size=384、xlsx 走 anydoc）。
# 变体 = child_chunk_size（parent-child 开启时，它才是决定检索粒度的参数；
#        chunk_size 不参与父子切块，只有 separators/strategy 受它影响）。
#
# 前置：token 写在 F:\WorkBuddyProjects\docker\.weknora-token 的 TOKEN= 后面
# 用法：bash deploy/devstack/rechunk-test.sh [--apply]
#   不加 --apply 只打印将要提交的请求，不真的重切
#
# 可调参数：
#   CHILD_SIZE=384|512      子块大小（默认 512，KB 基线是 384）
#   PARENT_CHILD=0          关闭 parent-child，此时改用 CHUNK_SIZE 控制块大小
#   CHUNK_SIZE=1000         仅 PARENT_CHILD=0 时生效
#   CHUNK_OVERLAP=140       仅 PARENT_CHILD=0 时生效
#   ENGINE=anydoc           xlsx 解析引擎，必须与 KB 当前配置一致，否则解析缓存必 miss
#   MULTIMODAL=false        图片多模态

set -euo pipefail

# 宿主访问 LAN IP 有 hairpin 限制（返 000），必须用回环地址
BASE_URL="${BASE_URL:-http://127.0.0.1:8080}"
TOKEN_FILE="${TOKEN_FILE:-F:/WorkBuddyProjects/docker/.weknora-token}"
KB_ID="${KB_ID:-3e33cfc3-05b9-4144-83c4-b42a1e10835a}"     # 六爻项目知识库
PG="${PG:-WeKnora-postgres}"
PG_USER="${PG_USER:-postgres}"
PG_DB="${PG_DB:-WeKnora}"

APPLY=0
[ "${1:-}" = "--apply" ] && APPLY=1

PARENT_CHILD="${PARENT_CHILD:-1}"
if [ "$PARENT_CHILD" = "1" ]; then
    CHILD_SIZE="${CHILD_SIZE:-512}"
    CHUNK_JSON="\"chunk_size\":1000,\"chunk_overlap\":140,\"enable_parent_child\":true,\"parent_chunk_size\":8192,\"child_chunk_size\":$CHILD_SIZE"
    MODE_DESC="parent-child=on child=$CHILD_SIZE"
else
    CHUNK_SIZE="${CHUNK_SIZE:-1000}"
    CHUNK_OVERLAP="${CHUNK_OVERLAP:-140}"
    CHUNK_JSON="\"chunk_size\":$CHUNK_SIZE,\"chunk_overlap\":$CHUNK_OVERLAP,\"enable_parent_child\":false"
    MODE_DESC="parent-child=off chunk=$CHUNK_SIZE overlap=$CHUNK_OVERLAP"
fi

# 用真实 doc id 覆盖样本（脚本内置的是占位，实际从 DB 取）
if [ -n "${DOC_IDS:-}" ]; then
    IFS=',' read -r -a IDS <<< "$DOC_IDS"
else
    mapfile -t IDS < <(docker exec "$PG" psql -U "$PG_USER" -d "$PG_DB" -tAc \
      "select k.id from knowledges k join knowledge_bases kb on k.knowledge_base_id=kb.id
       where kb.name='六爻项目知识库' and k.file_type='xlsx'
         and k.file_size between 2000000 and 6000000
       order by k.file_size limit 3")
fi

echo "=== 样本（3 个 xlsx）==="
for id in "${IDS[@]}"; do
    docker exec "$PG" psql -U "$PG_USER" -d "$PG_DB" -tAc \
      "select '  ' || left(id,8) || '  ' || title || '  子块=' ||
       (select count(*) from chunks c where c.knowledge_id=k.id and c.chunk_type='text' and c.deleted_at is null) ||
       '  父块=' ||
       (select count(*) from chunks c where c.knowledge_id=k.id and c.chunk_type='parent_text' and c.deleted_at is null) ||
       '  缓存=' || (case when parse_cache_path='' then '无' else '有' end)
       from knowledges k where id='$id'"
done

echo "=== 模式：$MODE_DESC / engine=${ENGINE:-anydoc} / graph=off / question=off / multimodal=${MULTIMODAL:-false} ==="

IDS_JSON=$(printf '"%s",' "${IDS[@]}" | sed 's/,$//')
BODY=$(cat <<JSON
{"kb_id":"$KB_ID","ids":[$IDS_JSON],
 "process_config":{"chunking_config":{$CHUNK_JSON},
   "parser_engine_rules":[{"file_types":["xlsx"],"engine":"${ENGINE:-anydoc}"}],
   "graph_enabled":false,"enable_multimodel":${MULTIMODAL:-false},
   "question_generation_config":{"enabled":false}}}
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
    LEFT=$(docker exec "$PG" psql -U "$PG_USER" -d "$PG_DB" -tAc \
      "select count(*) from knowledges where id in ($(printf "'%s'," "${IDS[@]}" | sed 's/,$//'))
       and parse_status not in ('completed','failed')")
    echo "  [$((i*15))s] 未完成: $LEFT"
    [ "$LEFT" = "0" ] && break
done

echo "=== 结果 ==="
for id in "${IDS[@]}"; do
    docker exec "$PG" psql -U "$PG_USER" -d "$PG_DB" -tAc \
      "select '  ' || left(id,8) || '  ' || title || '  子块=' ||
       (select count(*) from chunks c where c.knowledge_id=k.id and c.chunk_type='text' and c.deleted_at is null) ||
       '  父块=' ||
       (select count(*) from chunks c where c.knowledge_id=k.id and c.chunk_type='parent_text' and c.deleted_at is null) ||
       '  状态=' || parse_status || '  缓存=' ||
       (case when parse_cache_path='' then '无' else '有' end)
       from knowledges k where id='$id'"
done
