# 技术债与待办

## C. 索引版本化：让重建期间对用户无感

**优先级**：中（等出现"7×24 强可用"需求时再做）

### 问题

`reparseKnowledge`（`internal/application/service/knowledge_process.go:3154`）已经做了一个优化（上游 issue #5002）：in-place reparse **不删旧块**，注释原文 "the previous content stays searchable until processChunks swaps it out"。

**但这个优化被自己抵消了**——同一函数里紧接着：

```go
if !tasksDequeued && hasPreviousIndexedContent(existing) {
    existing.ParseStatus = types.ParseStatusPending   // ← 这里
}
```

而 agent 检索固定过滤 `parse_status=completed`（`agent_service.go:1860`），`pending` 期间旧索引**照样搜不到**。结果是"旧数据留着、用户用不上"。

真正的缺陷不是"先毁后建"，而是**状态字段承担了两件事**：对外表示"这个文档有没有可检索内容"，对内表示"本次处理走到哪一步"。两者在 reparse 期间必然冲突。

233 个文档的六爻库全量重切，实测不可用窗口 30–60 分钟（大头是 183 个 xlsx / 910MB 的解析）。

### 目标

reparse 期间旧索引持续可检索，新索引建好后原子切换。

### 两个方案（选一）

**方案 1（小改，推荐先试）**：拆状态字段

- 新增 `indexing_status`（内部流程：pending/processing/completed/failed）
- `parse_status` 只表示"是否有可用索引"，reparse 期间**保持 completed**
- 检索继续看 `parse_status`，不需要改检索链路
- 风险：`parse_status` 的语义变窄，需要审计所有读写点，避免新逻辑依赖旧语义

**方案 2（彻底，成本高）**：索引版本化

1. `chunks` 加 `index_version`（int，默认 1）
2. `knowledges` 加 `current_index_version`
3. reparse 写 `version = current + 1` 的新块，旧块不动
4. 全部完成后单事务切 `current_index_version`
5. 检索链路所有 chunk 查询追加 `AND index_version = <当前版本>`
6. 异步清理旧版本块（保留 N 小时便于回滚）

方案 2 能同时支持"AB 两套切块参数并行对比"，方案 1 不能。但方案 2 横跨迁移、仓储层、检索链路、编排层，影响面大。

### 涉及文件（待确认）

| 文件 | 改动 |
|---|---|
| `migrations/versioned/` | 新增迁移：`chunks.index_version`、`knowledges.current_index_version` |
| `internal/application/repository/chunk.go` | 所有查询加版本过滤；删除逻辑改为按版本 |
| `internal/application/service/knowledge_service.go` | reparse 流程改为写新版本 + 切指针 |
| 检索链路（`internal/application/service/retriever*` / agent tools） | 统一带 `index_version` 条件 |
| `internal/application/service/knowledge_batch_reparse.go` | 批量重切的编排 |

### 验证方法

1. 单文档重切过程中，用同一 query 检索，应持续返回旧版本内容
2. 切换瞬间（毫秒级）后，返回新版本内容，旧块在清理前仍可回滚
3. 异常中断（重切进程被杀）时，旧版本仍完整可用，新版本块残留但被版本过滤屏蔽

### 为什么现在不做

- 当前不是 7×24 强可用场景，几分钟不可用可接受
- 改动横跨迁移、仓储层、检索链路、编排层，影响面大（Gate 触发 A+B+C）
- 先做 A（参数验证）和 B（解析缓存）能解决 90% 的实际痛点

### 触发条件

满足任一条再启动：
- 出现在线服务时段内必须重切的场景（改 embedding 模型、改切块参数）
- 单次重切不可用窗口 > 30 分钟且影响业务
- 需要 AB 测试两套切块参数并行对比

---

## [功能] MCP 问答质量分析与进化面板（平台通用）

**状态**：评估中（先做失败样本分层定位，再决定是否实现在线补全）
**创建**：2026-12-02
**决策**：平台通用能力，独立菜单 + 独立页面承载，不隶属某个项目或现有页面。

### 背景

Agent 通过 WeKnora MCP `ask` 获取知识库答案时，返回信息可能不完整，表现为同一类问题的答案质量不稳定。目标不是简单“再问一次模型”，而是把一次问答拆成可回放的链路：Agent 实际收到什么、服务端返回什么、模型看到了什么、检索召回了什么、原文是否存在。只有定位到缺口首次出现的环节，补全才不会修错层、不会白增延迟。

### 现状 / 锚点

| 事实 | 锚点 |
|---|---|
| MCP `ask` 入口与结果组装 | `internal/mcpserver/tools_ask.go:129`、`:176-204` |
| 结构化结果含 `references`；纯文本 Sources 只列标题/文档 ID/图片，不含引用正文 | `internal/mcpserver/tools_ask.go:183-203` |
| 引用 `excerpt` 截断 300 runes，仅影响引用摘要，不等于答案正文被截断 | `internal/mcpserver/tools_ask.go:530`、`:553` |
| user/assistant 消息共用 `request_id`，MCP 通道为 `channel="mcp"` | `internal/mcpserver/tools_ask.go:308-327` |
| 消息已有 `knowledge_references`、`rendered_content`、`agent_duration_ms`、`usage` | `internal/types/message.go:473` |
| 已有评估能力，但仅 API（Admin 创建 / Viewer 查询），无独立页面 | `internal/router/routes_infra.go:91-99`、`website-docs/03-features/15-evaluation.md` |
| 已有 Langfuse 链路追踪，可复用 trace 详情，不重复造 span 存储 | `internal/tracing/langfuse/`、`website-docs/03-features/16-observability.md` |

### 方案（分阶段，先观测后补全）

**Phase 0：真实漏答分层定位（先做，不改代码）**

- 选 10–20 条 `channel="mcp"` 的真实问答：优先条件词未覆盖、同 session 连续追问、引用少于 2 条、同题不同 session 答案差异大；同时保留 3–5 条答得好的对照。
- 每条按 A–E 五层取证：A Agent 实际收到内容 → B 服务端 assistant 消息与 references → C `rendered_content`（模型输入）→ D 同参数重放检索的 top-k → E 原文 chunk。
- 记录“缺口首次出现层”：`client | mcp_response | model_input | retrieval | source | none`。
- 产出：缺口分布 + 3 条可复现样本；若同一层重复出现，再进入对应修复。

**Phase 1：PG 事件存储（只存分析所需，异步写）**

- 以 `ask_event` 为主表，关联现有 message，不复制整份知识库；只存回放必需字段。
- 建议字段（草案，落地时按现有 schema 收敛）：
  - `ask_event`：event_id、request_id、tenant_id、endpoint_id、session_id、user_message_id、assistant_message_id、agent_id、model_id、strategy_version、first_gap_stage、duration_ms、token_usage、trace_id、created_at。
  - `ask_event_source`：event_id、chunk_id、knowledge_id、rank、score、in_prompt、cited、source_snapshot_hash。
  - `ask_eval_case`：question、expected_points、source_chunk_ids、dataset_version、enabled。
  - `ask_eval_run`：case_id、strategy_version、result、metrics、created_at。
- 写路径必须异步、失败不影响 ask；正文/片段是否落库按权限与保留期决定，默认只存引用与哈希，详细原文回查 message/knowledge。
- 仓库存在 `migrations/versioned`（PostgreSQL）、`migrations/mysql`、`migrations/sqlite` 三套迁移；不要写 PG-only SQL，按项目支持的方言补齐。

**Phase 2：独立“问答质量”菜单页**

- 平台级入口（非某项目），建议路由 `/platform/answer-quality`，权限沿用现有 RBAC：Viewer 只读、Admin 管理样本/策略。
- 页面三块：
  1. 事件列表：按时间、endpoint、agent、知识库、`first_gap_stage`、是否补答筛选。
  2. 单条详情：A–E 五层链路 + 每层证据 + 跳转 message / Langfuse trace。
  3. 样本与对比：固定样本集上比较策略版本的覆盖率、无依据新增率、P95；支持标记“已确认漏答/误报”。
- 不在页面里直接改线上 prompt；策略变更走版本 + 回放验证。

**Phase 3：离线评估闭环**

- 复用现有 evaluation 的指标体系（Precision/Recall/NDCG/MRR/MAP/BLEU/ROUGE）做检索/生成对照；新增 MCP 交付层检查：Agent 实际收到的文本是否包含必答要点与来源。
- 每个策略版本固定同一批样本、同一资料版本，单变量对比；对照组必须保留。
- 结论只有三种：上线、回滚、继续观察；不允许“感觉更好”上线。

**Phase 4：在线补全（Gated，最后做）**

- 仅当 Phase 0/3 证明缺口在 retrieval 或 model_input，且修客户端/prompt 无法解决时才做。
- 形态：有明确缺口才触发一次补检索/补答；设耗时预算；新增结论必须可指回原文；超时返回已证实部分并标注未解决项。
- 必须有 feature flag、按 tenant/endpoint 灰度、可一键关闭；对比“补全增加耗时”与“减少追问带来的总耗时”。

### 指标

- 必答要点覆盖率（人工标注的 `expected_points` 被答案覆盖比例）
- 无依据新增率（答案中无法指回原文的结论占比，抽样人工复核）
- Agent 端到端 P95（含因漏答产生的追问时间）
- 同 session 追问率
- 引用命中率（引用 chunk 是否真的包含对应要点）
- 单次 ask token/LLM 调用成本

### 验收

- [ ] 任取一条真实样本，能在同一详情页从 Agent 收到内容追溯到原文 chunk。
- [ ] 至少能自动标出 `mcp_response / model_input / retrieval` 三类缺口；`client / source` 可人工标记。
- [ ] 同一批样本用两个策略版本回放，指标可对比且结论可复现。
- [ ] ask 主链路无额外同步写；分析写入失败不影响问答。
- [ ] 租户隔离、保留期删除、Viewer/Admin 权限均有测试。
- [ ] 对照样本不退化；退化时策略不得上线。

### 待拍板

1. 事件表存“引用摘要 + 哈希”还是允许存问答正文？取决于隐私/保留期要求。
2. 页面入口放平台设置左侧导航，还是独立一级菜单？用户已定“独立菜单 + 页面”，具体挂载层级待定。
3. 现有 evaluation 任务是否直接扩展为 MCP 样本回放，还是新建轻量回放器？
4. `expected_points` 由谁标注、如何评审（运营/产品/领域专家）？
5. 在线补全是否允许第二次 LLM 调用；若允许，单次预算上限是多少？

### 架构质疑 Gate 结论

- 设计意图：MCP ask 应返回“完整、可追溯、与请求范围一致”的答案；当前双形态（结构化/纯文本）与截断策略可能造成消费差异，需先证实。
- 设计债：MCP 结果双形态不一致、客户端消费方式未观测；在补全前先修观测与契约，否则补全可能掩盖真实缺口。
- 结论：**继续 Phase 0/1（观测与样本定位）；Phase 4 在线补全延后**，待样本证明缺口层后再立项。

---

## 已识别的其他设计债

| 项 | 现状 | 建议 |
|---|---|---|
| 抽图任务按 chunk 粒度爆炸 | `chunk_size=512` + 233 个大文档 = 82,911 个 LLM 任务，实测 2 任务/分钟 | 减少任务数而非加并发：`chunk_size` 调大或对抽图做 chunk 采样。**不要动 `WEKNORA_MODEL_MAX_CONCURRENCY`**（前台问答共用） |
| `WEKNORA_MODEL_MAX_CONCURRENCY=3` 是全局瓶颈 | 前台问答与后台抽图抢同一个上限 | 若要隔离，需要拆成两个模型调用池（改代码） |
| 解析产物不落盘 | 改任何切块参数都要重新解析原文件（183 个 xlsx / 910MB） | 已由 B 项解决（见下） |
| 5 个 failed + 4 个 draft 文档 | 历史遗留，不影响检索 | 按需清理 |

---

## 已完成：B. 解析产物缓存

**目标**：reparse 时若原文件未变，跳过解析，直接对已存文本重新切块。把全量重切从 30–60 分钟降到 5 分钟。

**实现**（迁移 `versioned/000139`、`sqlite/000055`）：

- `knowledges` 新增 `parse_cache_path` + `parse_cache_fingerprint`。
- 指纹 = `sha256(v1|file_hash|file_type|parser_engine|排序后的 overrides)`；**不含切块参数**——改切块必须命中缓存，这是本功能的意义。
- `convert()` 在解析前比对指纹：命中则从对象存储读回 gzip JSON（含 `ImageRefs.ImageData`）并补发 DocReader `endStage(cached=true)`，跳过 DocReader。
- 解析成功后落盘并写两列；写库失败会删除刚写入的对象，旧缓存对象在新对象落库后才删。
- 仅对**文件模式、有 `file_hash`、非音频/非图片**的文档生效（音频走 ASR，图片走 VLM）。
- 删除知识、`cleanupKnowledgeResources`（换文件/手工重建）时一并删除缓存对象并清空两列；**原地 reparse 不经过该清理，缓存保留**。

**已知边界**：同一文件跨 KB 各存一份独立对象（删除互不影响）；引擎升级不会自动失效，需要时把 `knowledgeParseCacheVersion` 从 `v1` 抬到 `v2`。
