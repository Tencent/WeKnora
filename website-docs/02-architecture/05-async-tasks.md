# 异步任务系统

文档解析、索引构建、摘要与问题生成、图谱提取、Wiki 生成、数据源同步及批量操作由任务系统调度。标准部署使用 [asynq](https://github.com/hibiken/asynq) 和 Redis；Lite 模式使用无 Redis 的执行器。两种模式共用任务处理逻辑，执行方式和运维能力有所不同。


## 自动化与后台工作

本文主要介绍文档、Wiki 等业务队列。v0.9.0 的自动化计划、协作智能体和后台 Shell 使用各自的运行生命周期：自动化由助手调度执行，审批等待可持久化，Shell 通过 `work_id` 查询与取消。服务中断后的不确定写入不会作为普通幂等入库任务自动重放。

用户配置见[自动化](../03-features/27-automations.md)，接口见[后台任务](../04-api/02-api-chat.md#assistant-runtime)。

## 总体架构：双执行模式 {#_1-总体架构-双执行模式}

WeKnora 有两种任务执行模式，通过部署形态选择：

- **asynq 模式（标准部署）**：任务经 `asynq.Client` 序列化为 JSON payload 写入 Redis 队列，由多个独立的 `asynq.Server`（worker pool）消费。`internal/router/task.go` 中 `RunAsynqServer()` 构建统一的 `asynq.ServeMux` 并在 6 个 pool 上运行。
- **Lite 模式（单机 / macOS App，无 Redis）**：`internal/router/sync_task.go` 的 `SyncTaskExecutor` 实现同一个 `interfaces.TaskEnqueuer` 接口，`Enqueue` 直接把任务派发到 goroutine 执行，支持 `ProcessIn` / `ProcessAt`（延迟）、`MaxRetry`、`Timeout` 与 `Deadline` 选项，写在 `asynq.NewTask` 或 `Enqueue` 上都生效（后者优先）。没有设置超时的任务不限时，这一点与 asynq 默认 30 分钟不同。重试为线性退避（`attempt * 5s`，上限 30s），返回 `asynq.SkipRetry` 的任务不再重试。handler 内的 panic 会被捕获并按失败处理，不会导致进程退出。重试耗尽后执行与标准模式死信回调相同的收尾：文档类任务会把知识标为 `failed`。

```go
// internal/router/sync_task.go
// SyncTaskExecutor executes tasks synchronously (in a goroutine) without Redis.
// Used in Lite mode as a drop-in replacement for *asynq.Client.
```

两种模式注册的 handler 集合完全一致（对比 `RunAsynqServer` 与 `RegisterSyncHandlers`），保证任务语义不因部署形态漂移。

## Redis 在系统中的角色 {#_2-redis-在系统中的角色}

| 角色 | 说明 | 源码位置 |
| --- | --- | --- |
| asynq broker | 所有任务队列（pending list、scheduled/retry ZSET、archived ZSET）都存储在 Redis 中；dequeue 原子（`BRPOPLPUSH`），保证一个任务只被一个 worker 执行 | `internal/router/task.go` `getAsynqRedisClientOpt()` |
| 任务巡检数据源 | `asynq.Inspector` + 直接的 `LPos`/`ZRank`/`ZRevRank` 分页读取 | `internal/router/task_inspector.go` |
| Wiki ingest 互斥锁 | `wiki:active:<kbID>`、finalize 锁、slug 锁均为 `SetNX` + TTL | `internal/application/service/wiki_ingest.go`、`wiki_ingest_batch.go` |
| 多模态子任务计数器 | 图片子任务完成计数（DECR），最后一个 attempt 触发 finalize；Lite 模式改用进程内计数器 | `image_multimodal` 相关服务 |
| 异步迁移/导入任务进度 | FAQ 导入、知识库复制、跨库文档移动的任务进度缓存（24h TTL）；Lite 模式回退为进程内缓存 | `internal/application/service/knowledge_faq_import.go`、`knowledge_clone_move.go` |
| 限流 | 滑动窗口限流 ZSET（见可观测性文档） | `internal/ratelimit/limiter.go` |

Redis 连接参数来自环境变量 `REDIS_ADDR` / `REDIS_USERNAME` / `REDIS_PASSWORD` / `REDIS_DB` / TLS 配置。读写超时由 `WEKNORA_REDIS_OP_TIMEOUT_MS` 控制，默认 500ms（写超时为其 2 倍以吸收队头阻塞）：

```go
// internal/router/task.go
const defaultRedisOpTimeoutMs = 500
opt := &asynq.RedisClientOpt{
    Addr:        os.Getenv("REDIS_ADDR"),
    ReadTimeout: time.Duration(timeoutMs) * time.Millisecond,
    WriteTimeout: time.Duration(timeoutMs*2) * time.Millisecond,
    ...
}
```

## 任务类型清单 {#_3-任务类型清单}

任务类型常量定义在 `internal/types/task.go`：

| 任务类型 | 常量 | 用途 | 队列 |
| --- | --- | --- | --- |
| `document:process` | `TypeDocumentProcess` | 文档解析入口（DocReader / 切分 / 向量化） | `default` |
| `manual:process` | `TypeManualProcess` | 手工知识更新（cleanup + 重新索引） | `default` |
| `temporary_document:process` | `TypeTemporaryDocumentProcess` | 会话临时文档（聊天附件）解析 | `chat_attachment` |
| `knowledge:post_process` | `TypeKnowledgePostProcess` | 知识后处理统一调度（fan-out 富化子任务） | `postprocess` |
| `knowledge:auto_tag` | `TypeKnowledgeAutoTag` | 文档已有标签的自动关联 | `summary` |
| `memory:extract` | `TypeMemoryExtract` | 个人记忆后台抽取 | `memory` |
| `summary:generation` | `TypeSummaryGeneration` | 摘要 + 文档画像生成 | `summary` |
| `kb:profile` | `TypeKnowledgeBaseProfile` | 知识库描述（画像聚合 + 一次小模型调用，哈希未变则跳过） | `summary` |
| `datatable:summary` | `TypeDataTableSummary` | 表格摘要 | `summary` |
| `image:multimodal` | `TypeImageMultimodal` | 图片 OCR + VLM Caption | `multimodal` |
| `chunk:extract` | `TypeChunkExtract` | 图谱实体/关系抽取（按 chunk） | `graph` |
| `question:generation` | `TypeQuestionGeneration` | 问题生成（按 chunk 批次 fan-out） | `question` |
| `datasource:sync` | `TypeDataSourceSync` | 数据源同步 | `sync` |
| `faq:import` | `TypeFAQImport` | FAQ 导入（含 dry run） | `low`（maintenance） |
| `kb:clone` | `TypeKBClone` | 知识库复制 | `low` |
| `kb:delete` | `TypeKBDelete` | 知识库删除 | `low` |
| `index:delete` | `TypeIndexDelete` | 索引删除 | `low` |
| `knowledge:list_delete` | `TypeKnowledgeListDelete` | 批量删除知识 | `low` |
| `knowledge:list_reparse` | `TypeKnowledgeListReparse` | 批量重解析 | `low` |
| `knowledge:move` | `TypeKnowledgeMove` | 知识移动 | `low` |
| `wiki:ingest` | `TypeWikiIngest` | Wiki 页面生成/同步 | `wiki` |
| `wiki:finalize` | `TypeWikiFinalize` | Wiki KB 级收尾（防抖：索引重建/死链清理/交叉链接） | `wiki` |

所有 payload 结构体（如 `DocumentProcessPayload`、`ImageMultimodalPayload`）都内嵌 `types.TracingContext`，用于跨进程传递 Langfuse/W3C traceparent（见可观测性文档），并统一携带 `tenant_id` / `knowledge_id` / `knowledge_base_id` 等路由字段，供死信归档与取消匹配使用。

自动标签、摘要与知识库描述共享 summary 队列，属于可选富化任务；自动标签仅在文档知识库开启 auto_tag_config 时入队，知识库描述（`kb:profile`）仅在开启 profile_config 时由摘要终态/删除/移动触发并按 30 秒窗口去重，失败都不影响已完成的解析。记忆抽取使用独立 memory 队列，由 enrichment pool 消费，并以权重 1 参与 shared pool 弹性借用，worker pool 总数仍为 6。

记忆任务按个人主体去重、延迟聚合；memory_subjects 的 extract_cursor、pending_sessions 与调度时间用于续接，避免每次发问立即启动一次模型提取。空间关闭记忆或 write_mode 非 auto 时不跑后台蒸馏。Lite 的同步执行器也注册自动标签和记忆任务，遵循同样的业务开关。

## Worker Pool 拓扑与治理策略 {#_4-worker-pool-拓扑与治理策略}

`internal/types/task.go` 中的 `queueDefinitions` 是队列拓扑的**唯一事实来源**（single source of truth），worker server 构建（`QueueWeightsForPool`）与运维面板展示（`QueueStats`）共用该注册表，防止权重漂移。

### 六个独立 worker pool {#_4-1-六个独立-worker-pool}

每个 pool 是一个独立的 `asynq.Server`，并发度**硬隔离**（不是权重偏好）。默认并发与配置键（system_settings 键 / 环境变量，见 `types.ResolveWorkerPoolConcurrency`）：

| Pool | 默认并发 | 消费队列（权重） | 配置键 / 环境变量 |
| --- | --- | --- | --- |
| `core` | 8 | `default`(1)、`chat_attachment`(3) | `asynq.core_concurrency` / `WEKNORA_ASYNQ_CORE_CONCURRENCY` |
| `postprocess` | 2 | `postprocess`(1) | `asynq.postprocess_concurrency` / `WEKNORA_ASYNQ_POSTPROCESS_CONCURRENCY` |
| `enrichment` | 12 | `summary`(2)、`multimodal`(1)、`graph`(1)、`question`(1)、`memory`(1) | `asynq.enrichment_concurrency` / `WEKNORA_ASYNQ_ENRICHMENT_CONCURRENCY` |
| `maintenance` | 4 | `sync`(2)、`low`(1) | `asynq.maintenance_concurrency` / `WEKNORA_ASYNQ_MAINTENANCE_CONCURRENCY` |
| `shared`（弹性层） | 6 | core + enrichment 中 `SharedWeight > 0` 的队列 | `asynq.shared_concurrency` / `WEKNORA_ASYNQ_SHARED_CONCURRENCY` |
| `wiki` | 8 | `wiki`(1) | `asynq.wiki_concurrency` / `WEKNORA_WIKI_ASYNQ_CONCURRENCY` |

设计要点（源码注释均可佐证）：

- **保障容量 + 弹性借用**：core/postprocess/enrichment/maintenance 提供最低保障容量；`shared` pool 同时订阅 core 与 enrichment 的队列，闲置容量可被任一阶段借用（`NewSharedAsynqServer`：Redis dequeue 原子，多 server 订阅同一队列每个任务仍只执行一次）。post-process 和 maintenance 不参与 shared pool：前者需要独立保障延迟，后者执行时间较长，可能占用交互任务的突发容量。范围由 `QueueWeightsForSharedPool` 定义。
- **Wiki 硬隔离**：`wiki` pool 只拉取 `wiki` 队列，防止解析流水线与 Wiki 生成互相饿死（`NewWikiAsynqServer` 注释）。
- **聊天附件优先**：`chat_attachment` 在 core pool 权重 3 高于 `default` 的 1，大批量 KB 导入不会让交互式聊天上传排队。
- **滚动升级兼容**：`QueueMaintenance` 常量的物理 Redis 队列名保持旧版的 `"low"`，旧版本入队的任务在滚动部署期间仍可被消费。

### 容量估算与扩容 {#capacity-planning}

旧聚合配置 `asynq.concurrency` / `WEKNORA_ASYNQ_CONCURRENCY` 已停用，存量部署应改为上表的各池配置。设置修改后需要重启服务。默认前五个池合计每实例 32 个 worker，Wiki 的 8 个另外计算。

可以用下面的估算作为起点，再以运行时面板和实际负载调整：

```text
所需 worker ≈ ceil(峰值任务到达率 × 平均执行时间 / 0.70)
```

其中 0.70 是示例目标利用率，不是系统配置或固定容量保证。到达率须按扇出后的任务数计算：一篇文档可能产生多批问题、逐分块图谱及多张图片任务。队列数量本身不能代表处理能力。

Worker 控制每个服务实例允许同时执行多少任务；模型配额控制跨副本的并发、RPM 与 TPM；DocReader、向量库、数据库和对象存储另有容量上限。模型限流等待已很高时，增加 worker 只会增加等待者。应结合最老任务等待时间、活跃实例总容量、worker 利用率和下游资源判断：下游有余量且积压持续增长时再增加相应池；DocReader 已满时降低 core 接纳量。

### Worker Pool 架构图 {#_4-2-worker-pool-架构图}

```mermaid
flowchart LR
    subgraph Producers["生产者 (API handlers / services)"]
        API["HTTP API<br/>(上传 / 重解析 / 删除 / 同步...)"]
        CRON["调度器<br/>(datasource scheduler 等)"]
    end
    API -->|"asynq.Client.Enqueue"| REDIS
    CRON -->|"asynq.Client.Enqueue"| REDIS

    subgraph REDIS["Redis (asynq broker)"]
        Q1["default (1)"]
        Q2["chat_attachment (3)"]
        Q3["postprocess (1)"]
        Q4["summary (2)"]
        Q5["multimodal (1)"]
        Q6["graph (1)"]
        Q7["question (1)"]
        Q8["sync (2)"]
        Q9["low (1, maintenance)"]
        Q10["wiki (1)"]
        Q11["memory (1)"]
    end

    subgraph Workers["六个独立 asynq.Server (共享同一个 ServeMux)"]
        CORE["core pool<br/>并发 8"]
        PP["postprocess pool<br/>并发 2"]
        EN["enrichment pool<br/>并发 12"]
        MT["maintenance pool<br/>并发 4"]
        SH["shared pool (弹性)<br/>并发 6"]
        WK["wiki pool<br/>并发 8"]
    end

    Q1 --> CORE
    Q2 --> CORE
    Q3 --> PP
    Q4 --> EN
    Q5 --> EN
    Q6 --> EN
    Q7 --> EN
    Q8 --> MT
    Q9 --> MT
    Q10 --> WK
    Q11 --> EN
    Q11 -. "弹性借用" .-> SH
    Q1 -. "弹性借用" .-> SH
    Q2 -. "弹性借用" .-> SH
    Q4 -. "弹性借用" .-> SH
    Q5 -. "弹性借用" .-> SH
    Q6 -. "弹性借用" .-> SH
    Q7 -. "弹性借用" .-> SH

    subgraph MW["ServeMux 中间件链 (安装顺序)"]
        M1["1. asynqdl 死信中间件<br/>(最先安装, 看到原始错误)"]
        M1b["2. asynqdl.RecoverMiddleware<br/>(panic 转为任务错误)"]
        M2["3. backgroundTaskMiddleware<br/>(标记后台任务, 模型并发治理)"]
        M3["4. langfuse.AsynqMiddleware<br/>(trace 续接 + SPAN 包裹)"]
    end
    Workers --> MW --> H["业务 Handler<br/>(KnowledgeService.ProcessDocument 等)"]
```

### 中间件治理 {#_4-3-中间件治理}

`RunAsynqServer`（`internal/router/task.go`）在同一个 mux 上按顺序安装四个中间件：

1. **`asynqdl.MiddlewareWithCallback`（死信）** — 必须最先安装，以便看到 handler 返回的原始错误（后续中间件可能转换错误）。见[失败重试与死信处理](#_7-失败重试与死信处理)。
2. **`asynqdl.RecoverMiddleware`** — 把 handler 的 panic 转为普通任务错误。asynq 自身只在所有中间件之外恢复 panic，不经过它时死信回调看不到错误，最后一次尝试的文档会一直停在 `processing`。
3. **`backgroundTaskMiddleware`** — 对每个任务 context 打 `types.WithBackgroundTask` 标记，使 per-model 聊天并发治理器（chat concurrency governor）对 ingestion/enrichment 的 LLM 调用限流，但不影响交互式用户聊天。
4. **`langfuse.AsynqMiddleware`** — Langfuse 关闭时为直通；开启时续接上游 HTTP trace 或新开独立 trace，将 handler 执行包成 SPAN。

### 重试退避策略 {#_4-4-重试退避策略}

默认使用 asynq 的指数退避（约 10s、40s、90s、2.5m…），但对 Wiki ingest 锁冲突做了定制（`asynqRetryDelayFunc`）：

```go
// internal/router/task.go
func asynqRetryDelayFunc(n int, e error, t *asynq.Task) time.Duration {
    if errors.Is(e, service.ErrWikiIngestConcurrent) {
        return wikiIngestRetryDelay // 固定 15s
    }
    return asynq.DefaultRetryDelayFunc(n, e, t)
}
```

原因：孤儿锁 TTL ≤ 60s，固定 15s 重试几乎必然成功；指数退避反而会让崩溃重启后的 KB 卡 7–10 分钟。

### 默认重试次数（可配置） {#_4-5-默认重试次数}

重试**次数**（不是退避间隔）的默认值是部署级配置，只作用于**未显式指定** `MaxRetry` 的任务：

| 来源 | 键 | 说明 |
|---|---|---|
| 系统设置 | `asynq.default_max_retry` | 运行时可改，立即生效，无需重启 |
| 环境变量 | `WEKNORA_TASK_DEFAULT_MAX_RETRY` | 部署期配置 |
| 内置默认 | 解析流水线 `3`，其余任务 `25` | 流水线兜底沿用可配置化之前的行为 |

优先级为「系统设置 > 环境变量 > 按任务类型的兜底」。合法值 `>= 0`；负值、非数字、空串回落到该类型的兜底。

兜底按任务类型区分，因为一次解析失败不等于一次消息投递失败：每次重试都会重新读取文档、重建分块，而系统性故障（docreader 不可用、模型配额耗尽、父知识在处理途中被删除）在每次重试上都会以同样方式失败。流水线类型为 `document:process`、`knowledge:post_process`、`chunk:extract`、`datatable:summary`（见 `types.IsPipelineTaskType`），其余任务沿用 asynq 的 25。

**显式优先**：任务无论在 `asynq.NewTask(...)` 还是 `Enqueue(...)` 里带了 `asynq.MaxRetry(n)`，就严格按调用方的值执行，默认值不参与合并。注入点有两处，行为一致：

- 标准模式：`internal/router/retry_default.go` 的 `retryDefaultingEnqueuer` 包住 `*asynq.Client`；
- Lite 模式：`SyncTaskExecutor.WithMaxRetryResolver` 把解析结果交给 `resolveSyncTaskOptions`。

判定「调用方是否已显式指定」需要读 asynq 未导出字段里的任务级选项（反射，先例见 `sync_task.go` 的 `asynqTaskOptions`）。**读不到时按「已指定」处理（fail-open）**：asynq 升级若改了字段名，宁可保留 asynq 的 25，也不能把所有显式值改写成本次配置。

**`0` 的真实语义**：任务只执行一次，首次失败即归档进死信——`asynqdl` 写一行 `task_dead_letters`，`OnDeadLetter` 回调把关联知识置为 `failed`（见[失败重试与死信处理](#_7-失败重试与死信处理)）。它不只是"不重试"，而是"没有任何自动重试兜底"，设 0 前需确认该失败可接受。

配置在每次入队时实时读取，因此修改系统设置对本进程的后续任务立即生效。

## 任务生命周期状态机 {#_5-任务生命周期状态机}

asynq 侧的运行时状态（`internal/router/task_inspector.go` 中 `runtimeTaskState` 映射为 `types.RuntimeTaskState`）：`pending`、`active`、`scheduled`、`retry`、`archived`、`completed`。业务侧知识行的 `parse_status`（`internal/types/knowledge.go`）：`pending` → `processing` → `finalizing` → `completed`，以及 `failed` / `deleting` / `cancelled`。

```mermaid
stateDiagram-v2
    direction LR
    [*] --> pending : Enqueue()
    [*] --> scheduled : Enqueue(ProcessIn=delay)
    scheduled --> pending : 到达 NextProcessAt
    pending --> active : worker 原子 dequeue
    active --> completed : handler 返回 nil
    active --> retry : handler 返回 error<br/>且 retried < max_retry
    retry --> pending : 退避时间到<br/>(默认指数, wiki 锁冲突固定 15s)
    active --> archived : 最后一次重试仍失败<br/>asynqdl 写 task_dead_letters<br/>+ 回调置 Knowledge=failed
    active --> [*] : CancelProcessing 信号<br/>(context.Canceled)
    pending --> [*] : TaskInspector.DeleteTask<br/>(取消 / KB 删除)
    scheduled --> [*] : TaskInspector.DeleteTask
    retry --> [*] : TaskInspector.DeleteTask
    archived --> pending : 运维操作 run_now<br/>(Inspector.RunTask, 保留重试计数)
    archived --> [*] : 运维删除 / 清空 archived
    completed --> [*] : 保留期到期 (asynq TTL)
```

对应的知识行状态（由任务驱动）：

```mermaid
stateDiagram-v2
    direction LR
    [*] --> k_pending : 创建知识
    k_pending --> k_processing : document:process 开始
    k_processing --> k_finalizing : 主解析完成, 富化子任务在飞<br/>(pending_subtasks_count > 0)
    k_finalizing --> k_completed : 最后一个子任务原子归零
    k_processing --> k_failed : 死信回调 / housekeeping 清扫
    k_finalizing --> k_failed : 死信回调 / housekeeping 清扫
    k_processing --> k_cancelled : 用户取消解析
    k_finalizing --> k_cancelled : 用户取消解析
    k_cancelled --> k_pending : reparse 重新触发
    k_failed --> k_pending : reparse 重新触发
    k_pending : pending
    k_processing : processing
    k_finalizing : finalizing
    k_completed : completed
    k_failed : failed
    k_cancelled : cancelled
```

## 任务巡检、取消与运维面板（TaskInspector） {#_6-任务巡检、取消与运维面板-taskinspector}

`internal/router/task_inspector.go` 实现 `interfaces.TaskInspector`，asynq 模式下由 `asynq.Inspector` + 原生 Redis client 支撑；Lite 模式为 `noopTaskInspector`（goroutine 无法在启动前被摘除，checkpoint 式中止是唯一停止信号）。

### 按知识 / 知识库取消 {#_6-1-按知识-知识库取消}

- `CancelTasksForKnowledge(ctx, knowledgeID)`：扫描全部注册队列（`queuesScanned` 来自 `types.QueueDefinitions()`）的 pending/scheduled/retry/active 四个状态，payload 中 `knowledge_id` 匹配即处理。可取消的任务类型白名单 `taskTypesForKnowledgeCancel`：`document:process`、`manual:process`、`image:multimodal`、`knowledge:post_process`、`question:generation`、`summary:generation`、`chunk:extract`（不含 FAQ 导入和知识库级任务）。
- 取消流程分三阶段（`cancelMatchingTasks`）：① 先删干净排队态；② 快照 active 任务后调用 `Inspector.CancelProcessing` 发信号，并在 1s 的 settle 窗口内轮询（25ms 间隔）删除因 `context.Canceled` 转入 retry 的记录（`deleteCancelledTransitions`）；③ 再扫一遍排队态，兜住取消期间新入队的下游任务。
- `CancelTasksForKnowledgeBase`：KB 删除后的孤儿任务清理；`kb:delete` 与 `index:delete` 明确排除（它们携带快照、负责真正的存储清理，删掉会泄漏资源）。clone/move 的语义 KB 字段（`source_id`/`target_id`/`source_kb_id`/`target_kb_id`）也参与匹配。
- 一切均为 best-effort：Redis 抖动时记 Warn 日志并吞掉，取消 API 依然返回成功。
- `HasQueuedTasksForKnowledge`：只读探测，housekeeping 清扫用它区分"积压但未孤儿"的行，避免误标 failed。`HasQueuedDeleteTasksForKnowledge` 专门匹配 `knowledge:list_delete` 的批量 payload，供删除卡死恢复使用。
- `QueuedKnowledgeIDs`：一次扫描全部队列，返回仍被排队任务引用的知识 ID 集合；知识列表接口据此给出 `stall_state`（`queued` / `stalled`），结果缓存 60 秒并在并发请求间共享，扫描失败不缓存。

### 运维面板（SystemAdmin Runtime Dashboard） {#_6-2-运维面板-systemadmin-runtime-dashboard}

- `QueueStats()`：逐队列 `GetQueueInfo`，输出 `types.QueueStat`（size/pending/active/scheduled/retry/archived/completed、当日 processed/failed、paused、`latency_ms`（最老 pending 任务年龄）、内存占用），并附上静态 pool/weight 元数据。从未创建过的队列返回零值行（`isAsynqQueueNotFound` 同时兼容 asynq v0.26 泄漏的内部 `NOT_FOUND` 错误串，见 `task_inspector_errors.go`）。
- `ListRuntimeTasks()`：基于 Redis 键 `asynq:{<queue>}:<state>` 直接分页 —— pending/active 是 LIST（最新在前），scheduled/retry 是按 `NextProcessAt` 升序的 ZSET，archived/completed 按分数倒序。游标为 base64 编码的锚点窗口（最多 32 个锚点，`runtimeTaskCursorMaxAnchors`），锚点消失（任务完成/重试/删除）时可继续分页。payload 只投影白名单路由元数据（tenant/kb/knowledge/task/sync 等 ID），**绝不暴露文档内容或密钥**。
- 任务动作由 `runtimeTaskActions` 状态检查约束：`cancel`（pending/active/scheduled/retry 且可取消类型）、`run_now`（scheduled/retry/archived，asynq 保留重试计数）、`delete`（仅 archived）；另有 `PurgeArchivedRuntimeTasks` 一键清空单队列 archived 集合。
- `WorkerServerStats()`：读取 asynq server 心跳（并发、活跃 worker 数、状态、队列权重），跨副本聚合后区分"配置的单实例容量"与"实际集群容量"。

对应 HTTP API（`internal/router/routes_auth_tenant.go`，SystemAdmin + 平台 API Key capability 门控）：

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/v1/system/admin/runtime/queues` | 队列深度快照 + worker 心跳 |
| GET | `/api/v1/system/admin/runtime/queues/:queue/tasks` | 按状态游标分页任务列表 |
| POST | `/api/v1/system/admin/runtime/queues/:queue/tasks/:task_id/actions/:action` | `cancel` / `run_now` / `delete`（写平台审计） |
| DELETE | `/api/v1/system/admin/runtime/queues/:queue/archived` | 清空 archived（写平台审计 `system.queue_archived_purged`） |

## 失败重试与死信处理 {#_7-失败重试与死信处理}

### asynq 死信中间件（`internal/middleware/asynqdl/asynqdl.go`） {#_7-1-asynq-死信中间件-internal-middleware-asynqdl-asynqdl-go}

- 只在**最后一次尝试**失败时（`isFinalAttempt`：`retried >= max_retry`）写一行 `task_dead_letters`，避免瞬时抖动每次都产生一行。
- `buildDeadLetter` 用宽容的 `payloadProbe` 从任意 payload 提取 `tenant_id` / `knowledge_base_id` / `kb_id` / `knowledge_id` / `source_kb_id`，`inferScope` 按"爆炸半径"推断 scope（`knowledge_base` > `knowledge` > `tenant` > `unknown`）。payload 原样保留（可用于将来重放），`last_error` 截断到 8KB。
- 插入是 best-effort：DB 失败只记日志，原始任务错误始终原样向 asynq 上抛（进入 archived）。
- `OnDeadLetter` 回调（`internal/router/task.go` 的 `newDeadLetterKnowledgeFailer`）：`document:process` / `knowledge:post_process` / `manual:process` 耗尽重试时，仅当知识行仍处于 `pending` / `processing` / `finalizing` 且租户、知识库与 payload 一致时，以一次条件更新把 `parse_status=failed` + `error_message` 一并写入（避免半更新，也不会覆盖已取消或删除的行；以 `SkipRetry` 结束的任务不触发），并调用 `SpanTracker.FinalizeAttempt` 关闭对应 attempt 的根 span，让时间线不再显示"进行中"。`knowledge:list_delete` 有专门分支 `markKnowledgeListDeleteFailed`。`image:multimodal` 不标记父知识失败（finalize-on-last-attempt 已保证进度）。回调用 `context.Background()` 执行且 panic 被捕获，绝不改变原始任务错误。

### 持久化任务队列与服务级死信（`internal/application/repository/task_queue.go`） {#_7-2-持久化任务队列与服务级死信-internal-application-repository-task-queue-go}

`task_pending_ops` 表是 Redis list 队列的持久化替代（重启不丢、无 TTL 驱逐），队列身份是 `(task_type, scope, scope_id)` 三元组，目前主要消费者是 Wiki ingest：

- `Enqueue` / `EnqueueIfKnowledgeBaseActive`：后者在事务中用 Postgres `SHARE` 行锁校验 KB 仍存活、且所属租户未被软删除，防止 KB 或租户删除后仍写入新的持久化工作。
- **已删除租户**：租户删除只做软删除，其知识库与 `task_pending_ops` 行仍在。服务启动恢复时会清理已软删除租户的待处理行；Wiki ingest / finalize 任务在调用模型前检查租户是否存活，租户已删除则丢弃该知识库的队列，不再产生模型请求。
- `ClaimBatch`：按 `dedup_key`（=文档）**整组**原子认领。核心不变量：同一文档的多个 op（如 ingest 后跟 retract）绝不拆到两个并发批次；有新鲜 claim（`claimed_at >= staleBefore`）的 key 整体跳过，晚到的兄弟 op 等待持有者完成或 claim 过期。Postgres 上用每个 key 的 anchor 行 `FOR UPDATE SKIP LOCKED` 保证并发认领者拿到**不相交**的 key 集；SQLite（Lite/测试）依赖单写者引擎。认领顺序为 `fail_count` 升序、同失败次数内按入队先后：反复失败的文档不会一直排在队首，新文档不会被饿死（Lite 模式的 `PeekBatch` 同序）。
- `IncrFailCount`（`UPDATE ... RETURNING` 单往返原子自增）配合服务侧上限（wiki 的 `wikiMaxFailRetries`）：超限后该 op 从 `task_pending_ops` 移入 `task_dead_letters`（`internal/application/service/wiki_ingest.go` 直接 `deadLetterRepo.Insert`）。
- `ReleaseByIDs` / `DeleteByIDs` / `DeleteByScope` / `DeleteByDedupKey` / `PendingCount` 提供释放、消费确认、KB 生命周期清理与积压观测。

死信仓储 `taskDeadLetterRepository` 提供 `ListByScope` / `ListByTaskType`（id 倒序游标分页，limit 1–200）与 `DeleteByID`；运维可直接 SQL 按任务类型 / scope / 租户查询失败，无需翻日志。

### 兜底：housekeeping 清扫 {#_7-3-兜底-housekeeping-清扫}

`internal/application/service/knowledge_housekeeping.go`：cron 每 5 分钟（`0 */5 * * * *`）运行一轮，是 asynq 重试、死信回调、multimodal finalize 之外的最后防线（worker 被 kill 在 handler 中间、defer 没跑到等场景）。可用 `WEKNORA_HOUSEKEEPING_ENABLED=false` 关闭。

阈值为 `max(1h, WEKNORA_DOCUMENT_PROCESS_TIMEOUT) + 10min`。每轮包含：

| 清扫 | 对象 | 处理 |
| --- | --- | --- |
| 解析卡死 | `pending` / `processing` / `finalizing` 超过阈值，span 心跳也超过阈值，且 asynq 队列和 Wiki 持久队列中都没有相关任务 | 置 `failed`，`error_message` 写明停在哪个阶段及最后进展时间；最新一次 attempt 中未结束的 span 以 `TASK_STALLED` 关闭（卡住的阶段为 `failed`，其余为 `cancelled`） |
| 摘要卡死 | `summary_status = processing` 超过 1 小时 | `summary_status` 置 `failed` |
| 删除卡死 | `deleting` 超过阈值，且队列中没有覆盖它的删除任务 | 置 `failed` 并写明原因，文档重新可见、可再次删除；队列探测失败则顺延 |
| Wiki 队列重新触发 | 只因 Wiki 持久队列未消费而停在 `finalizing` 的文档 | 为对应知识库重新入队 Wiki 触发任务，每个知识库每个阈值周期最多一次 |

持续出现"tasks still queued (backpressure, not stuck)"日志说明瓶颈在队列容量，应调大对应 worker pool 并发，而不是怀疑巡检误判。

## 事件总线（`internal/event`） {#_8-事件总线-internal-event}

事件总线用于**进程内**的会话/Agent 流式事件分发（如 SSE 推送、IM 回调），与 asynq（跨进程持久任务）互补。

### 结构与投递保证 {#_8-1-结构与投递保证}

```go
// internal/event/event.go
type Event struct {
    ID        string                 // 事件ID (自动生成UUID，用于流式更新追踪)
    Type      EventType
    SessionID string
    Data      interface{}
    Metadata  map[string]interface{}
    RequestID string
}
```

- `EventBus.On(type, handler)` 注册（同类型可多 handler），`Off` / `Clear` 移除；`HasHandlers` / `GetHandlerCount` 查询。
- **同步模式**（`NewEventBus`，默认）：`Emit` 顺序执行 handler，任一 handler 出错立即返回错误（at-most-once，出错中断后续 handler）。
- **异步模式**（`NewAsyncEventBus`）：`Emit` 对每个 handler 起 goroutine，fire-and-forget，错误被丢弃，panic 被 recover 记日志。
- `EmitAndWait`：两种模式下都并行执行全部 handler 并等待完成，收集错误与 panic。
- **投递保证为进程内、非持久化**：无注册 handler 时事件被静默丢弃（返回 nil）；进程崩溃丢失在飞事件。持久化诉求应走 asynq 或 `task_pending_ops`。
- `global.go` 提供全局单例（`event.On` / `event.Emit`）；实践中会话级流式处理使用**独立的 bus 实例**（见订阅者）。
- `middleware.go` 提供 handler 中间件：`WithLogging`（触发/失败日志）、`WithTiming`（耗时写入 metadata）、`WithRecovery`（panic 转 `PanicError`），`Chain` / `ApplyMiddleware` 组合。
- `adapter.go` 的 `EventBusAdapter` 把 `*EventBus` 适配为 `types.EventBusInterface`，避免循环依赖。

### 事件类型清单（`internal/event/event.go`） {#_8-2-事件类型清单-internal-event-event-go}

| 分组 | 事件类型 |
| --- | --- |
| 查询处理 | `query.received`、`query.validated`、`query.preprocess`、`query.rewrite`、`query.rewritten` |
| 检索 | `retrieval.start`、`retrieval.vector`、`retrieval.keyword`、`retrieval.entity`、`retrieval.complete` |
| 重排 | `rerank.start`、`rerank.complete` |
| 合并 | `merge.start`、`merge.complete` |
| 聊天生成 | `chat.start`、`chat.complete`、`chat.stream` |
| Agent 生命周期 | `agent.query`、`agent.plan`、`agent.step`、`agent.tool`、`agent.complete` |
| Agent 流式（实时反馈） | `thought`、`tool_call`、`tool_result`、`reflection`、`references`、`final_answer` |
| MCP 工具人工审批 | `tool_approval_required`、`tool_approval_resolved` |
| MCP OAuth 会话内授权 | `mcp_oauth_required`、`mcp_oauth_resolved` |
| 错误 / 会话 / 控制 | `error`、`session_title`、`stop` |

每类事件的数据结构定义在 `internal/event/event_data.go`（如 `AgentToolCallData` 携带 `tool_call_id`/`tool_name`/`arguments`/`hint`，`AgentFinalAnswerData` 携带 `content`/`done`/`is_fallback` 等）。

### 主要订阅者 {#_8-3-主要订阅者}

| 订阅者 | 源码 | 订阅内容 |
| --- | --- | --- |
| SSE Agent 流式 handler | `internal/handler/session/agent_stream_handler.go` | `thought`、`tool_call`、`tool_result`、`references`、`final_answer`、`reflection`、`error`、`session_title`、`agent.complete`、tool approval 与 MCP OAuth 四类 |
| 知识问答 handler | `internal/handler/session/qa.go`、`helpers.go` | `thought`、`final_answer`、`stop` |
| IM 集成（企微等） | `internal/im/service.go` | `final_answer`、`error`、`references`、`agent.complete`、`thought`、`tool_call`、`tool_result`、`mcp_oauth_required` 等，转译为各 IM 平台消息 |

## `internal/runtime` 包 {#_9-internal-runtime-包}

该包很小，是运行时基础设施而非 worker 逻辑：

- `container.go`：`init()` 创建全局 `*dig.Container`（uber dig），`GetContainer()` 供各包注册/解析依赖。所有 asynq server、handler、repository 都经它装配（实际大规模装配在 `internal/container/container.go`）。
- `server.go`：`MarkServerStarted()` / `ServerStartedAt()` / `ServerUptime()` —— 进程启动时刻记录，供运维面板显示 uptime。
- `startup.go`：`SilenceGinRouteSpam()` 抑制约 150 行 Gin 路由注册日志并汇总为一行（`LogGinRouteCount`）；`LogStartupEnv()` 打印精选环境变量横幅（敏感值只显示 `set (N chars)`），并对典型 footgun 发出显式警告（如 `SYSTEM_AES_KEY` 长度不等于 32 时加密实际被禁用、`REDIS_TLS_INSECURE_SKIP_VERIFY=true`）。

## 如何监控任务 {#_10-如何监控任务}

1. **运维面板 / Runtime API**（第 6.2 节）：队列深度、最老 pending 延迟（`latency_ms`）、当日 processed/failed、worker 心跳；按状态浏览任务、查看 `last_error`、`retried/max_retry`、执行 `run_now`/`cancel`/`delete`。
2. **死信表 SQL**：`SELECT * FROM task_dead_letters WHERE scope='knowledge_base' AND scope_id='<kbID>' ORDER BY id DESC;` 或按 `task_type` 聚合失败率；`task_pending_ops` 的 `PendingCount` / `enqueued_at` 可发现从未排空的积压。
3. **日志**：worker 侧统一走 `internal/logger`，关键前缀有 `[TaskInspector]`（取消/巡检）、`asynq dead-letter`、`[SyncTask]`（Lite 模式）、`[Housekeeping]`；启动时每个 pool 打印 `asynq <pool> server starting with concurrency=...`。
4. **Langfuse trace**：开启后每个 asynq 任务是一个 `asynq.<task_type>` SPAN（含 queue、retry、payload 大小元数据），与触发它的 HTTP 请求同 trace（见可观测性文档）。
5. **平台审计**：对 archived 任务的 `run_now`/`delete`/purge 操作写入 `audit_logs`（`system.queue_task_*` 动作），可追责。

## 实现参考

| 模块 | 源码路径 |
| --- | --- |
| 任务注册与 worker pool 构建 | `internal/router/task.go` |
| Lite 模式同步执行器（无 Redis） | `internal/router/sync_task.go` |
| 任务巡检 / 取消 / 运维面板 | `internal/router/task_inspector.go`、`internal/router/task_inspector_errors.go` |
| 队列拓扑与任务类型定义 | `internal/types/task.go` |
| 死信中间件 | `internal/middleware/asynqdl/asynqdl.go` |
| 持久化任务队列 / 死信仓储 | `internal/application/repository/task_queue.go` |
| 死信 / 待处理操作模型 | `internal/types/task_dead_letter.go`、`internal/types/task_pending_op.go` |
| 事件总线 | `internal/event/`（`event.go`、`event_data.go`、`global.go`、`middleware.go`、`adapter.go`） |
| 运行时辅助（DI 容器、启动横幅、uptime） | `internal/runtime/`（`container.go`、`server.go`、`startup.go`） |
| 卡死任务兜底清扫 | `internal/application/service/knowledge_housekeeping.go` |
