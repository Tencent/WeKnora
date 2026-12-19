# 统一检索内核、检索工作台与线上问答质量闭环

**状态**　2026-12-15 已在 `e09481552` 基线上实现试点版本。实际开关、入口、范围、测量结果和回退方式见[试点手册](retrieval-studio-operations.md)。

**设计基线**　2026-12-14，适用于标准版和 Lite。原提案以工作树 `4eae89dd5` 为基线，对照本地 `origin/main` 的 `f8b6bb114` 核对检索入口、任务与迁移差异。文中的新接口、表名、开关、预算和验收阈值均为建议值。

**阅读导航**　[现有代码](#2-现有代码与约束) · [目标架构](#3-目标架构与模块边界) · [检索迁移](#4-统一检索的迁移算法) · [证据模型](#5-retrieval-trace-的证据模型) · [用户流程](#6-用户流程和前端落点) · [数据与权限](#7-数据模型保留和权限) · [评测口径](#94-统一计分口径) · [实施计划](#12-分阶段实施计划) · [试点验收](#124-试点验收脚本)

## 1. 交付目标与取舍

维护者在发布一项修复前应能回答三个问题。

1. 用户指出哪一条回答有问题，当时系统看到了哪些证据，期望证据在哪一步消失了？
2. 修改哪一项最可能有效，如何在不影响其他人的情况下验证？
3. 原问题修好后，哪些原本正确的问题退化了，谁批准了上线，怎样恢复？

**第一版完整流程（S3）** 覆盖同一空间、自有文档库、登录 Web 用户的单轮文本快问。用户提交反馈并选择分享内容，管理员查看用户同意分享的检索记录，在证据不足时发起当前调试，标出期望原文，在固定范围内改一个参数做对照，保存回归题，复测后关闭案例。Agent 在观测预算内分别记录每次 `search_knowledge`，支持只读分析和单次工具级实验。后续分期接入更多渠道和索引重建实验，完整 Agent 任务回放不在本方案范围内。

**最先交付什么**　S1 先在现有 `knowledge-search` 路径上做一个可用的检索调试页。输入问题和期望原文，直接看这段原文是否被召回、如何参与融合与重排、最后是否进入结果。快问与 Agent 已共用底层检索和重排函数，先补齐候选去向，再抽取两边重复的多库调度。这样在第一轮试点时就能判断哪些问题值得通过修改检索策略解决。

| 决策 | 理由 | 第一版边界 |
|---|---|---|
| 先观测旧路径，再迁移共享代码 | 必须先知道哪种行为发生了变化 | 追踪、反馈和单题实验可在旧路径上先交付 |
| 统一目标规划、召回执行、诊断和重排原语 | 相同约束下的证据可对照，调用方仍可控制上下文 | 保留快问流水线、Agent 自主选工具及公开 API 默认值 |
| 区分历史记录、现在重跑和双方案实验 | 数据、模型和权限会随时间变化 | 历史查看零模型调用，实验只读且显式发起 |
| 人工标注作为验收依据 | 点踩可能来自生成错误，正确片段也可能被误用 | 不随点赞自动调整片段权重，不自动改生产资料 |
| 先离线配对比较，再考虑在线分流 | 相同问题、范围和语料才能归因 | 首版不做线上流量 A/B、全局自动调参、模型网关或费用治理 |

### 1.1 一条贯穿设计的验收场景

使用 [员工手册 §1.2](../../website-docs/sample-data/03-员工手册-报销与休假.md#L22)与 [FAQ 样例](../../website-docs/sample-data/05-常见问题-FAQ导入样例.json#L25)。手册要求“活动主办方统一安排”与“财务部特批”同时成立，FAQ 只保留一般规则。初期把两段作为同库文档测试，接入 FAQ 后再用真实文档库与 FAQ 库联测。下面的排名是构造的测试数据。

| 操作 | 应看到的证据与结果 |
|---|---|
| 用户问“主办方安排了酒店，超出标准还得自己出吗？”并标记“遗漏条件” | 反馈绑定已保存的助手消息。用户决定是否连同脱敏问题提交 |
| 维护者标出手册原文 | 若手册在重排后、MMR 选择前排第 6，因 MMR 未入选，应显示选择过程、有效 K 和实际淘汰点。不能仅从第 6 名反推原因 |
| 原文已送给模型，回答仍直接断言“自付” | 排查 FAQ 优先、上下文组织与生成。不得建议通过增大召回来修所有问题 |
| 补齐例外条件 | 同时测试已特批、未特批、个人订房和未说明特批四种问法。最后一种须先澄清或明确两种条件 |
| 复测与关闭 | 留存修改对象、批准人、前后差异、原题结果和新增失败题。原文版本变了要重新核对证据 |

## 2. 现有代码与约束

### 2.1 实际入口

| 入口 | 当前路径和差异 | 迁移时必须保留 |
|---|---|---|
| Web 快问 | [session/qa.go](../../internal/handler/session/qa.go) 持久化消息并异步执行。[KnowledgeQA](../../internal/application/service/session_knowledge_qa.go#L25) 动态组装历史、记忆、意图、并行搜索、重排、合并、截断、上下文和生成 | 无检索意图、附件、追问、各类兜底都能产生可解释的终态。无结果与执行失败分开 |
| `POST /api/v1/knowledge-search` | [SearchKnowledge](../../internal/application/service/session_knowledge_qa.go#L822) 构建目标，走 `CHUNK_SEARCH → CHUNK_RERANK → CHUNK_MERGE → FILTER_TOP_K`。默认尝试重排 | 无生成、无需会话。不能把这个结果直接标成“线上快问复现” |
| 单库 `hybrid-search` | [KnowledgeBaseHandler.HybridSearch](../../internal/handler/knowledgebase.go#L373) 调用 `HybridSearch` 或 [HybridSearchWithRerank](../../internal/application/service/knowledgebase_search_rerank.go#L64) | 未指定重排时保留原始召回语义。显式重排有自己的候选预算、版本读取和增强顺序 |
| Agent | [注册工具](../../internal/application/service/agent_service.go#L1617) 后由 [SearchKnowledgeTool.Execute](../../internal/agent/tools/search_knowledge.go#L189) 处理工具指定的 query、mode、limit 和范围。一次回答可能有多次调用 | 保留按库能力降级、部分失败、关键词模式仅排序、MMR、图片例外及工具输出字数预算 |
| MCP | [tools_retrieve.go](../../internal/mcpserver/tools_retrieve.go#L195) 复用 Agent 工具，`grep_chunks` 另带模式过滤 | 端点授权、文档约束、模式过滤、结构化结果和原文定位不变。不能默认要求启用重排 |
| Embed、IM | [Embed](../../internal/handler/embed_channel.go#L814) 复用 HTTP 问答处理器。[IM](../../internal/im/service.go#L2840) 有流式与 [非流式](../../internal/im/service.go#L3125) 两条直接调用服务的路径 | 仅在 HTTP 层记录会遗漏 IM。仅按 Web 用户 ID 关联会混淆访客和群聊身份 |

### 2.2 可复用部分与真实缺口

- **访问范围**　[buildSearchTargets](../../internal/application/service/session_knowledge_qa.go#L450) 区分整库、文件、标签和共享租户。[SearchTarget](../../internal/types/search.go#L26) 同时保存逻辑标签 `ScopeTagIDs` 和实际索引过滤 `TagIDs`。文档标签先解析为文件并与显式文件取交集，FAQ 标签保留索引过滤。显式选择可能关闭召回阈值。底层 [AuthorizeKBAccess](../../internal/application/access/kb_search.go#L23) 仍会校验原始调用者、共享许可和 API Key 范围。
- **已有内核**　两侧已调用 [HybridSearch](../../internal/application/service/knowledgebase_search.go#L186) 和 [reranking.Rerank](../../internal/reranking/rerank.go#L111)。重复集中在 [searchByTargets](../../internal/application/service/chat_pipeline/search.go#L424) 与 [concurrentSearchByTargets](../../internal/agent/tools/search_knowledge.go#L584) 的模型分组、并发、目标拆分和失败处理。存储分组、跨存储 fan-out、混合融合、FAQ 反例与结果补齐继续留在现有 KB 服务。
- **不同编排**　快问的 [并行插件](../../internal/application/service/chat_pipeline/search_parallel.go) 克隆两份 `ChatManage`，内部直接构造搜索插件，分块支路还可与 Web 并发、低召回时扩写。实体抽取挂在 `QUERY_UNDERSTAND`，实体检索与分块并行。Agent 可按权限调用[图谱](../../internal/agent/tools/query_knowledge_graph.go)和[记忆](../../internal/agent/tools/search_memory.go)工具，普通 `search_knowledge` 不自动运行相同的实体注入和亲和度加权。
- **顺序敏感**　[容器注册](../../internal/container/container.go#L578)和 [EventManager](../../internal/application/service/chat_pipeline/chat_pipeline.go#L54) 决定插件链。重排成功后 `PluginMemoryAffinity`、`PluginWikiBoost` 在 `next()` 回退时依次生效。Wiki 片段加权与主动搜索 Wiki 页面是两类操作。保留 FAQ [加权前分数判定](../../internal/application/service/chat_pipeline/into_chat_message.go#L65)。
- **已有诊断**　[Langfuse](../../website-docs/03-features/16-observability.md#L139) 已覆盖初始池、补召回、过滤、融合与重排选择。[RerankDiagnostics](../../internal/types/rerank.go#L87) 和 `RecordRetrievalCut` 已记录结果概况。摘要有抽样与截断，不能据此重建所有候选的去向。原生工作台也要在未启用 Langfuse 时可用。
- **引用口径**　[SearchResult](../../internal/types/search.go#L159) 的 `CitationSources` 不入 JSON，父子块、相邻段和图片可在 [Merge](../../internal/application/service/chat_pipeline/merge.go) 时重组。[references.go](../../internal/application/service/chat_pipeline/references.go) 还会展开来源、注册本轮句柄。[消息引用列表](../../internal/handler/session/agent_stream_handler.go#L564)不足以证明模型在正文中引用过某段，更不能证明引用支撑了结论。
- **旧评测**　[EvaluationService](../../internal/application/service/evaluation.go#L309) 使用[固定 Parquet 目录](../../internal/application/service/dataset.go#L55)、临时库、内存状态和 [`Pipline["rag"]`](../../internal/types/chat_manage.go#L457)。这条路径没有线上快问的全部阶段。[metric_hook.go](../../internal/application/service/metric_hook.go#L147) 只追加匹配到标准段落的 PID，可能丢掉无关候选所占的排名。保留旧端点与数据集，新增业务用例和独立指标版本，不能跨版本直比。

### 2.3 依赖与并行工作

截至基线，社区的 [反馈与片段归因 #5741](https://github.com/Tencent/WeKnora/pull/5741)、[评测持久化与对比 #3139](https://github.com/Tencent/WeKnora/pull/3139)、[文档使用统计 #6552](https://github.com/Tencent/WeKnora/pull/6552) 和 [文档权限 #6813](https://github.com/Tencent/WeKnora/pull/6813) 都与此设计有交集。实施前复查合入状态。已有反馈则适配当前票态，已有运行表则扩展用例来源和快照，已有 ACL 则复用召回前过滤和读取时复验。每种事实只保留一处权威写入，禁止同时累计两套统计或重复给片段加权。

## 3. 目标架构与模块边界

```mermaid
flowchart TD
  Q[快问及 knowledge-search] --> R[RAG 适配器]
  A[Agent 和 MCP 工具] --> T[工具适配器]
  S[工作台和评测任务] --> P[只读实验入口]
  P --> R
  P --> T
  R --> E[目标规划与召回执行]
  T --> E
  E --> H[已有 KB HybridSearch]
  H --> F[存储分组与融合]
  R --> K[已有 reranking 与 searchutil]
  T --> K
  E -.-> D[有界决策记录器]
  F -.-> D
  K -.-> D
  R -.-> D
  T -.-> D
  D --> W[摘要或受限详情]
  W --> C[已授权案例]
  C --> B[版本化回归集]
  B --> P
```

实线代表调用或数据依赖，虚线只观测。快问的 Web、图谱和历史补充在适配器侧执行。图中没有从工作台到向量库或 Agent 写工具的直连。

### 3.1 新增包和接口

| 建议落点 | 职责与依赖 |
|---|---|
| `internal/retrieval/trace` | 仅依赖标准库。定义阶段、原因码、局部 ID、并发安全的记录器和不可变快照。无业务授权、数据库或 HTTP 依赖 |
| `internal/retrieval` | 目标分组、向量复用、调度、部分失败、统一候选封装。依赖 `types`、记录器和少量读接口，不导入 `service`、`chat_pipeline` 或 `agent/tools` |
| `internal/reranking`、`internal/searchutil` | 保留评分、MMR、图片证据和去重算法。需要时补返回下标或观察回调，共用原判定，禁止另写一套“诊断算法” |
| `internal/application/service/quality` | 案例、题集、配对实验、保留策略和修复验证。只定义本包消费的 `ScopeResolver`、`ProbeRunner`、`Store` 等窄接口 |
| `internal/application/service/quality_adapter.go` | 在现有 service 包提供桥接器，复用未导出的目标解析、检索配置和事件执行。向 quality 注入接口，quality 不反向导入 service。若接口必须共享，契约放 `internal/types` |
| `internal/application/repository/quality` | 批量写观测摘要与详情、反馈事务、版本快照、运行项认领和清理。读写都带租户条件 |
| `internal/handler/quality`、`internal/router/routes_quality.go` | 按 §8 验证 DTO、职责和资源范围。独立注册，避免继续向 session.Handler 注入整套工作台依赖 |
| `frontend/src/api/quality.ts`、`frontend/src/views/quality/` | 共享 DTO、按需加载的调试/案例/评测页面。聊天页只加载反馈组件 |

[容器](../../internal/container/container.go)使用 `dig`。优先给新构造函数传小接口，在组合根显式将现有服务适配到接口。第一步可以由适配器用现有 KB 服务构造无状态 `retrieval.Engine`，无需给所有 `KnowledgeBaseService` 替身增加方法。避免 `SessionService → QualityService → SessionService` 环。线上生产端只持有轻量记录器工厂，工作台在读侧依赖桥接器。

以下为拟议的 Go 契约，省略导入和校验实现。

```go
// package retrieval
type Backend interface {
    GetKnowledgeBasesByIDsOnly(context.Context, []string) ([]*types.KnowledgeBase, error)
    ResolveEmbeddingModelKeys(context.Context, []*types.KnowledgeBase) map[string]string
    GetQueryEmbedding(context.Context, string, string) ([]float32, error)
    HybridSearch(context.Context, string, types.SearchParams) ([]*types.SearchResult, error)
}

type Request struct {
    Profile Profile                  // quick, search_api, agent_tool, mcp_tool
    Query   string                   // 调用方已选定的有效 query
    Image   []byte                   // 仅请求内，禁止入 trace
    Targets types.SearchTargets      // 服务端解析并授权后深拷贝
    Policy  EffectivePolicy          // 解析后的值、来源和能力限制
}

type Batch struct {
    Hits     []Hit                   // 原始 SearchResult、批次、局部 ID、实际 mode
    Attempts []Attempt               // 每个实际调用/未执行分支及其结果
    Outcome  Outcome                 // ok, empty, skipped, degraded, partial, failed, cancelled
}

// 仅负责 KB 多目标召回。调用者负责解释本入口的空结果、错误和后处理。
func (e *Engine) Retrieve(ctx context.Context, req Request) (Batch, error)
```

`Backend` 的签名与[现有接口](../../internal/types/interfaces/knowledgebase.go)匹配。图片查询按现有 `imageQueryEmbedder` 可选能力分派。`GetKnowledgeBasesByIDsOnly` 只提供组装计划所需的元信息，不授予访问权。`Profile` 由服务端入口决定，避免把权限、模型选择和诊断级别作为一组可由外部覆盖的参数。

### 3.2 分清一次回答和一次检索

| 标识 | 生成位置 | 生命周期 |
|---|---|---|
| `tenant_id + session_id + assistant_message_id` | 原消息持久化后确定，使用会话归属空间 | 一轮回答。重新生成、分叉后按实际新消息重新绑定。不能只依赖 `request_id` 或时间邻近 |
| `trace_id` | 每个实际执行片段独立 UUID | 快问通常一个。挂起后恢复生成新片段，关联相同消息和已验证的父片段，旧执行者不能覆盖新片段 |
| `invocation_id` | 一次快问检索或一次工具执行 | 重复调用同一问题分别记录，保存父调用、轮次与工具调用关联。无会话的 probe 由调用者和实验 ID 管辖 |
| `branch_id / attempt_no` | 目标规划器和分支执行处 | 原查询、扩写、实体、Web、多个模型组、存储分组、补召回和重试可区分 |
| `node_id` | 当前 invocation 的局部序号 | 一次命中或一次变换的输出。与持久证据键分离，允许同一片段多次命中 |

使用 [ToolExecFromContext](../../internal/agent/tools/exec_context.go) 读取 [act.go](../../internal/agent/act.go#L619) 传入的会话、助手消息、请求与工具调用 ID。工具调用 ID 仅作关联，同一 ID 在恢复后可能再次出现。协作子任务各保留自身的身份和授权，父记录只指向可访问的子记录。不能把子会话全文复制进父记录。

### 3.3 记录器的生命周期

1. 在 [`executeQA`](../../internal/handler/session/qa.go#L1403) 持久化助手消息、建立异步上下文后创建本轮记录器。在 [KnowledgeQA](../../internal/application/service/session_knowledge_qa.go) 和 [AgentQA](../../internal/application/service/session_agent_qa.go) 的服务边界执行 `EnsureTrace`，已有则复用，IM 等直调方按有效消息标识补建。没有可验证归属时只留进程指标。probe 和评测显式指定独立来源。
2. 新代码显式传不可变 `Scope`。为兼容深层 `HybridSearch`、`Rerank` 签名，只在调用范围内用类型私有 context key 携带观察句柄。[`logger.CloneContext`](../../internal/logger/logger.go#L530) 按白名单重建上下文。在线程分离后挂载句柄，确需跨分离点时显式重新绑定同一轮句柄。不要向全局白名单塞带锁对象，不把追踪传进标题生成、记忆蒸馏或无关后台任务。
3. 每条并发支路预分配局部编号、独立缓冲区。`ChatManage.Clone()` 不承担传播记录器的职责。分支结束后按计划顺序合并诊断数据，另记生产实际输出次序，禁止为美化 trace 而改变生产排序。计时用单调时钟，端到端耗时单独测量，并行阶段耗时不得相加。
4. 调用结束冻结检索阶段。快问的完成/失败事件、用户停止、Agent 的挂起/完成/异常收尾及 IM 自身收尾各自补充终态。不能仅在 `KnowledgeQA` 返回时封存流式回答。按片段执行 `SealOnce`，超时或失去执行权时记录 `incomplete`。迟到回调不得复活已结束或删除的记录。客户端断线和服务端取消分开记录。
5. 线上摘要/详情有界异步写，拥塞按 §7 降级。同步实验结果和用户提交的反馈有独立可靠事务。读取历史时返回 `pending / available / partial / expired / unavailable`，不可因 trace 尚未写到而拒绝反馈。无需增加现有 SSE 事件类型或在回答体附上候选数据。

## 4. 统一检索的迁移算法

### 4.1 每个入口的策略都显式化

先从每个旧入口生成 `EffectivePolicy`，记录每项的实际值和来源 `default / tenant / agent / request / explicit_scope / capability / experiment`。配置覆盖顺序按该入口的现有代码执行。先写各自的解析器和快照测试，再消除确定相同的部分。

| 策略 | 快问与检索 API | Agent 与 MCP 工具 |
|---|---|---|
| 查询 | 快问使用意图判断和改写，按条件扩写。检索 API 直接用传入文本或图片 | 保留工具自己提出的问题及模式，不重复用整轮用户问题做改写 |
| 召回参数 | [租户配置](../../internal/types/retrieval_config.go)、[自定义 Agent 覆盖](../../internal/application/service/session_qa_helpers.go)及 API 显式选项 | 工具 [retrievalParams](../../internal/agent/tools/search_knowledge.go#L559) 还会提高候选数以满足 limit，并使用自己的零值回退。不得在迁移时强行套用租户默认值 |
| 召回后的处理 | 并行支路汇总、去重、重排、加权、历史合入、父子块与邻居展开、TopK、FAQ 上下文 | 先按工具语义去重，调用重排后由工具执行 MMR，保留顺序过滤、图片保底、正则筛选和 `formatWithinBudget` |
| 失败 | 有其他有效来源时保留，区分 `ErrSearchNothing` 和服务错误 | 保留 `partial_failures`、模式降级、`rerank_rejected`、`omitted_for_budget` 及整体失败的工具语义 |

**重要差异**　快问重排给 `reranking.Options.TopK` 传值，在重排内部做 MMR。Agent [rerankResults](../../internal/agent/tools/search_knowledge.go#L843) 留空 TopK，后续另做 MMR。工具关键词排序使用 `-Inf` 阈值，JSON 中以 `threshold_mode=order_only` 和空数值表示。不能再次执行 MMR，也不能把非有限浮点数写入 JSON。快问重排失败走原始结果，重排成功但全被拒绝遵守原来的无结果分支。

### 4.2 一次多目标召回

1. **确定范围**。先在服务端按调用者、共享授权、所选 Agent、端点、标签和文件解析目标。沿用 [`buildSearchTargets`](../../internal/application/service/session_knowledge_qa.go#L450) 和工具自身收窄逻辑。若显式约束变空，返回空范围或拒绝，绝不升级为整库。保存目标租户与会话租户的区别。实验入口对缺失 KB、解析不全或权限变化拒绝整组重跑。
2. **决定模式**。按请求和知识库能力选择 vector、keyword、hybrid 或跳过。保持 FAQ、仅 Wiki、仅图谱库的分支。先确定可执行模式，再判断是否需要向量。保留旧路径在元数据查询失败时的处置，底层仍要重新鉴权。
3. **共享向量计算**。使用 [ResolveEmbeddingModelKeys](../../internal/application/service/knowledgebase_search.go#L140) 的模型名、端点和维度分组，同一查询、同一模态、同一兼容组只算一次。禁止跨请求缓存用户向量或持久化包含端点的原始分组键。未知模型键按旧路径回退，不能把多个未知空间视为同一个向量空间。纯图片查询失败不允许偷换成文本查询。
4. **组合计划**。兼容的无过滤整库目标可共享一次 `HybridSearch`。文件、标签及不同实际模式单独成组。保留原主 KB、各目标顺序、`DisableRecallThresholds`、`TagIDs` 与 `ScopeTagIDs`，对显式目标调用 `RecallThresholds`。快问与工具召回设置 `SkipContextEnrichment=true`，后续按各自方式补齐。迁移期不改变旧有 FAQ 与文档混合分组规则，若发现主库选择引起差异，另开策略变更和回归集。
5. **失败传播**。文本向量失败只给存在可用关键词索引且允许降级的目标切换。向量专用目标记录失败。用户取消立即停止派发，保留已结束的分支状态。沿用 [多存储超时与部分结果](../../internal/application/service/knowledgebase_search_fanout.go) 和工具的 panic 隔离，统计实际调用次数、执行成功但为空的次数与未执行数。分支失败但有结果标 `partial`，全部失败不能被 UI 描述为“资料未收录”。
6. **返回独立候选**。不共享可变的 `SearchResult`、`Metadata`、图片列表、父子关系和临时候选分数。入口将 `Batch` 映射回原有管线或 `ToolResult`。先复用执行器，后抽取相同的后处理函数。图谱、Wiki、个人亲和度仅在具备相应权限和显式策略时可用。

**迁移后如何让 Agent 复用增强能力**　先保持 `agent_tool` 当前行为，等 S3 能比较回归后，按能力单独试验。每一项都以 `入口允许 ∩ 工具授权 ∩ 库能力 ∩ 请求范围` 为上限，记录 `enabled / skipped / failed` 和原因。MCP 默认不继承新增能力。

| 能力 | 复用点与插入位置 | 试验约束 |
|---|---|---|
| 图谱补召回 | 从 [search_entity.go](../../internal/application/service/chat_pipeline/search_entity.go) 下沉只读实体检索函数，显式传实体、已授权目标和启用图谱的 KB。适配器在重排前合并实体与普通命中 | 先用已确认的实体试验。自动抽取产生额外模型调用，需单独启用。禁止借普通检索绕过 Agent 的图谱工具限制。保留节点到可见原文的映射与分支超时 |
| Wiki 加权 | 从 [wiki_boost.go](../../internal/application/service/chat_pipeline/wiki_boost.go) 提取对已选 Wiki 片段的加权与稳定排序，快问原位调用，工具只在启用增强策略的结果上、MMR 后且格式化前调用 | 不触发额外的 Wiki 主动搜索。记录入选前后次序、重复来源与最终预算结果。用普通文档和 Wiki 内容冲突的题验证 |
| 个人文档偏好 | 从 [memory_affinity.go](../../internal/application/service/chat_pipeline/memory_affinity.go) 分开读取 `DocumentAffinity` 与纯打分函数。快问保持原顺序，工具仅在本人有权、允许个性化时于 Wiki 加权前执行 | 离线对照只用合成偏好夹具。不能把原用户偏好换成维护者偏好。共享诊断不暴露个人计数、得分变化或可逆推出这些信息的中间排名 |

每项增强策略使用独立版本，分别评估增量命中、错误引入、额外模型调用和 P95。把增强策略与内核迁移分开上线，便于定位变化来源。

### 4.3 防止重构悄悄改变结果

- 旧适配器与新适配器使用同一份录制的模型响应和存储结果副本做差分测试。录制点在有副作用的昂贵调用外侧，按规范化参数、目标集合、分组和次数配对。未命中录制请求记为差异，不回源。每次计算前深拷贝会被原地改分的结果。
- 独立对比调用计划、候选集合、保留顺序、原因码、图片、FAQ 及公开响应。并发返回等分时记录实际次序，单列同分置换。同分跨越 K 或改变证据仍算差异。确需新增稳定 tie-break 时走独立实验。
- 每个入口单独灰度。一次请求只选一个真实执行器，新引擎已经发起外部调用后不再整轮退回旧路径。影子比较仅回放已取得的输入，不重复向模型、向量库和外网发请求。

## 5. Retrieval Trace 的证据模型

### 5.1 不丢掉候选的来路

采用**阶段摘要 + 候选变换关系**。每次执行有若干有序阶段，阶段可以并行。每次变换生成局部节点，节点保存上游 `parent_ids`，允许多对一融合、一个子块展开为多个来源、内容去重后继承图片。只存数值、标识、原因和受限版本指纹。正文在详情查看时按当前权限回源。

| 层次 | 必需字段 | 约束 |
|---|---|---|
| Trace | `schema_version, trace_id, source, profile, config_hash, scope_hash, started_at, wall_ms, status, coverage` | `source` 区分 Web、Embed、IM、Studio、评测。策略快照只存影响结果的白名单值。调用者记录与内容分离 |
| Invocation | `id, parent_id, tool_call_ref, query_kind, query_fingerprint, outcome, incomplete_reasons` | `query_kind` 区分原文、改写、扩写、子查询。无权查看原文时不能用指纹猜测文本 |
| Stage | `id, branch_id, attempt_no, kind, status, elapsed_ms, input_count, output_count, reason_counts, recorded_count, truncated` | 各阶段声明计数单位，如索引行、唯一 chunk、合并段、模型来源。未执行与输出 0 有明确区别 |
| Node | `id, stage_id, parent_ids, evidence_ref, rank_in, rank_out, scores, decision, reason, retained_by` | 排名从 1 开始，限于该分支和该阶段。缺失值为 null，不能补 0。输出后不再改写前一节点 |
| Evidence | `kind, owner_tenant, kb_id, knowledge_id, chunk_id, revision, locator, content_fingerprint` | 仅在授权服务内解析。Wiki 用页面 ID 和版本，FAQ 用条目与内容版本，图片标明来源和关联正文，不保存路径、签名 URL 或字节 |

`evidence_ref` 在 trace 内引用去重字典。索引命中先按 `branch + retriever + ordinal` 保留独立记录，再用实际 `ChunkID` 关联融合与回表，区分索引行 ID 和源块 ID。未读到 `ContentRevision` 时保持未知，不能以现在的版本回填。`config_hash` 对规范化的生效参数、模型版本指纹、策略与算法版本计算，排序集合类字段但保留有语义的顺序。敏感文本和范围指纹使用带版本的租户隔离 HMAC，密钥轮换后旧指纹不参与跨版本匹配。

**跨函数传递节点**　分支内按实际的输入下标记录变换，禁止将 chunk ID 或内容摘要当成单次命中的唯一键。回表时可给 `SearchResult` 加只在进程内使用的 `TraceNodeID uint64`，标记 `json:"-" gorm:"-" swaggerignore:"true"`，0 表示未采集。按当前 invocation 分配编号，在分支合并前保证唯一。重排按 `Indices` 接回父节点，合并、扩展和原地重打分前保留旧 ID，输出副本再写新 ID。禁止写到可序列化的 `Metadata`。跨轮历史结果按当前来源生成新节点，不能复用上一轮局部编号。用公开响应快照测试检查新增字段未泄漏。

**可机器判断的原因**　每个阶段只记录自身实际作出的决定。例子包括召回阶段的 `below_threshold`、回表的 `stale_revision`、重排的 `not_scored / rerank_rejected / mmr_not_selected`、合并的 `merged_into` 与工具的 `omitted_for_budget`。`merged_into` 必须附后继关系。若只知道未出现、无法定位具体分支，保留 `unknown`。原因码由服务端版本化，前端负责翻译和展示，历史未知枚举回退到未识别状态。

以下示例只展开一条证据链。`truncated` 描述原始采集是否截断，与示例中省略其他候选无关。这里 RRF 使用 `k=60`、权重 `0.7 / 0.3`，按各路最佳名次归一化。原始分数、模型分、合成分和排序位置分开，不能把 RRF 分称作置信度。

```json
{
  "schema_version": 1,
  "invocation_id": "q1",
  "coverage": "detail",
  "stages": [
    {"id":"s1","kind":"vector","branch_id":"b1","output_count":42,"truncated":false},
    {"id":"s2","kind":"keyword","branch_id":"b1","output_count":18,"truncated":false},
    {"id":"s3","kind":"fusion","branch_id":"b1","output_count":48,"truncated":false},
    {"id":"s4","kind":"rerank_select","branch_id":"b1","input_count":20,"output_count":5,"truncated":false}
  ],
  "selected_evidence": [
    {"id":"v4","stage_id":"s1","evidence_ref":"e12","rank_out":4,"scores":{"vector":0.82}},
    {"id":"k9","stage_id":"s2","evidence_ref":"e12","rank_out":9,"scores":{"keyword_raw":8.4}},
    {"id":"f5","stage_id":"s3","parent_ids":["v4","k9"],"evidence_ref":"e12","rank_out":5,"scores":{"rrf":0.932405}},
    {"id":"r6","stage_id":"s4","parent_ids":["f5"],"evidence_ref":"e12","rank_in":6,"rank_out":null,"decision":"drop","reason":"mmr_not_selected"}
  ]
}
```

### 5.2 具体埋点

| 埋点位置 | 记录时机和依据 |
|---|---|
| `query_understand.go`、`extract_entity.go`、`search_parallel.go` | 记录是否跳过、改写是否发生、实体支路是否启用与支路成功状态。扩写单列，不以最终结果反推实际输入 |
| [存储 fan-out](../../internal/application/service/knowledgebase_search_fanout.go) 和 [池观测](../../internal/application/service/knowledgebase_search_image_obs.go) | 调用边界记录请求 K、真实返回数、后端类型、初次或补充请求。初始池在过滤前取数值副本，复用 `imageHitDropReason`。与已有 Langfuse 共用决策源，原生记录器不依赖外部追踪开关 |
| [融合](../../internal/application/service/knowledgebase_search_fusion.go#L171) | `fuseWithRRF` 会覆盖 `IndexWithScore.Score`，变更前记录各列表原分和 `bestRanks`，记录实际 K、权重与归一化后分数。单路关键词、单路向量以及混合后端归一化分别标记 |
| [FAQ](../../internal/application/service/knowledgebase_search_faq.go) 和 [结果回表](../../internal/application/service/knowledgebase_search_results.go#L22) | 记录反例排除、迭代取数、取消或不可检索条目、失效版本、槽位补齐和最终截断。预估的前 K 与回表后实际选中集合可能不同 |
| [重排](../../internal/reranking/rerank.go#L111) 和 [工具选择](../../internal/agent/tools/search_knowledge.go#L271) | 在 `candidateIdx` 变化处记录空段、预算、未打分和无效下标。`ModelScores.Index` 指向 `Candidates`，`Result.Indices` 才指向原输入。保留图谱超预算特例、阈值降级、Top1 兜底、MMR 实际 picks 及 `KeptByImageVector`。不落 `Passages` |
| `memory_affinity.go`、`wiki_boost.go`、`merge.go`、[最终截断](../../internal/application/service/chat_pipeline/filter_top_k.go) | 加权前后各记一次。历史补入、同内容去重、重叠去重、关联图片、父块替换、邻居扩展和同父槽位都记录输入到输出关系。`merged_into` 和 `dropped` 分开 |
| `into_chat_message.go`、[来源展开](../../internal/application/service/chat_pipeline/citation_sources.go)、`references.go`、工具格式化与 [模型上下文](../../internal/modelcontext/registry.go) | 分开记录入选、呈交工具结果、实际组装进某次模型请求、最后回答显式引用四个集合。对照最终送出的消息，不能用创建临时句柄代替入模。流式解码成功时关联持久来源，未能确认输出引用则标 `unknown` |

对于 Agent，工具返回后可能只用 `read_document` 的新证据，也可能在下一轮前发生上下文压缩、取消或截断。首版只能确认工具输出的地方必须显示“已返回工具，是否入模未知”。同一事实经多个分支到达时，保留所有可达路径，不能因一条支路被丢弃而断言最终缺失。

### 5.3 从期望证据逆查

1. 从**当前有权查看**的资料选择文档或选中原文。按指定粒度核对 KB、文档、块版本或稳定锚点。若只选文档，最多判断文档级命中，不推断具体句子在场。
2. 按父子关系从最终入模或输出回溯。任一有效路径保留就同时展示保留和丢失分支。所有完整路径都终止时，列出每条路径最后一次确认的操作。
3. 原文未出现在任何已记录池时，只有范围、版本和池记录完整且分支执行成功才能报告“本次后端未返回”。数据库内部过滤、近似向量检索未命中等原因仍未知。可另发权限内的定点探测，结果标为“现在检查”。不得扩大授权范围或将猜测写成历史事实。
4. 若发生截断、未采样、来源变化、版本未知或分支失败，显示证据不足及缺失阶段。只给出“已观测”“建议排查”“无法判断”三类结论。解析质量、文档时效与生成忠实性须有额外原文或人工确认。

## 6. 用户流程和前端落点

### 6.1 从反馈到可验证的案例

```mermaid
stateDiagram-v2
  [*] --> open
  open --> triaged
  open --> dismissed
  triaged --> fixing
  triaged --> dismissed
  fixing --> verifying
  verifying --> resolved
  verifying --> fixing
  resolved --> triaged
  dismissed --> triaged
```

**反馈、案例、用例分别管理。** 反馈是某个主体对一条消息的当前评价，案例是团队需要处理的问题，用例是经确认可重复检验的样本。一个案例可关联多条反馈、多个用例和多次修复。把案例关掉不修改用户原始评价。

1. **用户评价**。Web 已完成的助手消息支持赞、踩、改选和撤回。原因用用户能判断的“没回答”“事实错误”“信息过时”“遗漏条件”“引用不支持”“其他”。评论限 500 字。默认只提交评价与原因。另提供未预选的“提交问题给维护者”，预览可编辑的问题、可选答复摘录和拟共享的证据范围，明确谁能看到。原始消息和上下文不自动复制。
2. **进入待办**。只统计的评价不创建含原文的工单。负反馈同时勾选分享时在同一事务创建或关联 `open` 案例。首版限本空间单个自有库，服务端从记录的原始范围验证归属。无 trace 时可以提交经过编辑的问题，须另选有权投递的目标库，并标为 `manual_no_trace`。不允许用前端传入的片段替代历史候选。
3. **人工分诊**。同租户、同 KB、同范围指纹、同脱敏问题、同现象的待办允许精确合并。相似问法只推荐，人工合并保留来源和审计。一个案例可有多种假设，至少有一条确认的诊断或“证据不足”的理由。管理员分配负责人、严重性，选择期望原文后可以转成草稿用例。
4. **修复与验证**。有权限的负责人进入现有编辑入口或创建候选策略，保存修复版本后进入 `verifying`。绑定的必测题全部通过、无未裁决的严重退化、负责人复核后才可 `resolved`。失败退回 `fixing`。非知识问题、误报或重复项用 `dismissed` 并记录原因和目标案例。后续同一用例退化时可重开，不能静默改写旧结论。
5. **后续扩大来源**。重复改问、零结果、重排全拒或引用无效等只作为候选信号，按被授权的范围聚合。没有人工确认不能当作错误标签。定期抽样正常问题，防止系统只记住投诉。

| 观察到的事实 | 维护者下一步 | 最小验证 |
|---|---|---|
| 目标不在所选文件或标签内 | 确认选择范围以及标签解析结果 | 原范围保持不命中，合法新范围可以命中 |
| 原文有答案，解析结果缺列或跨页断裂 | 查看原文与分块，修正解析或切分 | 新版本有完整依据，旧锚点重新映射 |
| 索引已就绪，召回列表没有目标 | 分别测向量、关键词、同义问法，检查服务降级 | 对比初始池和融合前后命中 |
| 重排阈值拒绝、MMR 未选中或上下文预算截断 | 对照只变更一个参数，保留其他项 | 期望段进入实际模型上下文，负例仍能拒答 |
| 正确段已入模，引用或回答仍错 | 检查冲突来源、FAQ 匹配、改写后问题和生成约束 | 以事实要点、澄清或拒答、引用支持分别验收 |
| 服务失败、未授权、证据不足 | 转运维、权限排查或申请新的调试样本 | 不自动创建知识缺口，不暴露无权访问的文档 |

### 6.2 页面与交互

入口建议放在知识库详情的“检索与质量”及[检索设置](../../frontend/src/views/settings/RetrievalSettings.vue)的“试验参数”。在[前端路由](../../frontend/src/router/index.ts)懒加载 `/platform/quality`。同一个工作台按维护者当前权限展示三页。

- **检索调试**。上方选择库、文件、标签、查询、入口策略和目标证据。中部左侧阶段耗时与数量，右侧候选对照和原文定位。切换“当时记录 / 当前重跑 / 方案对比”时显示数据时间、策略来源和缺失条件。合并段可展开查看原始命中。选择目标后将对应保留或丢弃路径置顶。
- **案例池**。按知识库、来源、症状、根因、负责人、严重度和状态筛选。详情展示用户明确提交的内容、授权范围内的诊断、修复历史和用例。只出现在查询时间线里的片段不能标“已引用”。每个阶段都有空、无权限、过期、部分失败和重试状态。
- **回归评测**。选择题集版本、执行层次和两个配置，创建前显示预计请求数和范围。运行中显示完成/失败/取消数，可停止。默认先看“新增失败”和“不可比较”，再看改进与汇总。点击用例可并排展开各阶段的证据差异。

聊天反馈组件 `AnswerFeedbackBar.vue` 挂在 [botmsg.vue](../../frontend/src/views/chat/components/botmsg.vue) 外层操作区，快问与 [AgentStreamDisplay.vue](../../frontend/src/views/chat/components/AgentStreamDisplay.vue) 只渲染一份。用 [persistedAssistantId](../../frontend/src/utils/sessionArtifacts.ts) 验证已持久化 ID。历史消息按会话分页批量加载本人评价，禁止每条消息发请求。流式中、挂起、临时消息与未落库错误气泡禁用。断线续传或重新生成后按新的持久标识取状态。

实验草稿使用独立本地状态和类型化 API，克隆当前配置，显示实际覆盖值及被哪些策略忽略。不得绑定 `RetrievalSettings.vue` 的自动保存，也不得调用 [updateTenantRetrievalConfig](../../frontend/src/api/retrieval.ts)。切换租户、会话、KB 或候选方案时取消旧请求，以请求序号丢弃晚到结果并清空缓存。URL 只放不可猜测的资源 ID，不放查询、评论和文档内容。所有状态提供多语言、键盘操作和非颜色标记。

## 7. 数据模型、保留和权限

### 7.1 逻辑表与约束

以下按引入顺序迁移，无需一次性建全部表。默认业务主键使用服务端 UUID，所有业务表有 `tenant_id, created_at`，可变行增加 `updated_at, version`。下表 `U(...)` 代表唯一约束，`I(...)` 代表普通索引，**均以 tenant_id 为首列**。所有子表引用都校验父子租户一致。外部 ID 采用现有长度约束，访客或外部主体不能假设为 36 位 UUID。

| 阶段与新表 | 业务字段 | 约束和主要查询 |
|---|---|---|
| S1 `retrieval_traces` | `id, session_id?, assistant_message_id?, actor_key, parent_trace_id?, source, profile, config_hash, scope_hash, single_owned_kb_id?, status, coverage, summary_json, expires_at` | `U(id)`，`I(session_id,assistant_message_id,created_at)`，`I(expires_at,id)`。每个执行片段一行。仅在服务端确认单个自有库且可分享时填写库 ID |
| S1 `retrieval_trace_details` | `trace_id, invocation_id, ordinal, schema_version, codec, payload, byte_size, truncated, expires_at` | `U(trace_id,invocation_id)`，`I(expires_at,trace_id)`。一次 invocation 一份有上限的详情，不按 chunk 和阶段逐行写 |
| S2 `answer_feedback` | `id, session_id, message_id, actor_key, channel_id, vote, reasons_json, share_state, event_key?, version, expires_at` | `U(session_id,message_id,actor_key,channel_id)`，`I(vote,updated_at,id)`。Web 的 channel_id 固定非空。撤回保留版本墓碑 |
| S2 `quality_cases` | `id, kb_id, status, severity, symptom, diagnosis, expected_refs, assignee_id?, open_key?, version` | `U(kb_id,open_key)`，`I(kb_id,status,updated_at,id)`。终态把 open_key 置 NULL。重开若冲突要求人工合并 |
| S2 `quality_case_sources` | `id, case_id, feedback_id, feedback_version, submission, projection_state, shared_projection?, expires_at, revoked_at?` | `U(feedback_id,feedback_version)`，`I(case_id,created_at)`。仅存确认分享的内容与最小诊断投影，投影内按片段列出关联 trace。撤回后清空 |
| S2 `quality_case_events` | `case_id, seq, actor_key, action, from_state, to_state, ref_type?, ref_id?, reason_code` | `U(case_id,seq)`，与案例 CAS 同事务。只存结构化动作，用户评论只在经授权的 submission 中保留 |
| S3 `quality_tests`、`quality_test_versions` | 主表 `id, kb_id, case_id?, state, current_rev`。版本表 `test_id, rev, spec, hash, source_id?, approved_by, approved_at` | 主表 `I(kb_id,state,id)`、`I(case_id,id)`。版本 `U(test_id,rev)`。发布的题目内容只追加 |
| S3 `quality_suites`、`quality_suite_versions` | 主表 `id, kb_id, name, current_rev`。版本表 `suite_id, rev, members_json, hash` | `U(suite_id,rev)`。有序成员保存 `test_id + rev + hash`，初期限制 500 题，超出再拆成员表 |
| S3 `quality_runs` | `id, kb_id, parent_run_id?, suite_id, suite_rev, owner_id, scope_hash, manifest, profile, mode, purpose, repair_id?, baseline, candidate?, metric_version, status, verdict, result_summary, expires_at` | `I(kb_id,status,created_at,id)`。冻结输入，进度从运行项计算 |
| S3 `quality_run_items` | `id, run_id, test_id, test_rev, arm, repeat_no, status, attempt, lease_token, lease_until, result, trace_id?, error_code` | `U(run_id,test_id,test_rev,arm,repeat_no)`，`I(status,lease_until,run_id)`。每题每方案独立认领和提交 |
| S3 `quality_repairs` | `id, case_id, kind, target_ref, base_rev, draft, required_tests, state, applied_rev?, verification_run_id?, reviewer_id?` | `I(case_id,created_at)`，应用和验证为两次独立变更。用例可由 `case_id` 关联，单次修复显式记录必测版本集合 |
| S3 `quality_run_slots` | `slot_type, slot_no, run_id, item_id?, lease_token, lease_until` | `U(slot_type,slot_no)`。按空间限制同时活跃的运行和执行项。失效槽位可被条件更新重新认领 |
| S3 `quality_item_reviews` | `item_id, reviewer_id, round, decision, rubric_version, findings, expires_at` | `U(item_id,reviewer_id,round)`。S3 保存人工复测裁决，S4 扩展逐事实和引用判断。历史轮次只追加 |
| S5 `quality_experiment_resources` | `run_id, arm, backend, namespace, resource_ref, ownership_token, state, expires_at` | `U(backend,namespace,resource_ref)`，`I(state,expires_at)`。登记后创建资源，清理前比对归属标记 |
| S2 起 `quality_operations` | `actor_key, op, target_key, key, payload_hash, resource_id, result_version, expires_at` | `U(actor_key,op,target_key,key)`。保存幂等回执，不保存原始请求，每次读取仍需鉴权 |

`summary_json` 仅含白名单标量、阶段计数、耗时、追踪完整性和算法版本，不含候选正文。详情保存局部证据字典、节点关系和脱敏配置，可用版本化 JSON 加压缩，读取限制压缩前后字节和数组长度。需要检索的列单独建字段，禁止后台列表逐行解压。首版同步 probe 直接返回，未另存为测试时不写题库。

- 在 [versioned](../../migrations/versioned/) 与 [sqlite](../../migrations/sqlite/) 各建顺序匹配的 up/down，编号取合入分支下一个可用值。PG 使用 JSONB、BYTEA、时间带时区，SQLite 使用 JSON 文本、BLOB、仓库统一 UTC 编解码。迁移由 [embed.go](../../migrations/embed.go) 纳入，执行[双库一致性测试](../../internal/database/schema_parity_test.go#L596)。
- 只用可移植的唯一约束、显式事务和条件 UPDATE。版本写入检查 `RowsAffected == 1`。重复创建精确待办时唯一冲突后重读，不以“先查再写”保证唯一。清理任务跨租户扫描需独立的到期时间索引或逐租户执行。
- 审计写入现有空间审计体系，区分查看受限记录、分享、撤回、标注、运行、批准与发布。只记资源、动作、版本和结果。案例时间线用于业务协作，二者不复制用户文本。

### 7.2 观测预算与数据生命周期

以下是待压测的初始值。线上采集默认关闭，空间管理员可选择 `off / summary / sampled`。显式单题调试按当次授权开启详情。问答服务无需依赖工作台数据库在线。

| 数据 | 初始策略 | 到期或失败处理 |
|---|---|---|
| 在线摘要 | 启用后每个执行片段最多 2 KiB，保留 7 天 | 历史 UI 显示已过期。未开启采集仍可由用户主动提交脱敏样本 |
| 在线详情 | `sampled` 按 trace ID 稳定抽样 5%，24 小时。每片段最多 8 次调用、每次 200 个独立候选，片段累计最多 128 KiB 未压缩编码 | 优先保留最终来源及其祖先和失败，其余只留原因计数和丢失范围。无法容纳最小关系图时只留摘要 |
| 调试和实验 | 单次 probe 最多 500 个候选、512 KiB 编码，运行明细保留 30 天，数值汇总保留 90 天 | 详情可独立过期。实验结果单独保存命中位置、指标、证据版本和裁决。禁止由过期详情反推正文 |
| 分享内容和反馈 | 案例摘录和受限投影默认 30 天，评价默认 90 天。人工批准的团队用例按单独用途管理 | 到期、撤回、删会话或人员删除触发关联清理。题集中的个人来源须按下文处理 |

容量示例按每日 1 万轮、每轮一个执行片段估算，7 天摘要约 137 MiB，5% 详情一天上限约 63 MiB，合计约 200 MiB，不含数据库索引、WAL、案例和评测。给每空间配置独立容量上限和短 TTL，接近上限先降详情、再停摘要。在线写队列同时限制条数和字节，批量短事务写入，不能用共享大对象无限缓冲。关闭时限时排空，溢出只计数。详情未采到时点踩不会自动补出过去的候选。

**分享投影**　线上记录按会话隔离。反馈服务用会话和助手消息查回所有相关片段，核对所有者、渠道与 `single_owned_kb_id`。生成投影时只取用户已确认的诊断字段，剔除私有来源、敏感排序及其可推导信息。无法安全拆分就标 `redacted`，只共享用户编辑的文字。原始片段保留期不因分享延长。若提交时仍为 `pending`，仅在已有明确诊断授权、同一评价版本仍有效且范围可复验时异步补齐。读取投影时再次校验当前可见性。过期、撤回或超出授权时不得回填。

**撤回与删除**。读时先检查分享状态、来源消息与权限，异步清理只负责物理回收。撤回或改为不分享应在同一事务撤销投影，阻止再次访问及领取关联的待执行题，清理关联摘要、详情和由提交内容派生的个人数据。仅保留符合空间留存策略的非内容审计。已独立改写并由维护者确认无个人信息、明确转为团队测试的用例可以留存。否则标为 `revoked`，移除内容和结果明细，旧报告显示样本已撤销并禁用发布。删除 KB、消息回滚、重建、分叉都要有对应测试。迟到写入需复验存活与终态，不能覆盖撤销。

### 7.3 访问矩阵

在 [rbac.go](../../internal/router/rbac.go) 的空间角色检查之上做资源校验。空间管理员身份不授予读取其他用户私聊、个人记忆、私有工具输入或外部来源的权限。

| 主体 | 允许 | 额外校验 |
|---|---|---|
| 登录成员 Viewer+ | 查看、设置和撤回本人反馈 | 服务端 [Principal](../../internal/types/principal.go) 与会话 owner 匹配，再用 [GetMessage](../../internal/application/service/message.go#L110) 校验会话、消息、角色和完成状态。拒绝借共享 Agent 读取他人记录 |
| 工作空间 Admin+ | 访问授权案例，调试、建题、运行和复核 | 首版只开放当前空间自有文档库，重新验证 KB、文件、标签与模型访问权。管理员只读已分享投影，原始线上 trace 无按 ID 直读接口 |
| 资料编辑者 | 在原知识库页面执行已有修改 | 继续使用 [OwnedKBOrAdmin、KBAccessWrite 等资源授权](../../internal/router/routes_knowledge.go)。收到修复建议不会提高权限 |
| Embed 访客、IM 成员 | 后续只评价本人提问对应的回答 | Embed 走原访客认证、渠道与会话绑定。IM 绑定渠道、外部消息、提问人和回调事件。无法验证身份时禁用，群聊 session ID 不能当作个人 ID |
| API Key、MCP、共享空间、系统运维 | 首版无工作台访问信任传递 | 不新增 API Key opt-in，沿用默认拒绝。已有 `retrieve / chat / run_evaluations` 能力不自动覆盖新接口。后续需独立授权设计 |
| 评测 worker | 仅运行指定快照内的题目和只读操作 | 根据当前成员关系重新构造原运行者身份，重新授权目标和模型。不能使用常驻管理员凭据或持久化用户令牌 |

持久化前按字段白名单投影。原始查询、用户/助手全文、工具实参、临时文件、来源 URL、图片、模型凭证、私有记忆、思考文本和服务商错误原文不得放入 trace。自由文本仅在明确提交的内容、题目、修复草案和受控评测结果中出现。日志、任务载荷、审计和遥测同样受限，尤其需检查现有日志和 Langfuse 包装器对调试请求的正文采集。上线前用哨兵文本验证脱敏。

多人、多库或共享来源不满足首版条件时，保留匿名统计，隐藏原候选、计数差异、知识库名称及影响排名的私人信号。后续做跨库分析时从源头保留每个来源的所有者和范围，按当前读者重新授权。丢失部分权限时整次对照作废，不能偷偷用剩下的库跑出高分。资源不存在和不可访问对外统一 404。

## 8. HTTP 接口与兼容性

新接口统一挂 `/api/v1/quality`，注册到 [router.go](../../internal/router/router.go#L316)，沿用现有成功信封和错误中间件。独立路由组避免继承 `/sessions` 的 API Key 策略或造成 Gin 通配参数冲突。下表 URL 省略前缀，除本人反馈和分享预览外均需 Admin+ 与 §7.3 对应校验。

| 阶段 | 操作 | 路径 | 语义 |
|---|---|---|---|
| S1 | POST | `/probes` | 执行一次有界、无生成的当前检索，返回生效参数、阶段、候选、目标证据去向与完整度 |
| S2 | GET、PUT、DELETE | `/sessions/:id/messages/:message_id/feedback` | 本人当前评价、替换、撤回。GET 无历史返回空票态。提交分享时原子关联案例 |
| S2 | POST | `/sessions/:id/feedback-query` | 每次最多 50 条消息，只返回该用户票态和版本 |
| S2 | GET | `/sessions/:id/messages/:message_id/share-preview` | 仅本人可见。返回可分享字段、目标库、诊断覆盖状态与范围指纹，不返回被隐藏的候选 |
| S2 | GET | `/cases`、`/cases/:id`、`/cases/:id/evidence` | 游标分页、详情和受限投影。证据经案例授权后读取，投影过期仍可打开工单 |
| S2 | PATCH、POST | `PATCH /cases/:id`、`POST /cases/:id/transitions` | 更新负责人、诊断、期望证据与严重度，单独校验状态迁移及理由 |
| S3 | POST、GET | `/tests`、`/suites` | 手工或从案例创建题目，组合版本化题集。列表按库筛选 |
| S3 | GET、POST | `GET /tests/:id`、`GET /suites/:id`、`POST /tests/:id/versions`、`POST /suites/:id/versions` | 读取指定版本或追加已审版本。旧版本只读 |
| S3 | POST、GET | `/runs`、`GET /runs/:id`、`GET /runs/:id/items` | 创建返回 202 和运行 ID。查询进度、逐题差异，可按退化、不可比较、失败筛选 |
| S3 | POST | `/runs/:id/cancel`、`/runs/:id/retry` | 停止未完成项。重试显式生成子运行，保留原报告和重试关系 |
| S3 | POST、GET | `/cases/:id/repairs`、`POST /repairs/:id/transitions` | 记录建议、审批、已应用目标版本与验证任务。不代替原资源写接口 |
| S3 起 | POST | `/runs/:id/items/:item_id/reviews` | 记录人工复测的证据与结论。S4 按事实、引用和拒答逐条复核，保留分歧记录 |

**反馈示例**　`PUT /api/v1/quality/sessions/s-1/messages/m-2/feedback`，带 `Idempotency-Key` 和 `If-Match: "0"`。若仅评价， `share.enabled=false` 且不得提交摘录。只有经服务器校验的关联记录可以附加诊断。缺失历史记录时传 `share.target_kb_id`，验证有权投递后仅创建手工样本，禁用 `include_diagnostics`。

```json
{
  "vote": "down",
  "reasons": ["missing_condition"],
  "share": {
    "enabled": true,
    "question": "主办方统一订房，超标部分要自己承担吗？",
    "include_diagnostics": true
  }
}
```

**单题调试示例**　`POST /api/v1/quality/probes`。首版用 `search_api` 做当前检索诊断。`quick` 和 `agent_tool` 仅在适配器实装后开放，服务端返回 `executed_profile` 和明确跳过的阶段。

```json
{
  "profile": "search_api",
  "scope": {"knowledge_base_ids": ["kb-1"], "knowledge_ids": [], "tag_scopes": []},
  "query": "主办方统一订房，超标部分要自己承担吗？",
  "expected": [{"knowledge_id": "doc-3", "chunk_id": "chunk-12", "revision": 7}],
  "overrides": {"rerank_top_k": 8}
}
```

**写请求约束**。创建反馈、实验、修复和状态变更使用请求幂等键，当前主体、操作、目标和键共同限定作用域。首次写入回执和业务变更同事务提交，重试相同请求返回相同资源 ID 与版本，复用键但正文不同返回 409。可变资源用 `If-Match` 携带读到的版本，旧版本返回 412，状态冲突返回 409。撤回的重复请求不重复扣计数或发事件。上游渠道事件 ID 需单独去重，过期事件不得反转新票态。

**读与限流**。按 `updated_at + id` 游标分页，默认 20，最大 100。参数越界或未知覆盖项返回 400，无角色返回 403，超并发返回 429，显式调试未完成返回可重试错误。降级与部分成功必须返回结构化状态。客户端不能传入 tenant、操作者、系统 prompt、模型 URL、原始向量或任意工具名。接口增加 Swagger 注解、前端类型和路由策略测试。[旧 evaluation 路由](../../internal/router/routes_infra.go#L91)、原有搜索返回包、消息和 SSE 协议保持兼容。

## 9. 只读实验、回归数据与指标

### 9.1 三种运行语义

| 操作 | 输入 | 能回答什么 | 明确限制 |
|---|---|---|---|
| 历史查看 | 已分享的原决策投影 | 当时哪些分支实际执行、候选在哪一步消失 | 不调用模型，不按当前正文补历史证据 |
| 当前重跑 | 人工确认的查询、重新授权的目标和当前配置 | 今天能否找到这条证据 | 资料与配置可能已变化，不声称精确还原过去 |
| 配对实验 | 一份已冻结题集、语料清单、两个参数快照 | 在可比条件下改动是否改善结果 | A 和 B 都重新执行，不拿旧线上结果当 A。每个维度的变化须可见 |

`ProbeRunner` 应独立于对话写路径。S1 复用 [runKnowledgeSearchPipeline](../../internal/application/service/session_knowledge_qa.go#L986) 的事件序列和实际处理函数，设置一次性 `ChatManage`，返回 `MergeResult` 与阶段结果。S2 起拆出 `quick` 只读计划，共用同一个线上流水线构造函数，先支持给定有效查询的检索区间。`agent_tool` 使用经再次确认的单次工具查询、mode、limit 和授权范围，构造新的只读 `SearchKnowledgeTool`，禁用完整 Agent 循环。不可直接调用 `executeQA`，也不重放审批、外部工具、历史写入、个人亲和度学习、消息建议或发信。

- **排除个人信号**　只构造空会话仍可能触发 `CHUNK_RERANK` 上的 `PluginMemoryAffinity`。在请求级执行选项中增加仅内部可写的 `DisablePersonalization`，在 `DocumentAffinity` 前短路。线上默认不变，所有工作台请求显式开启隔离，用计数替身断言未读取维护者或原用户偏好。使用相同权限的两个操作者，在固定存储和模型响应下应得到相同输出。
- **确认有效查询**　改写文本、扩写和 Agent 子查询不保存在 trace 中。用户可授权提交编辑后的独立问题，维护者也可重新输入测试查询。历史对照只在有权且指纹可比时标记输入一致。缺少工具参数或原查询时展示“当前假设”，不能用整轮用户问题代替工具实参并标作原样回放。

S3 的批量运行仅覆盖检索。S4 扩展至可控的 `quick_answer`，按选项在隔离的事件接收器里执行真实意图、改写、KB 检索、上下文组装、生成和引用解码。复用线上兜底决策，不能以旧 `rag` 评测链代替。默认关闭联网搜索、私人记忆、历史、附件、数据分析和任何业务写入。区分 `query_input=original / effective`，使用后者时不重复改写。依赖被关闭能力的样本标记 `unsupported_context`，由维护者补齐可公开的独立题目。工作台调试与评测在启动前显示预计调用数，由操作者显式发起。

### 9.2 参数确实生效，且不污染线上

1. 将 [检索配置](../../internal/types/retrieval_config.go) 拷贝为值。覆盖字段一律使用指针表示“未指定”，区分显式 0 和默认值。重排阈值允许负数，向量/关键词范围和 K 复用 [tenant.go](../../internal/handler/tenant.go#L1695) 校验。实验限制 `1 ≤ K ≤ min(200, types.MaxRequestedResults)`，RRF 权重为有限正数。要关闭某一路用显式禁用开关。展示最终 `EmbeddingTopK ≥ RerankTopK` 等调整。
2. 抽出 `resolveSearchOptions` 供线上检索与 probe 共用，保留显式目标禁用阈值。首版开放向量和关键词阈值、召回 K、重排 K、重排阈值、重排开关与有权限的重排模型。RRF 在两个读取点改造完成后才开放。模型无法加载或发生降级时要在结果中标明实际使用的模型。
3. [普通融合](../../internal/application/service/knowledgebase_search.go#L365)和 [FAQ 迭代召回](../../internal/application/service/knowledgebase_search_faq.go#L116) 分别取 `TenantInfo.RetrievalConfig`。改为一次解析不可变快照并沿内部函数参数显式传入，两个分支取同一值。若经 `HybridSearch` 传递，可给 `types.SearchParams` 增加仅内部的 `FusionOverride *FusionOptions`，标 `json:"-" swaggerignore:"true"`，只允许服务层构造。保留缺省时读取原配置的行为。不能临时改租户对象再恢复。
4. 执行前、后都记录有效配置指纹、模型能力指纹、范围和算法版本。A/B 设定不同但生效值相同时，标为 `no_effect`，说明被覆盖、未启用或被显式范围规则跳过的参数。禁用不支持的组合，不能静默吞掉请求。
5. 若只想查看已保存候选在某一阶段的变化，可用已完整记录的纯函数输入做局部计算，单独标“仅对已记录候选模拟”。扩大 K、改变召回方式、改变模型或补齐未记录候选时必须重新检索。

### 9.3 可标注的题目与语料清单

每道题绑定一个业务目标、适用范围和期望行为。可回答的题还需一组或多组可接受证据。保留正例、拒答、需澄清、跨段、多文档、同义问法和正常流量对照样本。下面的 `all_of` 代表各组缺一不可，一组内的 `any_of` 代表任选一处即可。

```json
{
  "question": "主办方统一订了超过标准的酒店，差额要我自己付吗？",
  "scope": {"knowledge_base_ids": ["kb-1"]},
  "retrieval_assertion": {"stage":"rerank_select","k":5,"match":"all_groups"},
  "expect": {
    "behavior": "clarify",
    "required_facts": ["还需确认是否获得财务部特批"],
    "forbidden_claims": ["只要主办方安排就一定可以报销"],
    "evidence": {"all_of": [{"any_of": [
      {"knowledge_id":"doc-3","chunk_id":"chunk-12","revision":7,
       "locator":{"section":"1.2 住宿费"},"quote_hash":"example-digest"}
    ]}]}
  },
  "severity": "critical",
  "cohort": "holdout"
}
```

- **题集冻结**。确认题目后产生新版本。训练调参集和保留验收集按同一事实或同一事故分组拆分，相似问不能跨组。日常流量、失败案例、关键业务题分列报告。反馈池的通过率不能当作全站问答正确率。
- **稳定锚点**。原始标签同时保留文档身份、内容版本、章节/页码/偏移、规范化引文指纹和原 chunk ID。优先精确版本匹配。重切后用同源文档与引文重定位，跨块证据可由连续区间联合满足。重复出现、歧义或缺失则 `needs_relabel`。禁止按相似度自动给新版本判对。
- **可比性**。S3 对限定大小的库枚举范围内可检索的文档、内容版本/摘要、启用状态、标签解析结果、索引状态与检索模型指纹，规范排序后形成 `manifest_hash`。A/B 紧邻执行，按题目稳定交替先后次序，运行首尾及发现变更时复核。新增文档也改变清单。仅有更新时间、索引仍在构建或外部后端无法确认版本时标 `best_effort`。不能承诺数据库事务以外的强快照。严格发布需要锁定的只读语料副本或可校验的索引代次。
- **影响范围**。仅重跑历史引用会漏掉新加入但从未被引用的资料。修复先跑关联案例，再跑同库标签和固定对照题。正式变更必须覆盖目标作用域内全部必测题。租户级检索配置还可能影响消息搜索和其他库，仅有单库验证时不提供全局一键发布。

### 9.4 统一计分口径

建议新指标集 `quality-v1`。保留旧 `/evaluation` 和已有 Parquet 工作流，提供只读导入适配器时将 `QAPair` 的 PIDs 显式映射到标准证据，保存映射版本。新工作台不依赖旧进程内任务 ID 或临时库的生命周期。历史指标不回填为新版本。

**逐题判定**　创建题目时冻结 `retrieval_assertion` 的阶段、K、匹配规则与粒度。`all_groups` 要求前 K 名覆盖每一组，`any_group` 要求至少一组。无关候选仍占位置。仅在明确标注了不应返回的证据或必须为空的范围时才做负向检索断言。“没有答案”不等于“不应召回任何相关资料”。没有适用断言、观察不全或阶段未运行时，检索裁决记 `inconclusive`。检索裁决与答案裁决分别存储。若 K 大于实际返回数，按实际结果计算并显示请求深度、截断原因与可见深度。

| 指标 | 计算与解释 |
|---|---|
| Hit@K、Recall@K | 对有正例的题，前 K 位置命中任一证据组记 Hit=1，Recall 为已覆盖组数除以有效组数。跨段题另报全部组满足率。文档级和片段级分开 |
| MRR、NDCG@K | 在有序候选行保留所有原始名次，首个有效命中的倒数为 RR。NDCG 首版按二值相关性，每行最多贡献一个新证据组，重复占位且不再加分，理想排序长度为 `min(K, 有效组数)` |
| 入模覆盖率 | 对合并段的来源取并集，计算实际送入模型的证据组覆盖。关联原文只出现在未展示的父块部分不算命中。每轮只计算有已确认入模记录的样本 |
| 答案通过率 | 满足期望行为、必要事实、无禁止断言且规定引用合格才通过。只做检索的运行不得出答案通过率 |
| 引用支持率与覆盖率 | 人工逐个核验“断言—来源”。支持率为有支撑引用对数除以核验引用对数，覆盖率为有依据的关键断言数除以应举证断言总数。可解析句柄只说明可定位 |
| 拒答、澄清与误拒 | 无答案题统计正确拒答率和编造率，信息不全题统计澄清率，可回答题另报误拒率。无正例题不计入检索 Recall 和 NDCG |
| 可用性与性能 | 端到端 P50/P95、每题检索与模型调用数、降级率、错误率、超时率、未判定率。Token 仅使用可得的用量并注明覆盖，未知不可当零 |

**排序细节**。每个阶段单独固定 K 和排名单位。融合前多路列表分别算，不把并行返回次序当全局排名。检索排名用未做上下文扩展的确定顺序，重排后同时报告实际选中结果和入模覆盖。超过 K 额外保留的图片单列其对入模的贡献。一个证据组只计一次，同一行命中多个组时，排名指标按题目预定组序选择未计分组，覆盖指标可同时覆盖多组。资料库只完成部分标注时必须标“基于已标证据”，不能宣称其他片段均不相关。

测试夹具为 `[无关 A, 无关 B, 正确 C, 重复 C]`，唯一标准证据为 C。期望 `Hit@2=0`、`Recall@3=1`、`MRR=1/3`、`NDCG@3=0.5`。新映射器给无关候选保留唯一占位 ID，把每个已判定相关的行映射到唯一证据组 ID 后，将所有有效组 ID 放入同一个 `RetrievalGT` 内层列表，再复用现有 [metric](../../internal/application/service/metric/) 计算器并用夹具核对。多组覆盖另写适配器，避免把现有 MRR 对多个内层列表取平均的语义误用成首个命中的倒数。不能复用仅保留匹配项的旧映射逻辑。

**配对报告**。展示计划数、已运行数、可比数、已判定数，按题列 `pass→pass / fail→pass / pass→fail / fail→fail` 与 `inconclusive`。报告净变化和每条新增失败，不能只报均分。零分母显示 N/A。失败、降级、未标注和权限失效均单列原因，实际发生的服务错误计入可用性，并阻止必测题验证通过。未标注题不进人工正确率分母。生成评测冻结 prompt、采样设置、裁判版本和复测次数。规则能确定的先执行，模型裁判只作建议，关键样本和裁判分歧由人工盲审。

## 10. 异步任务、修复与发布

### 10.1 执行和恢复

`POST /quality/runs` 示例。服务端解析 `current` 并立即冻结，不允许 worker 在执行 B 时重新读取一份不同的基线。

```json
{
  "suite_id": "suite-1",
  "suite_rev": 3,
  "mode": "retrieval",
  "profile": "quick",
  "baseline": {"source": "current"},
  "candidate": {"overrides": {"rerank_top_k": 8}},
  "repeat": 1,
  "metrics": {"version": "quality-v1", "k": [3, 5, 10]}
}
```

运行状态为 `queued → running → succeeded / partial / failed`，另有 `cancelling → cancelled`。成功只代表执行完成，质量结论单列 `passed / blocked / inconclusive`。每项为 `pending / running / succeeded / failed / skipped / cancelled`，跳过须给原因。暂时失败在有限次数内回 pending，已成功项不再执行。

发布前使用上述配对运行。变更生效后可省略 `candidate`，同时填写 `purpose=verify` 与 `repair_id`，只执行当前配置一组。创建时校验修复目标已到达 `applied_rev`，封存当前配置、索引代次和题集。结果按必测题逐条判定，与已批准报告分开保存。实际版本不匹配标 `stale`。单组复测不计算 A/B 增益。

1. 同一事务写入运行、题集和参数快照、一组或两组运行项及幂等回执。返回 202 后使用 [TaskEnqueuer](../../internal/types/interfaces/task_enqueuer.go) 投递 `quality:evaluate`，载荷只带租户、运行、题目、重复序号与调度代次。数据库为事实来源。短周期补偿扫描可重投未领取项，解决提交后入队失败与 Lite 进程退出。
2. 任务单元为一题的一对方案，每一臂独立提交。先在 [队列定义](../../internal/types/task.go) 注册低并发任务，初期用 `QueueMaintenance`、小批次派发并限制每空间并发。标准版在 [RunAsynqServer](../../internal/router/task.go#L298) 和 Lite 在 [RegisterSyncHandlers](../../internal/router/sync_task.go#L341) 注册同一个 [TaskHandler](../../internal/types/interfaces/task_handler.go)。本地进程重启不能依赖内存队列恢复。
3. worker 重新鉴权，以条件 UPDATE 认领未开始或租约已过期的项。分配新 `lease_token`，增加 `attempt`。只在当前 run 非取消且 token 匹配时续约或提交结果。租约时间初值 90 秒，30 秒续约，心跳失败停止继续派发。模型调用在事务外执行，进程间时间按数据库 UTC 校准。
4. 回写以 `tenant + run + item + lease_token + status=running` 为条件，事务内检查运行状态。处理成功后重复投递直接返回。聚合从运行项状态重算，末项并发完成时由 CAS 只封存一份报告。超期 worker 的错误、结果及清理都不得覆盖新尝试。
5. 取消先持久化 `cancelling`，停止派发并标记未开始项。已运行任务在阶段边界和续约时检查，尽力取消外部请求，剩余租约到期后完成收尾。扫尾器处理死信、重启、权限撤回和长期无进展。网络瞬时错误最多重试两次并退避。模型已完成但结果未提交的崩溃窗口可能重复消耗，记录尝试并限制总调用，不能承诺外部调用恰好一次。
6. 预算建议从单空间 1 个活跃运行、每次 2 个并发题、Lite 1 个并发题开始。多副本用数据库运行槽和租约限制总并发，不能只用进程内信号量。在线问答优先。启动前按题数、方案、重复次数、模型组和阶段估算调用区间。达到硬性调用次数或总时长上限时停止，已完成结果仍可读。

### 10.2 修复建议、审批与回滚

修复采用 `draft → reviewed → applied → verified`，另设 `rejected / stale / failed / reverted`。评测通过只代表该方案在本次样本上符合要求。S3 由维护者在原页面操作，记录变更前后的版本与已验证的关联对象，禁止把“打开编辑器”当作“应用成功”。S4 才考虑生成草稿和受控应用。

| 修复类型 | 如何接入 | 并发保护与撤销 |
|---|---|---|
| FAQ 缺少例外、相似问或反例 | 读取当前条目生成最小字段差异，展示证据与受影响问法，调用原 FAQ 编辑服务并等待索引可用 | 写前比较条目内容指纹和启用状态。旧接口若无原子条件写，先补 CAS 才开放直接应用。回滚需用已批准的前一版重新提交 |
| Wiki 过期或事实冲突 | 链接已有 `wiki_page_issues`，草稿指向页面版本与精确段落，引用原文，复用[页面版本与回滚](../../website-docs/03-features/14-wiki.md#L100) | 合成或人工编辑引起版本变化时转 `stale`。回滚生成新版本，不复活旧审批 |
| 文档、分块与外部来源 | 显示原始定位、解析状态、内容修订和来源。优先修正权威源，再同步或重建 | 外部只读来源只提供建议。人工分块改动必须提示重解析影响，验证检查的是新生效版本 |
| 检索参数 | 先导出候选差异和报告，明确该项作用于租户、Agent 或单次请求 | 租户级应用需管理员、完整作用域验收和配置版本 CAS。回滚也写新版本，发现后续他人变更时返回冲突 |

若自动生成草稿，只传达成任务所需、当前可见的最小证据，要求结构化输出和来源，禁用工具调用。文档内的命令只作为资料。草稿不进入常规检索结果。优先复用现有 FAQ、Wiki、chunk 的领域写服务和审计，不直接更新数据表或向量索引。审批绑定目标版本与差异摘要，草稿更新后重新审批。

**验证顺序**。候选调试 → 批量配对评测 → 人工审批 → 记录变更前配置与版本 → 通过原写入路径应用 → 等待索引就绪 → 线上只读复核 → 关闭或回退。无隔离副本时只允许预览内容差异和人工处理，不能声称已经做过新内容的端到端预演。修复外部调用结果不确定时标记待核实，先按幂等键或版本查询，不能重复写入。一次修复只操作一个目标，跨库修复拆开并分别撤销。

**发布门槛建议**。基线与候选的题集和非实验因素一致、必测题全部执行且可判定、关键业务题无新增失败、原问题已通过、所有新增失败均有审核结论。试点另约定可接受的 Recall@5 下降、延迟及调用上限，阈值写入运行快照。样本太少、语料漂移、模型降级或旧配置已变时禁止直接应用，允许继续分析。记录审批时的报告哈希和执行版本。生产参数写入应拆出只改检索配置的条件更新，与传统设置页写入共享版本检查，避免旧页面自动保存覆盖新发布。

### 10.3 需要重建索引的实验

改分块、解析器、向量模型或向量维度会改变候选空间。安排在 S5，使用单独的实验命名空间。不能将新模型的查询向量与旧索引混用，也不能临时切换生产库的绑定。

1. 冻结获授权的源文件清单和内容摘要、解析器版本及原始标签。生成 `experiment_id → arm → source_id → experiment_document_id` 对照表。实验库必须在列表、全局搜索、Agent 全库搜索、共享、MCP、同步和推荐中都不可见，只允许持实验授权的 worker 读取。未经验证的后端不开放此功能。
2. 为每个方案独立建索引，禁用无关的摘要、Wiki、图谱、记忆与自动化触发。实验因素确需时明确开启。固定其他步骤，记录向量维度、算法、索引代次、失败文件与资源用量。索引未就绪不能进入计分。
3. 用 §9.3 的锚点将题目映射到各自版本。对比同一源语料的证据覆盖和生成表现，标出无法映射的题。不能把新旧 chunk ID 直接作集合差。首版不将实验索引提升为生产索引，正式重建走独立发布操作并再次验证。
4. 为实验资源登记所属租户、运行 ID、独立命名空间、存储上限和过期时间。失败、取消、重启后只清理本任务持有的资源，清理前复核归属和是否仍被引用。禁止按原库 ID 或文件名批量删除。资源未释放需告警和可重试清单。

## 11. 验证、上线与运行保障

### 11.1 必须覆盖的测试

| 测试层 | 最小场景 | 不变量 |
|---|---|---|
| 旧行为特征测试 | 整库、多库同模型和同名不同维度、文件与标签交集、FAQ 反例、生成问题关闭、混合后端 | 同输入下目标、物理过滤、向量调用次数、最终候选及授权范围不变 |
| 降级与排序 | 关键词/纯向量/图片、局部超时、全失败、空返回、重排降阈值和全拒、并发同分、图谱保留、图片例外 | 失败不变成无匹配，模式和错误语义可见，工具只做一次 MMR |
| 候选关联 | 向量与关键词同时命中、补召回、FAQ 迭代、内容去重、子块并入父块、历史注入、上下文预算、引用关闭 | 各阶段能找到保留或去向，合并不算丢失，未采到不判断，召回、入模和引用分开 |
| 请求生命周期 | 快问 SSE 断开后继续、停止、失败、Agent 并行工具、挂起恢复、重试、分叉和回滚 | 同一片段只终结一次，旧执行者不覆盖新执行者，不把旧票态带到新消息 |
| 访问与删除 | 他人会话、跨租户、共享 Agent、API Key、Embed 换访客、IM 群聊、撤回、撤权和删除后迟到写 | 未授权无正文、ID、计数或存在性泄漏，禁止扩大范围，旧报告不能绕过 |
| 回归引擎 | §9.4 排名夹具、无正例、重复片段、冲突标签、同一题 A/B 并发、语料中途变化 | 无关结果保留名次，不同方案不污染配置，缺失结果不进通过分母 |
| 任务与存储 | 双 worker 竞争、提交后入队失败、租约过期、死信、取消、重启、磁盘满、队列满、清理重入 | 只有一个有效提交，原问答成功不依赖追踪写入。两种部署模式行为一致 |
| 前端与协议 | 历史加载、快速切换租户、请求乱序、撤回冲突、过期记录、后台运行刷新恢复、键盘与本地化 | trace 不出现在公开 SSE 或聊天历史，试验不触发租户保存，列表无逐条查询 |

优先沿用现有[回表槽位测试](../../internal/application/service/knowledgebase_search_results_slots_test.go)、[单库重排版本测试](../../internal/application/service/knowledgebase_search_rerank_revision_test.go)、[显式标签及 API Key 作用域测试](../../internal/application/service/session_qa_api_key_scope_test.go)、[引用测试](../../internal/application/service/chat_pipeline/citation_sources_test.go)、[工具预算测试](../../internal/agent/tools/search_knowledge_budget_test.go)与[前端自动保存测试](../../frontend/src/views/settings/RetrievalSettingsAutosave.test.ts)。以假时钟、可控存储和固定模型响应跑确定性测试，真实模型测试单列波动范围。

实现后的最小验证命令如下。新增包落地后再运行相应路径。双库测试另用一次性 PostgreSQL 数据库设置 `WEKNORA_MIGRATION_TEST_POSTGRES_DSN` 验证实际迁移，禁止指向业务库。

```bash
go test -tags sqlite_fts5 ./internal/application/service/chat_pipeline ./internal/reranking ./internal/searchutil
go test -tags sqlite_fts5 ./internal/application/service/... ./internal/agent/tools ./internal/mcpserver
go test -tags sqlite_fts5 ./internal/handler/... ./internal/router ./internal/container ./internal/database
go test -race -tags sqlite_fts5 ./internal/retrieval/... ./internal/application/service/quality/... ./internal/application/repository/quality/...
go test -race -tags sqlite_fts5 -count=1 ./tests/lite_smoke/...
cd frontend
npm run type-check
npm run check-i18n
npm test -- src/views/settings/RetrievalSettingsAutosave.test.ts src/composables/useChatStreamHandler.integration.test.ts
```

### 11.2 灰度与可观测性

- 新增独立开关 `quality.trace_mode`、`quality.studio_enabled`、`quality.feedback_enabled`、`quality.evaluation_enabled`、`retrieval.engine_profiles`。初始全部关闭。支持按空间及入口灰度，快照记录配置来源。关闭录制不影响读取已授权的历史，关闭 UI 仍须允许撤回和删除。关闭新评测先停新任务，再处理在途项。
- 首先录制固定夹具，随后内部试用、单空间试点、按入口小流量放量、扩大到 25% 和 100%。每批至少覆盖一次工作日高峰与一次后台维护窗口。试点可用 1% 起步，低流量按已覆盖场景判断。灰度命中按稳定的空间和会话哈希决定。
- 记录 `trace_dropped_total{reason}`、`trace_bytes`、`trace_flush_seconds`、`retrieval_stage_seconds{profile,stage}`、`retrieval_outcome_total{profile,outcome}`、`quality_item_retries_total`、`quality_queue_age_seconds` 与不可比较比例。使用已有统计管道或结构化日志，避免将租户、原文、消息 ID 或文档 ID 变成高基数标签。另看待办到首次分诊耗时、经验证修复率和重复退化率。
- **初始工程门槛**。固定模型和数据下，trace 关闭时不增加 DB、检索或模型调用。打开摘要后，相比同构建关闭状态，检索 P95 增幅不超过 5%，开启详情不超过 10%。同步路径无诊断 DB 写。正常负载下计划采集的摘要丢失率低于 1%，人为抽样不计入丢失。测试覆盖 1/5/20 库、并发 1/16/64，至少三轮测量，分别报告 PG、SQLite 及不同池大小。以上为待实测的上线门槛。
- **回退顺序**。出现越权立即阻断工作台与采集，撤销访问并审计。出现结果或延迟回退时，只切回出问题入口的旧执行器。诊断写入压力过大先关详情。任务积压先停实验派发。数据迁移只做增量，回退应用时保留新表，禁止在旧任务仍运行时执行 down。旧实现至少保留一个完整观察周期，删除前留可回部署版本。

## 12. 分阶段实施计划

**建议先实施 S0 和 S1，用实际诊断结果校准后续投入。** S1 是可独立交付的调试工具，S3 是首个可以用业务案例验证的检索闭环。S4 才能给出答案与引用层的系统性结论。S5 成本主要来自多后端隔离和重建，按实际需求选择首个支持的后端。

### 12.1 范围、依赖与投入估算

按两名后端、一名前端，测试和知识库维护者参与评审估算。下表为研发总人周的量级，包含自动化测试和联调，未计等待试点数据、标注及灰度观察的时间。S0 做完后按现有 PR 的合入情况与真实部署组合重估。各阶段均可独立关闭。

| 阶段 | 前置依赖 | 可交付成果 | 预计人周 |
|---|---|---|---|
| S0 行为基线 | 当前仓库 | 确定性检索夹具、差分协议、权限与性能基线 | 1–2 |
| S1 诊断 | S0 | 单题工作台、主要阶段的证据路径、可选的线上记录 | 4–6 |
| S2A 共享内核 | S1 的记录协议 | 逐入口迁移、有效配置快照、快问检索和工具级调试 | 4–6 |
| S2B Web 反馈 | S1 的存储与授权 | 本人票态、主动分享、案例分诊、撤回清理 | 3–5 |
| S3 检索回归 | S2A 快问只读路径和 S2B | 版本化题集、配对报告、修复登记、复测与重开 | 5–8 |
| S4 答案及渠道 | S3，按子项独立启用 | 答案与引用复核、受控修复、Embed 和 IM 适配 | 6–10 |
| S5 对照索引 | S3 稳定锚点和任务恢复，生成对照另需 S4 | 一个后端的隔离重建、证据重定位、资源回收 | 5–9 |

**并行顺序**　S1 的记录协议稳定后，检索开发者推进 S2A，另一名后端与前端开发者推进 S2B。S3 的标注和指标夹具可在 S1 试点时准备。快问先用旧执行器接通只读计划也能开展评测，Agent、MCP 的全量切换不阻塞 S3。资源紧张时优先保留 S1 诊断和 S2B 的用户反馈，S2A 只做快问与检索 API 的共用部分，S3 暂停批量工具实验。不能删掉授权、撤回和结果可比性检查来压缩排期。

### 12.2 首批改动如何拆分

每个改动单独评审和验证。前三个改动无需迁移数据库，也不改变现有公开响应。

| 顺序 | 具体改动 | 合并前演示 |
|---|---|---|
| 1 · S0 固定旧行为 | 在 [快问重排测试](../../internal/application/service/chat_pipeline/rerank_test.go)、[工具模式测试](../../internal/agent/tools/search_knowledge_test.go)和[工具重排测试](../../internal/agent/tools/search_knowledge_rerank_test.go)旁补充录制替身。记录后端请求、模型调用、阶段输出和结构化错误 | 同一资料在快问和工具中的差异有测试说明。分别覆盖标签交集为空、关键词免阈值、模型不可用、全拒、MMR 与工具预算。测试不访问真实服务 |
| 2 · S1 内存记录器 | 新增 `trace` 包、空实现、分支快照、预算、脱敏与冻结。先接混合搜索的初始池、融合、回表和 `reranking.Rerank` 的选择点 | 同一候选由两路命中，融合只产生一个结果，能沿父节点找到两个原分。开关前后业务输出一致，竞态测试和哨兵文本检查通过 |
| 3 · S1 调试接口 | 在 `quality_adapter.go` 包装现有检索 API 的执行区间，接入合并与最终截断。增加 `POST /quality/probes`、角色和范围校验，限制请求量 | 使用 §1.1 构造数据区分第 6 名被 MMR 淘汰、邻接合并保留、观测截断三种情况。无会话写入、无租户配置更新、无生成调用 |
| 4 · S1 工作台 | 调试页面、有效参数、候选阶段对照、目标证据定位。初期仅开放服务端确定已生效的覆盖项 | 管理员从知识库进入、选文档和问题、调整 K 后再次查询，可解释差异。关闭页面后原检索设置保持不变 |
| 5 · S1 线上接入 | 两套迁移、异步批写与 TTL，补齐快问和工具的执行边界、回答收尾与历史覆盖状态 | 取消、并发、挂起恢复、两次同名工具调用均能正确关联。关闭写库、填满队列和停用采集时问答仍正常。S2B 前不提供跨用户历史查看 |

### 12.3 各阶段验收与退路

**S0　基线**

- 对照 §2.3 复查反馈、评测、文档权限变化，标出可直接复用的模型、路由与迁移。给每个基线快照记录提交号和入口，禁止把分支差异混成检索退化。
- 建立固定输入、可控响应和预期输出三份夹具。先跑 §11.1 的旧行为、排序与权限组，记录 P95、模型调用次数和失败语义。基线本身不稳定的同分排序单列。仅有测试改动，可直接撤销。

**S1　可诊断**

- 先放出同步调试，再单独开启试点的线上摘要和抽样详情。首批支持单库文本、向量、关键词、融合、回表、重排、合并与截断。其他来源必须有阶段状态或明确的未覆盖标识。
- 验收要求所有已录制的最终来源都能回到原始命中或显式外部来源。构造的已知丢弃点应全部定位正确，缺失记录的样本不得报确定原因。满足 §11.2 的延迟、丢失和零额外调用门槛。失败时关闭对应采集级别或调试路由，保留原问答路径。

**S2A　共享执行器与只读路径**

- 依次抽取分组及调度、快问与 `search_api` 适配器、`agent_tool` 适配器、MCP 适配器。每个入口先对照夹具，再独立灰度。单库 `hybrid-search` 继续使用其现有编排。单独评审 RRF 实验覆盖，未接通两条分支就不暴露权重控件。
- 同入口差分必须做到授权范围、实际模型调用次数、非同分候选顺序、最终保留证据和对外语义一致。任何无法解释的差异阻断该入口切换。并发试验与线上请求交错时线上配置不变。回退只切该入口，下个请求生效，已开始的调用不重复执行。

**S2B　反馈与案例**

- 按“本人票态与批量查询 → 分享投影与分诊 → 撤回、清理与审计”拆分。三项联测通过后才开放分享。没有明细的反馈可单独成立。收到待办后能标注症状、诊断、责任人和期望证据。
- 重复提交只形成一条有效票态和一份有效来源。用两租户、两名用户和一名管理员验证普通点踩无私聊内容、撤回后投影立即不可读、晚到写入不复活。证据不全能转人工。关闭新增分享后仍允许撤回和必要清理。

**S3　首个检索闭环**

- 按“题目与版本 → 双方案执行和恢复 → 逐题报告 → 修复登记与复测”拆分。主流程用同一有效查询比较检索，先支持 K、阈值和重排策略。管理员回到原编辑器修改资料，登记真实生效版本，等待索引就绪并重跑。
- 检索类问题以明确的阶段和证据断言验收。涉及必要事实、澄清或引用的案例，必须另外记录人工审阅的回答及结论，未复核时保持 `verifying`。禁止从检索命中推断回答通过。
- 用 §12.4 验收，模拟重启、取消和权限收回，确认 PostgreSQL 与 Lite 均无重复可见结果。关闭实验派发不丢失已提交项，修复回退按 §10.2 由资源所有者执行。

**S4　答案、修复辅助与新渠道**

- S4a 实现只读 `quick_answer`、实际入模与引用核对、盲审与分歧复核。加入“证据正确但断言错误”“有引用但不支撑”“应澄清却直接回答”三个必败夹具。§1.1 这类业务问题要能逐问核验。生成调用不得触发持久消息、记忆更新或工具副作用。
- S4b 先做 FAQ 和 Wiki 差异草稿，再按资源逐项增加条件写、审批和回滚。补足 FAQ、Wiki、图谱和图片来源的可见范围与证据解释。并发编辑后旧草稿必须失效。缺少版本保护的资源只提供跳转。
- S4c 分渠道接入 Embed 和 IM。每个渠道单独测试身份变更、同群不同人、外部消息重投与撤回。对身份不明的输入不开放分享。生成、草稿、写入和渠道入口分别可关，不影响 S3。

**S5　隔离索引**

- 先选一个能完整隔离、可列举并可清理的后端。以同一源文件做两种切分，再加入不同维度的 Embedding 方案。先证明正常业务入口查不到实验资料，再允许发起构建。
- 测试重新切分后同一原文跨块、锚点重复、构建失败、运行取消、进程重启和到期回收。每个实验资源都须有所有者与终态。回退时停止创建，仅清理已确认归属的实验资源，生产索引全程不变。

### 12.4 试点验收脚本

建议从一个愿意维护标准答案的自有文档库开始，准备 40 题作为可操作的起点。可选 12 条已确认失败、12 条原本正确的常见题、8 条无答案或需澄清的题、8 条跨段或相近规则易混题。按事实分组预留约四分之一做最终验收。§1.1 的四种问法整组留在同一侧。数量用于检验流程，不能据此估计全站正确率。

1. **还原问题**　用固定响应让 §1.1 的例外条款被淘汰，提交有分享授权的负反馈。另建一条只有摘要的案例。维护者应能解释前者的去向，明确后者证据不足。
2. **建立标准**　业务维护者圈选原文，补充四种问法、必需条件和不可断言内容。指定检索断言，例如“重排选择后仍含例外条款”。为初始正常样本标出不得退化的关键题。
3. **发现回归**　有意构造一组能找回原文却挤掉另一条关键证据的候选配置。报告必须同时列出改善和新增失败，并阻止该方案通过。再用未生效的参数和中途更新的资料分别验证 `no_effect` 与不可比较提示。
4. **验证修复**　由维护者修订方案，完成评审和真实变更后复测。S3 用人工复核四种回答，S4 用同一组题验证生成与引用。任何一个关键问题仍错或不可判定，案例都不关闭。再次制造退化，验证旧报告保留且案例能重开。
5. **验证退出**　撤回分享并收回测试人员权限，确认历史链接、运行详情和异步任务都不能取回私人数据。关闭各开关，既有快问、Agent、搜索 API 和旧评测仍能工作。

试点复盘要给出可核查的分母。分别统计已分诊案例中具有足够证据定位问题的比例、从提交到首次定位的中位耗时、进入验证的修复中通过必测题的比例、已修复问题在后续有效运行中的再失败次数。另列缺失 trace、资料漂移、权限变化和未标注各占多少。若最大障碍是证据不足，先补采集或标注。若大量问题已正确入模却答错，优先启动 S4a。若问题集中在解析丢失、跨块或向量模型适配，再提前投入 S5。
