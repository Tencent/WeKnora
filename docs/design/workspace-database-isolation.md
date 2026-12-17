# Workspace 独立数据库 —— 设计与实施

本文是 `feature/dedicated-pg-chunk-store` 上「知识内容平面隔离」的**唯一设计文档**：目标态、状态机、路由、共享兼容、检索与迁移基础设施、验收。它取代早期「除白名单外全部租户表搬进独立库」的方案 A 目标态，以及本分支所有半成品 review 稿。

## 0. 决策基线

| 编号 | 决定 |
|---|---|
| D1 | 独立库只承载**知识内容平面**：`chunks`、`chunk_revisions`、`chunk_images`、`embeddings`；其余表全部留主库 |
| D2 | 只按**数据归属租户**显式路由（`Router.For(ctx, ownerTenantID)` / ID 前缀），不按请求的 ctx 隐式路由 |
| D3 | 仅新空空间可绑定，单向不可逆、无解绑、无在线迁移；绑定前置到开通流程 |
| D4 | 前缀 ID 只用于 chunk 家族，不推广到其他租户域主键 |
| D5 | 不做 outbox/Saga、不做 P4 裁表、不做跨租户 sweep 遍历 |

**范围界定**：主库对该 workspace 只保留知识库相关的元数据与控制面数据；主库整体仍承载全平台控制面数据，以及所有未启用独立库的 workspace 的全部数据。

## 1. 数据归属

独立库承载四张表：`chunks`、`chunk_revisions`、`chunk_images`、`embeddings`。`embeddings` 必须与 chunks 同库，因为 `postgres/repository.go` 的 `liveChunkPredicate` 在同一条 SQL 里 JOIN 两者。

- **正文内容在独立库**：`chunks.content`、`SourceContent`、`ContextHeader`、`chunk_revisions.content`、`chunk_images.caption/ocr_text`，以及摘要、FAQ、实体、wiki 页等以各种 `ChunkType` 存在的派生文本。
- **元数据在主库**：`knowledge_bases`、`knowledges`、标签关系、共享与授权表、租户目录、全局 catalog，以及 sessions、messages、memory、audit、wiki 原表、task_* 等全部其他租户表。`knowledges` 是文档处理状态机的中心（任务认领、出库标记、配额事务、标签引用计数、资源授权、Agent SQL 工具、跨租户扫描），搬迁成本远高于收益。
- **原始文件字节不在任何数据库**：`knowledge_create.go:212` 交给 `resolveFileService` 写入 workspace 自己的 `storage_backends` 实例。需要文件级隔离时给该空间配独立后端即可，无需改代码。
- **ID 与关联**：`knowledge.id` / `knowledge_base.id` 是无前缀 UUID，留主库；`chunk.id` 是 10 hex 租户前缀 + 26 hex 随机的 36 位 ID（`internal/chunkid`）。chunk 家族的表没有外键，跨库靠稳定 ID 在应用层两次批量查询加内存拼装。D3 的不可逆性保证老 UUID 永远只在主库，前缀因此是完整路由键。

## 2. 状态机：`tenants.data_store_mode`

| 取值 | 含义 | 能否绑定 |
|---|---|---|
| `NULL` | 未决：新开通，从未创建知识库 | ✅ 唯一一次机会 |
| `primary` | 已封窗，用主库（终态） | ❌ |
| `dedicated` | 已启用独立库（终态） | ❌ |

`000146_tenant_workspace_store`（sqlite `000060`）在加 `workspace_store_config` 的同时加 `data_store_mode` 并回填，把存量 workspace 全部置为终态，功能上线前已存在的空间默认不开放。

- **封窗**：`knowledgeBaseRepository.CreateKnowledgeBase` 在同一事务里先 `UPDATE tenants SET data_store_mode='primary' WHERE id=? AND data_store_mode IS NULL`，再插入 KB。所有建库路径（含临时 KB、评测 KB）都汇聚到这一个落点，因此"创建过"以这个标记为准，删除 KB 不会重开窗口。
- **绑定**：`WorkspaceStoreHandler.bindLocked` 用 `WHERE ... AND data_store_mode IS NULL` 的 CAS 同时写入 `workspace_store_config`（AES-GCM 加密，`json:"-"`）和 `dedicated`。两个 CAS 更新同一行：PG 在 READ COMMITTED 下拿到行锁后重新校验谓词，SQLite 单写者，恰好一个成功。没有 KB/chunk 计数、没有 `FOR UPDATE` 手工锁、没有租户域表扫描。
- **预检与建表**：`database.PrepareWorkspaceStore` 是绑定和启动升级共用的入口。它先用 `workspacedb.TestConnection` 检查连通性、权限和能力（vector、pg_search、uuid-ossp、pg_trgm），再依次执行 `RunWorkspaceStoreMigrations` 与 `RunRetrieverMigrations`；都在事务外执行，失败时状态不变、可重试。终态复用检查防止同一个 `addr + database` 被两个 workspace 绑定。
- **错误码**：`2202` 已启用、`2203` 窗口已关闭、`2204` 预检失败（可重试）。接口层强制校验，前端仅置灰。
- **API**：`GET /system/admin/tenants/:id/workspace-store` 返回 `mode`、`can_bind` 与脱敏配置；`PUT` 仍为 SystemAdmin 独占。
- **入口**：前端面板位于「系统设置 → 空间默认值 → 独立存储」，作用于当前工作空间。它不能放进知识库编辑器：能打开编辑器的空间必然已创建过知识库，窗口已经关闭。

## 3. 路由层

- `workspacedb.Router.For(ctx, tenantID)` 按**数据归属租户**查 `tenants.data_store_mode`；`primary` 返回主库，`dedicated` 打开 `workspacedb.OpenConnection` 得到的连接池。singleflight 惰性打开、SSRF-safe dialer、按租户缓存连接池（全局上限 `WORKSPACE_STORE_MAX_STORES` 默认 64、空闲 TTL 30min LRU）。
- **只缓存终态**。未决租户不缓存，每次按主键查一次：终态不可变，多副本天然一致，不需要跨进程失效。这修复了早期实现会缓存「未绑定→主库」、绑定后另一副本继续把分片写进主库的问题。
- **只有 `dedicated` 占用池预算**。`primary` 只记在一个不设上限的集合里，用来省掉后续的租户查询；存量空间全部是 `primary`，若它们也计入预算，活跃空间数超过上限时所有空间都会读写失败。
- **淘汰即回收**。池被 LRU 淘汰后进入待关闭列表，一旦没有连接被占用就关闭；检索注册表按工作空间只保留一个托管引擎，池更换时替换旧条目，不随时间累积。
- `dedicated` 但配置缺失、无法解密，或 `data_store_mode` 取值未知时**返回错误、绝不回落到主库**。
- `ForContext` 与 `RoutedConnPool` 已删除。ctx 里是调用方租户而不是数据归属租户，隐式路由会让共享 Agent、按 token 查找的渠道表、系统审计视图选错库。控制面仓储直接用主库句柄，不再需要 `PrimaryOf` 固定。

## 4. 检索与共享兼容

- 规则 2（`factory.go`）：未绑向量库的 KB 按 `kb.TenantID` 走独立库托管的检索引擎。共享 KB 的归属租户是源空间，因此天然路由到源库。
- 跨空间 `/knowledge-search` 按 `(VectorStoreID, OwnerTenantID)` 分组扇出，回填用 `ListChunksByIDOnly` → `connForIDs` 按 ID 前缀分区；混合租户批次被 `connForChunks` 拒绝。
- `graphSearchEvidenceRepository` 用 `Router.For(ctx, tenantID)` 显式读独立库的 chunk 证据，再用主库批量查 `knowledges` 元数据做内存过滤（禁止跨库 JOIN）。
- `wiki_recovery` 与 `session_secret` 保持单库 SQL，只有 chunk 查询走路由；它们读写的 span/task/session 表都在主库。
- `DatabaseQueryTool` 在知识范围内有任一归属空间为 `dedicated` 时（调用方自己，或共享知识库的源空间），从允许表里去掉 `chunks`，避免 Agent 在主库查分片静默返回空。
- 共享列表、viewer/editor 权限、共享 Agent、复制式共享全部在主库闭环，不受影响。源库不可用时返回 `ErrVectorStoreUnavailable` 或 `ErrWorkspaceStoreIndexMissing`，不静默返回空。

## 5. 一致性

数据面事务在独立库内闭合（`knowledge_publication.go` 的 `withChunkTx` 与 chunk 仓储的 Router 是同一个连接池）。建库、改名、共享只写主库；删库沿用现有软删加异步按租户幂等清理。发布双事务是唯一跨库写入：chunk 事务先提交、主库行锁全程持有、worker 重投时对账，不引入 2PC 或 outbox。

## 6. 检索后端与独立库迁移基础设施

**关键词检索只支持一个后端**：`pg_search`（ParadeDB）。主库与独立库上的 PostgreSQL 检索引擎共用同一套 SQL 形状，`postgres/repository.go` 只探测 `paradedb.score` / `pgsearch.score` 两种兼容函数名，不做第二套后端探测。

| 项 | `pg_search`（ParadeDB） |
|---|---|
| 建索引 | `USING bm25 (id, knowledge_base_id, content, ...)` + `key_field` / `text_fields(chinese_lindera)` |
| 匹配条件 | `content \|\|\| ?` |
| 评分 | `paradedb.score(id)` / `pgsearch.score(id)`，正分 |
| 排序 | `ORDER BY score DESC` |

**能力预检与运维前置**：`workspacedb.TestConnection`（`workspacedb/store.go`）探测 `vector` / `pg_search`，并检查 `uuid-ossp`、`pg_trgm`；`RetrievalReady()` 要求 `vector` + `pg_search`。缺少 `pg_search` 的托管 PostgreSQL 只能存放业务数据，检索需另选独立检索引擎，也不能作为独立库绑定——`migrations/retriever/000001` 会 `RAISE EXCEPTION`，是有意的 fail loud。能力探测本身只读，也不要求 DBA 预置文本搜索配置；扩展由迁移安装，检索迁移只做 `CREATE EXTENSION IF NOT EXISTS pg_search`。

**迁移集控制**：控制点不是文件名，而是用哪个 FS 打开 migrate 实例 + 传给它的 DSN。`MigrationOptions.MigrationFS` / `MigrationSubdir` 覆盖默认的 `migrations.VersionedFS`，DSN 上的 `x-migrations-table` 决定版本表，`app.skip_embedding` 决定 `embeddings` 相关 DDL 是否执行。

| 库 | 入口 | 迁移源 | 版本表 | 条件 |
|---|---|---|---|---|
| 主库 | 启动 `RunMigrationsWithOptions` | `VersionedFS` / `versioned` | `schema_migrations` | `RETRIEVE_DRIVER` 含 `postgres` → `skip_embedding=false` |
| 独立库业务表 | `RunWorkspaceStoreMigrations` | `VersionedFS` / `versioned` | 该库自己的 `schema_migrations` | 固定 `skip_embedding=true` |
| 独立库检索索引 | `RunRetrieverMigrations` | `RetrieverFS` / `retriever` | `retriever_schema_migrations` | 调用前必须 `RetrievalReady()` |

`RunRetrieverMigrations` 只有一个调用方 `database.PrepareWorkspaceStore`，它在独立库 DSN 上运行，并被 `workspacestore.go` 的 `Bind`（要求具备检索能力）和 `container.go` 的 `migrateBoundWorkspaceStores`（启动时 best-effort 补跑）调用。主库启动迁移从不调用它，所以检索专用迁移集必须用独立版本表。两组迁移用同一个 `Addr`/`Database`，因此独立库里 `chunks` 与 `embeddings` 同库，`liveChunkPredicate` 保留不变。

`000002`、`000008`、`000011` 三个已发布的迁移保持原样，只服务于自带 `pg_search` 的主库。独立库跑同一套 `versioned` 迁移时由 `app.skip_embedding=true` 跳过 embeddings 相关 DDL，检索索引交给 `migrations/retriever/000001`，两套版本表互不干扰。

## 7. 验收

`go build ./...`、`npx vue-tsc --noEmit`，以及
`go test ./internal/application/repository/ ./internal/container/ ./internal/handler/ ./internal/database/... ./internal/chunkid/ ./internal/application/service/retriever/ ./internal/agent/tools/ -count=1` 通过；`internal/application/service` 包改动相关的用例按 `-run` 单独运行。

单测覆盖：状态机三态与封窗、绑定 CAS 与终态错误码、同库防复用、非内容平面表不关闭窗口、未决不缓存、`dedicated` 配置缺失 fail closed、未知模式 fail closed、`primary` 不占池预算、池预算耗尽与淘汰后关闭、chunk 前缀路由、共享回填、检索引擎规则 2、托管引擎按池更换重建、Agent SQL 对独立库范围的表限制、关键词评分函数探测与迁移嵌入/schema 一致性。

**真实数据库验证**：`TestRunRetrieverMigrationsAgainstParadeDB`（`WEKNORA_RETRIEVER_TEST_PARADEDB_DSN`）与 `TestPrepareWorkspaceStoreIntegration`（`WEKNORA_WORKSPACE_STORE_TEST_DSN`）是 DSN 门控测试，默认 skip，需要一次性 ParadeDB 数据库。

**待补**：主库 + A + B 三个 PG 的全链路 E2E（主库无分片正文/向量索引、两个独立库互不可见与故障隔离、共享 KB 跨库检索与回填、撤销共享、发布双事务的 crash 窗口对账、多副本缓存竞态）。

## 8. 已知限制与后续候选

1. `WORKSPACE_STORE_MAX_STORES` 上限与每池 20 连接：活跃独立库空间超限时返回 `ErrStoreBudgetExhausted`，按规模调整并用 `Stats()` 观测。启动时会在提供服务前同步升级所有已绑定的独立库（每库 60 秒超时、并发 4 个），远程库普遍变慢时会推迟启动。
2. 独立库仍跑全套 `versioned` 迁移，多余空表无害；误路由会返回空而不是报错。可选加固是把迁移集裁剪为只建 4 张内容表。
3. 聊天中的网页搜索等隐式建库（`web_search_compress.go:86`、`message_history_clear.go:104`、`evaluation.go:162`）会提前关闭窗口，需在开通后立即设置。
4. DSN 门控的真实 PG 测试默认 skip，独立库迁移与检索 SQL 形状不在 CI 覆盖内；建议 CI 增加一次性 ParadeDB 容器或保留人工验证清单。
5. 二期候选（需单独立项）：把 `wiki_*` 原表、`knowledge_processing_spans`、task 队列、`memory_item_embeddings` 搬入独立库，或出于合规把 `knowledges` 连同整个文档处理状态机一起搬走。两者都需要重新评估共享、跨租户扫描与一致性模型。
