# WeKnora v0.10.0

[English](#english) · [中文](#中文) · [Full changelog](https://github.com/Tencent/WeKnora/compare/v0.9.1...v0.10.0)

## English

WeKnora v0.10.0 helps you trace model costs to the work that generated them, resume interrupted Wiki builds and review what will change before you reprocess a document.

### Model usage and budgets

Workspace owners and admins can group usage by model, agent, knowledge base or scheduled task. Set daily or monthly alerts, opt into spending limits, and choose up to five fallback chat models. Metering starts on upgrade. Enforcement and failover are off by default. A request that already emitted content, reasoning or a tool event will not be replayed.

### When an agent gets stuck

If an agent repeats the same failing call or cycles through tools without gathering new evidence, WeKnora stops the loop and asks the model to answer using what it has already learned. A browser waiting for you to sign in and a running background job get time to make progress.

### Wiki recovery

See completed pages, model calls and failure details for each document. Retry one document or a selection. When a saved plan exists, WeKnora resumes unfinished work. Large entity and concept pages can show separate notes and citations from each source, so updating one document leaves the other sources intact.

### Reprocessing documents

Single and batch reparses use the current knowledge base settings while preserving explicit per-document overrides. Review or reset those overrides before you proceed. DocReader now accepts WPS Writer, Spreadsheets and Presentation files (`.wps`, `.et` and `.dps`).

**Keep the current document searchable.** During an in-place reparse, readers can search the existing content until the replacement index is ready. Pending work is recorded so workers can recover after an interruption.

**Rebuild only the index.** To reuse saved chunks and generated questions, send `{"mode":"reembed"}` to `POST /api/v1/knowledge-bases/{id}/rebuild-index`. This calls only the embedding model for completed documents. An empty body still requests a full reparse. OpenSearch users can use this mode to restore entries previously overwritten by generated questions.

### WeCom Drive and MCP

- Select WeCom Drive spaces, folders, files, online documents and spreadsheets to sync. Imported copies inherit knowledge base permissions. Removing access at the source does not delete copies already imported.
- Map session secrets or built-in caller attributes to headers for individual MCP tool calls. Configure mappings only for trusted services. The receiving service remains responsible for authorization.

### Models and deployments

- Use MiniMax M4 reasoning through the OpenAI-compatible or Anthropic-compatible endpoint.
- When Redis is configured and the stream manager is unspecified, replicas share stream state. A reconnect can resume on another replica. Data source schedules also synchronize across replicas.
- Embedded chat separates history by host-provided visitor identity. Its file proxy serves knowledge files bound to the channel.

### Upgrade notes

**Check your integrations before upgrading.** Existing `data_analysis` selections map to `query_table`. Callers must send a document handle and a structured `query` instead of SQL. The separate `database_query` tool has been removed without granting replacement tools. Historical results remain visible.

1. Stop writes and old Wiki workers. Back up the database, storage, deployment configuration and keys. Keep the original `SYSTEM_AES_KEY`. A configured key must decode to 32 bytes.
2. Upgrade the app, UI and DocReader together using the v0.10.0 deployment files. Bundled Compose initializes a shared token. Standalone DocReader needs a matching `GRPC_AUTH_TOKEN` or mutual TLS. With the bundled Helm reader, add `GRPC_AUTH_TOKEN` to any pre-existing Secret.
3. Keep the same signing key across embed replicas and exchange old unsigned grants again. Check host allowlists and any private sandbox endpoints. Private endpoints require an explicit deployment opt-in.
4. Set `WEKNORA_VERSION=v0.10.0` in `.env`, then run `docker compose pull` and `docker compose up -d`. Helm chart `0.1.2` uses the same release tag. Verify PostgreSQL migration **137 → 147** or SQLite **53 → 61** and `dirty=false` before resuming traffic. To roll back, restore the pre-upgrade backup.

[Detailed changelog](../CHANGELOG.md) · [Deployment guide](../website-docs/01-getting-started/02-installation.md)

## 中文

这次更新可以帮你查清模型费用花在哪些任务上，接着处理没完成的 Wiki 页面，也能在重新解析前核对一份文档的具体设置。

### 模型用量与预算

空间管理员和所有者可以按模型、智能体、知识库或定时任务查看用量，设置日预算或月预算。用量从升级后开始记录。预算拦截和对话模型故障切换默认关闭。开启故障切换后，主模型限流或暂时不可用时可以尝试备用模型，已经开始输出的请求不会重放。

![按模型查看用量和预算预警](../website-docs/public/screenshots/settings-model-governance.png)

### 智能体如何结束重复调用

智能体反复遇到同一个错误，或在几个工具之间来回调用却找不到新信息时，WeKnora 会停止这轮调用，尝试根据已有结果作答。等待你接管浏览器登录、查询仍在运行的后台任务时，系统会给任务留出继续执行的时间。

### Wiki 恢复与来源说明

在「文档 Wiki 构建结果」查看完成页数、模型调用和失败原因。修复问题后可单独或批量重试，有构建计划的文档会继续处理未完成的页面。较长的实体页和概念页还可以分来源展示说明和引用。

![查看文档的 Wiki 构建进度并重试](../website-docs/public/screenshots/wiki-recovery.png)

![在同一页面对照不同来源的说明](../website-docs/public/screenshots/wiki-source-notes.png)

### 文档重解析

单篇和批量重新解析会采用知识库当前设置，保留文档单独指定的选项。也可以在确认页恢复为知识库设置。DocReader 增加对 WPS 文字、表格和演示文件的支持。

![重新解析前核对文档设置](../website-docs/public/screenshots/kb-reparse-settings.png)

**原地重解析期间仍能搜索旧内容。** 新索引就绪后才切换。系统会记录待处理的任务，进程中断后可以继续处理。

**只需更新索引时，可以跳过解析。** 向 `POST /api/v1/knowledge-bases/{id}/rebuild-index` 提交 `{"mode":"reembed"}`，可复用已解析文档的分块和生成的问题，只调用嵌入模型。请求体留空仍会触发完整重解析。旧版 OpenSearch 中被生成问题覆盖的索引条目，也可以用这种方式恢复。

### 企业微信微盘与 MCP

- 选择可见的微盘空间、文件夹、文件、在线文档和表格进行同步。导入后的副本按知识库权限开放，撤销源端授权不会自动移除已导入的内容。
- 调用 MCP 工具时可以按会话传入密钥或内置的调用者信息。在服务配置中添加动态请求头映射，只向可信服务发送所需字段。

### 模型与部署

- MiniMax M4 在兼容 OpenAI 和 Anthropic 的两种接口上都支持推理。
- 已配置 Redis 且未指定流管理方式时，多副本共享流状态。对话断线后，另一台实例也能继续发送消息。数据源的定时同步设置会在副本间同步。
- 嵌入聊天按宿主提供的访客身份隔离历史记录，文件代理只提供渠道关联的知识库文件。

### 升级须知

**先检查工具调用。** 原来选用 `data_analysis` 的智能体会自动改用 `query_table`。直接调用方要改传授权文档句柄和结构化 `query` 参数。`database_query` 已移除，不自动授予替代工具，历史结果仍可查看。

1. 停止写入与旧 Wiki 处理进程，备份数据库、文件、配置和密钥。沿用原 `SYSTEM_AES_KEY`，已配置的值必须能解码为 32 字节。
2. 使用本版部署文件同步更新应用、前端和 DocReader。主 Compose 自动初始化内部令牌。独立部署需在两端设置相同的 `GRPC_AUTH_TOKEN` 或使用双向 TLS。Helm 启用内置 DocReader 且使用已有 Secret 时，先补上 `GRPC_AUTH_TOKEN`。
3. 嵌入聊天的所有副本需要使用相同的签名密钥，旧的未签名短期令牌需要重新交换。核对宿主域名白名单。使用私网沙箱端点的部署需显式授权。
4. Compose 在 `.env` 设置 `WEKNORA_VERSION=v0.10.0`，执行 `docker compose pull` 和 `docker compose up -d`。Helm chart `0.1.2` 默认使用同版镜像。确认 PostgreSQL **137 → 147** 或 SQLite **53 → 61** 且 `dirty=false`。回退时请恢复升级前备份。

[完整升级说明](../website-docs/07-releases/v0.10.0.md) · [数据库迁移对照](../website-docs/06-development/02-database-schema.md)
