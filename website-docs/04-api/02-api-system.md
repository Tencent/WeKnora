# API 参考：系统与平台管理

提供部署级系统信息和平台管理接口，包括全局设置、任务队列、平台 API Key、跨空间审计和用户密码重置。功能说明见[平台管理与系统管理员](../03-features/20-platform-admin.md)。

`/system/admin/*` 全组挂 `SystemAdmin()` 守卫；平台 API Key 按能力细分（`system_settings_read/manage`、`system_runtime_read/manage`、`system_tenants_read/manage`、`system_audit_read`）。

## 系统信息（/api/v1/system）

Handler: `internal/handler/system.go`。API key：`manage_vector_stores`/full。本组响应使用 `{"code":0,"msg":"success","data":...}` 包装。

### GET /api/v1/system/capabilities

Viewer+；API Key 可读。返回 `{code:0,data:{edition,capabilities}}`，每个 capability 给出 supported/reason。前端据部署版本、实际注册路由和 Docker 开关控制菜单入口；隐藏菜单不代替后端权限校验。

```bash
curl "$BASE/api/v1/system/capabilities" -H "Authorization: Bearer $TOKEN"
```

`capabilities` 中的 `settings.sandbox.host` 表示当前部署能否使用本机操作系统沙箱，目前仅 macOS 原生桌面应用可能为 supported。

### POST /api/v1/system/host-project-dir

用途：在运行 WeKnora 的本机弹出系统文件夹选择框，供新会话绑定本机项目目录（v0.8.2 起，仅原生桌面应用）。权限：Viewer+，仅 JWT，API Key 一律拒绝。无请求体。

响应：200 `{"code":0,"msg":"success","data":{"dir":"/Users/me/project"}}`，用户取消选择时 `dir` 为空字符串；非桌面部署返回 404。

### GET /api/v1/system/info

用途：系统版本与引擎信息。权限：Viewer+。

响应：200 `{"code":0,"msg":"success","data":{version,edition,commit_id,build_time,go_version,keyword_index_engine,vector_store_engine,graph_database_engine,minio_enabled,db_version,started_at,uptime_seconds}}`

```bash
curl $BASE/api/v1/system/info -H "Authorization: Bearer $TOKEN"
```

### GET /api/v1/system/parser-engines

用途：解析引擎列表与 DocReader 连接状态。权限：Viewer+。

响应：200 `{"code":0,"msg":"success","data":[...],"docreader_addr","docreader_transport","connected"}`

```bash
curl $BASE/api/v1/system/parser-engines -H "Authorization: Bearer $TOKEN"
```

### POST /api/v1/system/parser-engines/check

用途：用给定配置探测解析引擎（`types.ParserEngineConfig` 请求体）。权限：Admin+。

响应：200，同上。

```bash
curl -X POST $BASE/api/v1/system/parser-engines/check -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{}'
```

### POST /api/v1/system/docreader/reconnect

用途：重连进程全局 DocReader 单例。权限：仅 SystemAdmin（JWT 会话；不支持 API Key）。请求体：`{"addr":"host:port"}`（`binding:"required"`）。

响应：200 `{"code":0,"msg":"连接成功",...,"connected":true}`

```bash
curl -X POST $BASE/api/v1/system/docreader/reconnect -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"addr":"docreader:50051"}'
```

### GET /api/v1/system/storage-engine-status

用途：对象存储引擎可用性。权限：Viewer+。

响应：200 `{"code":0,"msg":"success","data":{"engines":[{name,allowed,available,description}],"allowed_providers":[...],"minio_env_available":bool}}`

```bash
curl $BASE/api/v1/system/storage-engine-status -H "Authorization: Bearer $TOKEN"
```

### POST /api/v1/system/storage-engine-check

用途：校验存储配置（SSRF 防护后探测）。权限：Admin+。请求体：`provider`（必填，`minio/cos/tos/s3/oss/ks3/obs`）+ 对应 `minio|cos|tos|s3|oss|ks3|obs` 配置对象。

响应：200 `{"code":0,"data":{"ok","message","bucket_created"}}`

```bash
curl -X POST $BASE/api/v1/system/storage-engine-check -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"provider":"minio","minio":{"endpoint":"minio:9000"}}'
```

## 系统管理（/api/v1/system/admin，SystemAdmin 专属）

组级挂载 `SystemAdmin()` 守卫（始终强制，不受 EnableRBAC 影响）；平台 API key 需对应 `system_*` capability。本组读取接口多返回原始行/数组（无包装）。Handler: `internal/handler/system.go`、`internal/handler/audit_log.go`。

### POST /api/v1/system/admin/promote

用途：授予 SystemAdmin。请求体：`user_id`（UUID，优先）或 `email`（二选一）。

响应：200 `UserInfo`（原始对象）。

```bash
curl -X POST $BASE/api/v1/system/admin/promote -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"email":"admin@ex.com"}'
```

### POST /api/v1/system/admin/revoke

用途：撤销 SystemAdmin。请求体：`{"user_id":"..."}`（`binding:"required"`）。

响应：200 `UserInfo`

```bash
curl -X POST $BASE/api/v1/system/admin/revoke -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"user_id":"u-1"}'
```

### GET /api/v1/system/admin/list

用途：SystemAdmin 列表。查询参数：`offset`（默认 0）、`limit`（默认 50，上限 200）。

响应：200 `{"total":N,"admins":[UserInfo]}`

```bash
curl $BASE/api/v1/system/admin/list -H "Authorization: Bearer $TOKEN"
```

### POST /api/v1/system/admin/users/create

仅系统管理员；此接口不开放给 platform API Key。请求字段：username（2–50 字符）、email（合法邮箱）、password（可选或 null 自动生成）。显式空字符串仍要经过密码策略校验，不视为自动生成。

| HTTP 状态 | 响应与含义 |
| --- | --- |
| 201 | `{user:UserInfo,generated_password?}`，新建；仅自动生成时返回密码 |
| 200 | `{user:UserInfo}`，已有身份，不修改账号或密码 |
| 400 | 参数或密码策略不满足 |
| 409 | 邮箱与用户名对应不同身份 |

这是原始响应对象，没有 success/data 包装，也没有 idempotent 字段。用 HTTP 状态区分新增与已有账号。空间分配遵循 auth.default_tenant_mode。

```bash
curl -i -X POST "$BASE/api/v1/system/admin/users/create" \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"username":"alice","email":"alice@example.com"}'
```

### POST /api/v1/system/admin/users/reset-password

用途：重置用户密码。请求体：`email`（`binding:"required,email"`）、`new_password`（`binding:"required"`）。

响应：200 `{"message":"Password reset successfully"}`

```bash
curl -X POST $BASE/api/v1/system/admin/users/reset-password -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"email":"a@ex.com","new_password":"newpass1"}'
```

### GET /api/v1/system/admin/api-keys

用途：平台 API key 列表（掩码）。

响应：200 `{"success":true,"data":[{id,name,api_key,capabilities,expires_at_unix,...}]}`

```bash
curl $BASE/api/v1/system/admin/api-keys -H "Authorization: Bearer $TOKEN"
```

### POST /api/v1/system/admin/api-keys

用途：创建平台 API key（明文仅返回一次）。请求体：`name`（非空）、`capabilities`（`system_*` 列表，必填）、`expires_at_unix`（可选，须为未来时间）。

响应：201 `{"success":true,"data":{...,"api_key":"<明文>","token":"<明文>"}}`

```bash
curl -X POST $BASE/api/v1/system/admin/api-keys -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"name":"ops","capabilities":["system_tenants_read"]}'
```

### DELETE /api/v1/system/admin/api-keys/:key_id

用途：删除平台 API key。

响应：200 `{"success":true}`

```bash
curl -X DELETE $BASE/api/v1/system/admin/api-keys/3 -H "Authorization: Bearer $TOKEN"
```

### GET /api/v1/system/admin/settings 与 GET /api/v1/system/admin/settings/:key

用途：平台运行时设置列表 / 单项（平台 key 需 `system_settings_read|manage`）。

响应：200 `[SystemSetting]` / `SystemSetting`（原始，无包装；字段：`key,value,value_type,description,last_modified_by,last_modified_at`）。

```bash
curl $BASE/api/v1/system/admin/settings -H "Authorization: Bearer $TOKEN"
```

### PUT /api/v1/system/admin/settings/:key

用途：更新设置（平台 key 需 `system_settings_manage`）。请求体：`{"value":<任意 JSON，按注册表类型校验>}`（必填）。

响应：200 `SystemSetting`

```bash
curl -X PUT $BASE/api/v1/system/admin/settings/default_storage_quota -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"value":10737418240}'
```

### DELETE /api/v1/system/admin/settings/:key

用途：恢复设置默认值。

响应：200 `{"success":true}`

```bash
curl -X DELETE $BASE/api/v1/system/admin/settings/default_storage_quota -H "Authorization: Bearer $TOKEN"
```

### GET /api/v1/system/admin/runtime/documents

系统管理员按资料读取持久进度。平台 API Key 要求 `system_runtime_read`。查询参数：`status`（默认 `unfinished`，可选 `all`、`failed`、`completed`）、`page`（1–10000）、`page_size`（1–100，默认 25）、`kb_id`、`search`（标题、文件名或知识库名，最多 200 字符）。

返回 `data.documents`、`total`、`page`、`page_size`。每份资料包含当前 `attempt`、`ingestion_status`、`wiki_status`、`wiki_pending`、`wiki_retries`、`failure_count`、`can_start` 和阶段元数据 `stages`。`ingestion_status=ready` 表示主要入库已完成；`wiki_status` 单独表示后续 Wiki 状态。历史失败计数与当前状态独立。

### GET /api/v1/system/admin/runtime/documents/:knowledge_id

权限同列表接口。返回 `data.document`、`failures` 和 `has_more_failures`。失败记录按时间倒序，最多 50 条；错误预览最多 2048 字符。原任务载荷及阶段输入、输出不返回。资料不存在或已删除返回 404。

### POST /api/v1/system/admin/runtime/documents/wiki-start

系统管理员启动已有的可领取 Wiki 待办，平台 API Key 要求 `system_runtime_manage`。单份请求为 `{"knowledge_id":"doc-id","count":1}`；批量请求为 `{"count":10,"knowledge_base_id":"kb-id","search":"可选搜索"}`，数量范围 1–100。

只安排已完成主要入库且启用 Wiki 的资料，按待办最早 ID 排序，每次最多扫描 1000 个候选；跳过处理中或已有同一触发任务的资料。不会创建新的资料待办、重置失败次数或移除失败历史。返回 `data.requested`、`started`（此次接收的资料数）、`already_queued`（候选扫描中已存在的触发任务数）。数量只限制本次提交，现有自动队列仍继续运行。

队列中途不可用返回 503，`data` 保留已经接收的数量。稳定任务 ID 避免重复请求创建相同触发任务；资料完成情况由进度接口读取。启动继续受原知识库和模型并发限制，成功入队操作写入系统审计日志。

### GET /api/v1/system/admin/knowledge-usage

用途：SystemAdmin 跨工作区查看各知识库的文档使用统计总览与分页汇总。**仅 SystemAdmin JWT 可调用；该路由不在 API Key 放行清单中，API Key（含 MCP）默认返回 403。**

| 查询参数 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `from` | string | 否 | 起始日期 `YYYY-MM-DD`（部署时区），默认 30 天窗口 |
| `to` | string | 否 | 结束日期 `YYYY-MM-DD` |
| `tenant_id` / `workspace_id` | uint64 | 否 | 工作区过滤（`workspace_id` 是别名） |
| `search` | string | 否 | 知识库或工作区名称包含匹配，最多 200 字符 |
| `sort` | string | 否 | `retrieve_requests`（默认）、`cited_answers`、`zero_usage_total`、`document_total` |
| `page` | int | 否 | 页码，从 1 开始，默认 1 |
| `page_size` | int | 否 | 每页条数 1–100，默认 20 |

响应：`200 {"success":true,"data":{"timezone","from","to","summary":{...},"workspaces":[{"tenant_id","tenant_name"}],"items":[...],"total","page","page_size"}}`。

- `summary`：`workspace_count`、`knowledge_base_count`、`document_total`、`active_document_total`、`zero_usage_total`、`retrieve_requests`、`retrieve_chunk_hits`、`cited_answers`、`cited_chunks`。
- `items[]`：`tenant_id`、`tenant_name`、`knowledge_base_id`、`knowledge_base_name`、`document_total`、`active_document_total`、`zero_usage_total`、`retrieve_requests`、`retrieve_chunk_hits`、`cited_answers`、`cited_chunks`、`last_used_at`。

```bash
curl "$BASE/api/v1/system/admin/knowledge-usage?from=2026-12-01&to=2026-12-22&page=1&page_size=20" \
  -H "Authorization: Bearer $TOKEN"
```

### GET /api/v1/system/admin/knowledge-usage/:kb_id

用途：SystemAdmin 跨工作区下钻单个知识库的使用统计；无需成为该库所属工作区成员。**仅 SystemAdmin JWT 可调用；API Key（含 MCP）默认返回 403。**

查询参数：`from`、`to`（`YYYY-MM-DD`，含端点，默认最近 30 天）、`top_limit` / `top`（默认 50，上限 500）。

响应：`200 {"success":true,"data":{...KnowledgeUsageStatsResponse 字段...,"tenant_id","tenant_name","knowledge_base_name"}}`；知识库不存在返回 404，参数非法返回 400。

```bash
curl "$BASE/api/v1/system/admin/knowledge-usage/kb-1?from=2026-12-01&to=2026-12-22" \
  -H "Authorization: Bearer $TOKEN"
```

### GET /api/v1/system/admin/runtime/queues

用途：asynq 队列深度与并发状态（Lite 模式返回 `available:false`；平台 key 需 `system_runtime_read|manage`）。

响应：200 `{"available",upstream_concurrency,parse_concurrency,wiki_concurrency,pools,queues,model_limiter_available,models,timestamp}`

```bash
curl $BASE/api/v1/system/admin/runtime/queues -H "Authorization: Bearer $TOKEN"
```

### GET /api/v1/system/admin/runtime/queues/:queue/tasks

用途：队列任务列表。查询参数：`state`（`pending/active/scheduled/retry/archived/completed`）、`cursor`、`page_size`（默认 20，上限 100）。

响应：200 `{"available","tasks":[RuntimeTaskInfo],"page_size","has_more","next_cursor"}`

```bash
curl "$BASE/api/v1/system/admin/runtime/queues/default/tasks?state=pending" -H "Authorization: Bearer $TOKEN"
```

### POST /api/v1/system/admin/runtime/queues/:queue/tasks/:task_id/actions/:action

用途：任务操作（`action` ∈ `cancel/run_now/delete`；平台 key 需 `system_runtime_manage`）。

响应：200 `{"success":true}`

```bash
curl -X POST $BASE/api/v1/system/admin/runtime/queues/default/tasks/t-1/actions/cancel \
  -H "Authorization: Bearer $TOKEN"
```

### DELETE /api/v1/system/admin/runtime/queues/:queue/archived

用途：清空归档任务。

响应：200 `{"success":true,"deleted":N}`

```bash
curl -X DELETE $BASE/api/v1/system/admin/runtime/queues/default/archived -H "Authorization: Bearer $TOKEN"
```

### POST /api/v1/system/admin/tenants/apply-default-storage-quota

用途：把当前默认存储配额批量写到全部空间（平台 key 需 `system_tenants_manage`）。无请求体。

响应：200 `{"affected":N,"quota_bytes":N,"quota_gb":N}`

```bash
curl -X POST $BASE/api/v1/system/admin/tenants/apply-default-storage-quota -H "Authorization: Bearer $TOKEN"
```

### GET /api/v1/system/admin/audit-log

用途：平台级审计日志（tenant_id=0 行；平台 key 需 `system_audit_read`）。查询参数同空间审计（`after_id/limit/action/outcome/actor`）。Handler: `internal/handler/audit_log.go`

响应：200 `{"success":true,"data":[AuditLog],"next_cursor":N}`

```bash
curl $BASE/api/v1/system/admin/audit-log -H "Authorization: Bearer $TOKEN"
```

## 实现参考

路由注册：`internal/router/routes_auth_tenant.go` 的 `RegisterSystemAdminRoutes` 与 `RegisterSystemRoutes`。Handler：`internal/handler/system.go`、`internal/handler/audit_log.go`。


## 平台用户管理

以下接口仅系统管理员的用户会话可访问，API Key 不开放。

### GET /api/v1/system/admin/users

分页列出整个部署的用户。查询参数 `q` 可选，按用户名或邮箱不区分大小写模糊匹配（包含正常与已停用账号）；`offset` 默认 0；`limit` 默认 50，最大 200。响应为未包装对象 `{"users":[UserInfo],"offset":0,"limit":50,"has_more":false}`，不返回密码或哈希。

### POST /api/v1/system/admin/users/status

请求体 `{"user_id":"目标用户 ID","is_active":false}`，两个字段都必填。停用会吊销目标用户的已有会话；不能停用自己或最后一位启用的系统管理员（400），用户不存在返回 404。成功返回 `{"message":"User status updated","user":UserInfo,"is_active":false}`。创建账号与重置密码仍使用上文的 `/users/create`、`/users/reset-password`。

## 模型目录（/api/v1/system/admin/model-catalog）

仅系统管理员用户会话可访问，API Key 不开放此组接口。

| 方法与路径 | 作用 |
| --- | --- |
| `GET /system/admin/model-catalog` | 返回当前 `version`、`baseline`、管理员 `overlay`、最近 20 个历史版本，以及 `builtin` / `deployment` / `effective` 目录 |
| `POST /system/admin/model-catalog/preview` | 校验覆盖文档并返回候选目录（仅 `effective` 与规范化后的 `overlay`，`history` / `builtin` / `deployment` 为 `null`），不持久化、不发布 |
| `PUT /system/admin/model-catalog` | 校验、保存新版本并发布；审计仅记录版本元信息 |

预览和发布使用相同请求体：

```json
{
  "version": 0,
  "baseline": "GET 返回的部署基线标识",
  "overlay": {
    "providers": {
      "openai": {
        "models": [{"id": "gpt-5", "context_window": 128000}]
      }
    }
  }
}
```

响应为未包装的目录状态对象。每个厂商条目额外带 `model_thinking_levels`（按对话模型 id 列出开启思考后可选的等级，已合并厂商映射与协议能力）和 `vendor_thinking_levels`（未单独配置等级的模型所用的厂商默认等级）。非法文档返回 400；版本过期或请求实例的部署基线不一致返回 409。发布先持久化再切换本实例，其他实例约 5 秒内同步。回滚使用历史 `overlay` 配合当前 `version` / `baseline` 再次发布。完整规则和限制见[模型管理](../03-features/06-models.md#系统管理员维护模型目录)。
