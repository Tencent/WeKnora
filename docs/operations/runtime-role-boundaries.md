# API、Worker、Scheduler 边界与隔离排空实验

本文基于 `12f78814bf08f7dd22d0e667496276d0a4a6e712` 的实际启动代码。当前完整 APP **没有完成三个运行角色的分离**。本改动仅提供真实 nginx 和合成 HTTP/SSE handler 的隔离网络实验，不新增生产 role 开关，不启动完整 APP、不新增业务消费者、不调用模型或业务 SQL，也不构成生产 zero-downtime 证明。

## 当前实际启动副作用

`cmd/server/main.go` 直接调用 `container.BuildContainer`，随后执行 bootstrap、构造 HTTP router、启动 model catalog refresh 与 settings Redis subscriber。`BuildContainer` 包含以下显式启动/恢复路径，不能仅关闭一个 cron 或复制完整 APP 后声称 API-only：

| 入口/文件 | 实际副作用 | 后续职责边界 |
|---|---|---|
| `container.go` → `router.RunAsynqServer` / `router/task.go` | 启动 core、postprocess、enrichment、maintenance、general-sync、shared、wiki 七个消费池 | Worker；API 只保留 enqueue client |
| `router.RegisterSyncHandlers` | 无 Redis 时使用进程内 inline executor/goroutine | 与独立 Worker 不兼容；角色实验必须明确使用隔离 Redis |
| `startFeishuSyncControl` / `feishu_sync_control.go` | 安装预算/安全控制器，登记进程 worker 身份、消费者拓扑与有效租约；配置错误时可能暂停同步队列并 fence 执行 | 必须明确 API admission 与真实 Worker registry 的协议；不能将 API 当消费者登记 |
| `startDataSourceScheduler` | 加载 active/error 自动同步来源、注册 cron 与每分钟 catch-up | Scheduler；目前无全局 leader lease |
| `startDataSourceSyncReconciliation` / `datasource_reconcile.go` | 启动时即扫描/恢复 general sync capacity，之后每分钟处理 orphan run/丢失触发 | 单例恢复职责；不能每个 API 副本都扫描 |
| `startHousekeepingService` | 启动知识 housekeeping cron | Scheduler/维护角色，需全局单例和执行 fencing |
| `configurePersonalRecovery` | 设置来源身份/derived-write 绑定，并向 housekeeping 注册 source document reparse 恢复；启用的 personal 协议也有恢复接线 | 将依赖配置和后台执行分离，保留原始 initiator/预算/当前权限 |
| `startAuditLogRetention` | 启动日常 audit retention runner | 单例维护；不在本实验改变业务保留期 |
| `startTemporaryDocumentCleanup` | 每十分钟删除到期临时附件和图片 | 单例维护；不能复制 API 后重复回收 |
| `startTenantSkillReaper` | 启动卡住的 skill install/orphan 回收 cron | 单例维护 |
| `startForkSnapshotReaper` | 每六小时回收未打开的 fork snapshot | 单例维护 |
| `registerIMService` | 调用 IM service Start，可能建立连接/消费消息 | 独立连接职责，不能由每个 API 副本重复连接 |
| `recoverPendingWikiTasksWithRedis` | 启动时清理已删除 KB/tenant 的 pending lane，并重新 enqueue Wiki ingest/finalize | Worker 就绪后，由单一恢复协调者触发；不是只读初始化 |
| `recoverKnowledgeDispatches` | 启动时即尝试持久 dispatch 恢复，之后每分钟重试 | 单例恢复协调，与任务 own claim/idempotency 保持一致 |
| `InitializeUsageAnalytics`、`NewMCPUsageRecorder` | 写 collection epoch、使用量 spool/异步落盘及 cleanup | API/Worker 各自产生的 usage 必须有正确进程归属和独立关闭 |
| portal candidate cleanup、BrowserSkill manager、模型并发 limiter、pool/MCP/Langfuse cleanup | 各自注册进程本地资源和退出回调；部分构造器也会创建后台工作 | 不能只按 Invoke 名称归类；后续必须审查构造器依赖链 |
| `cmd/server/main.go` → `runStartupBootstrap` | 启动时账户/系统初始化，随后 model catalog Start、settings SubscribeRedis | bootstrap 不应在每个独立角色重复执行；API 可保留本地配置 subscriber |

`DataSourceScheduler.Start` 目前是进程内 cron。`CreateIfNoRunning`/execution claim 能保护具体来源执行，不等于全局 Scheduler 已经单例；多实例仍会重复扫描、catch-up、恢复和维护工作。后续需独立 leader lease/epoch 与每次 dispatch 的 fencing，明确失租后停止产生工作、已有任务由哪个有效 claim 继续。本文没有新增或声称实现该协议。

## 现有退出能力及限制

Asynq 使用 `Server.Start`，没有安装另一套独立信号处理；APP 拥有退出顺序。`prioritizeProcessCleanup` 将 BrowserSkill 和 FeishuSafety 提到反序 cleanup 的最前面，先关闭/隔离控制器，再停止消费者与 cron。scheduler/housekeeping 等有每步约五秒的 StopWithin。knowledge dispatch/reconciliation 会 cancel 并等待 goroutine。

HTTP `ShutdownBudgets` 默认总 30 秒，其中约 25 秒用于 HTTP 排空、5 秒留给资源清理。超时后主进程调用 `server.Close`；第二信号也强制关闭连接。`ResourceCleaner.Cleanup` 会继续执行剩余 hook，即使 context 已过期，因此不能把五秒预算宣称为所有 hook 严格终止的上界。长 SSE 可能超过 HTTP 排空预算，进程内 MEMORY 的事件续流也没有由本实验变为跨实例共享。

## 可执行隔离实验

在独立 Linux CI 或专用测试主机执行，依赖真实 nginx。实验只绑定 `127.0.0.1` 的随机端口，所有 nginx pid/config/log 都位于本次输出目录；不 reload 系统/生产 nginx，不访问真实 APP。

```sh
python scripts/ops/runtime_drain_probe.py --nginx /usr/sbin/nginx --output runtime-drain-evidence-<unique-run>
```

每次使用新目录，失败报告和原始时间线保留。正常退出仅停止本实验拥有的两个合成后端和 nginx 子进程。`.github/workflows/runtime-drain-prototype.yml` 在 Ubuntu 24.04 安装 nginx 并执行实际网络实验，上传 report、timeline 和 nginx access/error log。

| 场景 | 实际检查 |
|---|---|
| reload 与自然排空 | blue 上建立 30 个事件的 SSE；真实 nginx 配置校验/reload 后，新 TCP 请求命中 green，旧 SSE 仍活跃；停止 blue 新接入后，旧流 1–30 无缺口/重复并收到 done |
| 客户端取消 | green 流读取三个事件后主动关闭；客户端结果为 cancelled，没有 done；后端必须实际观察断连 |
| upstream 超时 | 后端发两个事件后停顿；nginx 500ms read timeout 切断流，必须保留实际传输分类且无 done，nginx error log 必须包含真实 upstream timeout |
| HTTP EOF 缺少终态 | 后端正常结束 HTTP 但不发送 done；必须判为 `eof_without_terminal`，不能将 HTTP 200 当完整 SSE 成功 |

负向场景的“验收通过”表示正确观察到取消/不完整，不表示那些 SSE 请求成功。结果只证明该 nginx/合成 handler 组合的协议行为；未验证当前 APP 的鉴权、真实 MCP session、完整 DI 角色边界、Asynq/单例 Scheduler、真实任务在途交接、TLS、负载均衡黏性或共享事件存储。生产角色分离仍需独立实现与测试，不能根据本实验直接复制生产 APP 或宣称发布零中断。
