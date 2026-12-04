# 有界 Wiki 启动的单文档原子领取

开发基线 main `7b0b5b22f790ac7921909a1effc3c60b16b7490a`。本批适配上游 #4732 `2d1cd2712acbbd56f38c55d6dd48515cf94888bc` 的单文档领取前置能力，对照 v0.9.1 最终 `task_queue.go`、接口及 `task_queue_knowledge_claim_test.go`，没有整体替换队列仓库或服务。

## 当前实现与决策

现有仓库具备按文档聚合、失败公平排序、过期领取恢复和 PostgreSQL anchor `FOR UPDATE SKIP LOCKED` 的自动批次领取，但没有指定一个文档的原子领取接口。本地另有 Wiki 来源证明、领取归属校验、精确文档作用域保护等企业扩展，直接复制上游仓库会丢失这些保护，故决策为 ADAPT。

新增可选 `TaskPendingOpsKnowledgeClaimer`，不扩张所有队列实现与已有 mock 必须实现的基础接口。`ClaimKnowledge` 要求非空文档 ID，以 limit=1 调用与 `ClaimBatch` 共用的事务逻辑；只在候选 key 查询增加参数化文档过滤，保留整文档锁、其他文档公平排序、失败预算、原始 payload 及旧的领取/释放/结算保护。空 ID 明确报错，缺失 ID 返回空结果，不扩大成自动批次。没有迁移、队列清空、成功状态改写或模型调用。

该接口只提供原子队列操作，不承担管理员身份或来源权限校验。目前没有新增 HTTP/MCP 入口，也尚未接入 Wiki selected payload；管理员状态页、有界启动计数、选中文档服务调度及其三条后续调度路径仍需完成。不能把本批或 #371 当作整个 #4732 已实现，也不增加完整语义审计的已覆盖计数。

## 验证设计及提交时状态

| 验证 | 覆盖与状态 |
|---|---|
| 上游最终用例适配 | 整 key 的 ingest/retract 同批领取、晚到兄弟行排除、自动领取其他文档、空 ID 拒绝；已添加，执行结果待产出 |
| 企业隔离与恢复用例 | 相同 key 跨 task/scope/KB 不互相领取；带引号的 key 作为参数；缺失/空 ID 不扩大范围；过期恢复、释放再领取保留 fail_count/payload/行数；SQLite 与真实 PostgreSQL 同跑 |
| 并发 | PostgreSQL 10 路手动/自动领取竞争，断言同一行不重复、同 key 不拆分；独立 Linux race 三轮专项已配置，CI 结果待产出 |
| PostgreSQL 测试隔离 | 仅 CI 专用 `weknora_task_progress_test` 数据库，解析 DSN 后验证真实数据库名；每次生成独立 schema，只清理本次 schema；CI 要求 DSN，禁止静默跳过 |
| 既有队列契约 | 同专项重复运行原 TaskPendingOps 与 TaskDeadLetter 测试；完整后端、Wiki 来源/保留式恢复、权限/MCP 等走现有 CI |
| 本机与 CI | 本机选中用例在提交前启动，结果未结束；Linux CI 将随 PR 运行。未将 RUNNING/NOT_RUN 记为 PASS |
| 部署、真实文档、业务 A/B、生产 | NOT_RUN |

测试服务器不参与本批编译和测试，不新增 Docker 环境，不干预 MySQL 的 SQL 导入恢复。保留式恢复、任务幂等、来源证明、模型防重复计费机制继续由原路径负责。
