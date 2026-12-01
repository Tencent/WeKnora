# 技术债与待办

> 成本数字取自 `knowledge_processing_spans`（六爻项目知识库），最后一次校准：2026-11-30。

## 业界三项 ↔ 我们的 A/B/C/D

| 业界方案 | 解决什么 | 对应项 | 状态 |
|---|---|---|---|
| transform 级缓存（LlamaIndex IngestionPipeline） | 改参数时不重算未变的 transform | **B. 解析产物缓存** | ✅ 已实现，但只覆盖「解析」一个 transform |
| docstore + upserts（LlamaIndex `docstore_strategy='upserts'`） | 文件没变完全不碰；变了只改差异节点 | **D. 文档级增量**（本文档新增） | 📋 未实现 |
| 索引版本化 / 别名切换（ES alias、Milvus alias） | 重建期间旧索引持续可用、原子切换 | **C. 索引版本化** | 📋 未实现 |
| （操作前置，不属于业界方案） | 避免重切触发数万级 LLM 任务 | **A. 关富化 + 分批试切** | ✅ 已执行（3 篇 xlsx + dev 召回烟测） |

边界：A 管「怎么安全地重切」，B/C/D 管「怎么少算 / 不停机」，四者不重叠。

## 实测成本构成（决定优先级用）

2026-11-27 那批 67 个文档，按阶段汇总（各任务 `duration_ms` 求和，非墙钟）：

| 阶段 | 任务数 | 累计耗时 |
|---|---:|---:|
| `postprocess.graph.chunk` | 5,257 | 2,662 min（44.4 h） |
| `postprocess.wiki.*`（page/extract/classify/summary） | ~1,800 | ~1,036 min（17.3 h） |
| `multimodal.image` | 392 | 398 min |
| `postprocess.question.batch` | 288 | 149 min |
| `knowledge_processing`（主链） | 67 | 58 min |
| `docreader` | 67 | 3.0 min |
| `embedding` | 67 | 1.3 min |

**三个结论**：

1. **解析和嵌入不是瓶颈**。全库 235 次 docreader 调用合计约 4 分钟（p50 < 0.1 s，最慢 130.6 s 是 48 MB 的 xlsx）；embedding 单批 133 个文档合计 4.2 分钟。B 项省掉的正是这 4 分钟。
2. **瓶颈是富化（graph / wiki / question / multimodal），合计占 95% 以上**。其中 graph 与 wiki 是数量级最大的两项。
3. 六爻库当前 `wiki_enabled=true`、`wiki_config.auto_generate=true`、`question_generation_config.enabled=true`，且 **wiki 没有 per-document override**，只能在 KB 级关闭。**只关 graph 等于只关了一半**。

## A. 试切与召回实测（2026-11-30 / 12-01）

### 1. 解析缓存（生产库，3 篇 xlsx）

| 轮次 | child | H_活动优化 | D_大道拓展 | Q_七日活动 | 缓存命中 |
|---|---:|---:|---:|---:|---:|
| 1 | 384 | 41 | 34 | 61 | 0/3（冷启动，落缓存） |
| 2 | 512 | 21 | 18 | 60 | 3/3 |
| 3 | 384（恢复） | 41 | 34 | 61 | 3/3 |

- DocReader 调用：第 1 轮 3 次（18:36:49），第 2/3 轮 **0 次**。
- 指纹三轮不变（`81d34f2b…` / `1b9c3cce…` / `11238030…`）。
- 结论：B 项端到端成立；改 `child_chunk_size` 不触发重解析。

### 2. 块数变化（child 384 → 512）

| 环境 | 文档 | 384 | 512 | 变化 |
|---|---|---:|---:|---:|
| 生产 | H_活动优化1.0 | 41 | 21 | -49% |
| 生产 | D_大道拓展 | 34 | 18 | -47% |
| 生产 | Q_七日活动 | 61 | 60 | -2% |
| dev | X_仙盟系统 | 40 | 30 | -25% |
| dev | X_仙葫联动 | 40 | 32 | -20% |
| dev | D_大道争锋 | 42 | 32 | -24% |

`Q_七日活动` 几乎不变：该文档被表格行边界切死（平均 269 字符、最大 296）。**xlsx 为主的库，chunk 参数不是稳定杠杆。**

### 3. 召回烟测（dev 库，6 条问题 × 3 篇文档）

| 配置 | Recall@1 | Recall@3 | Recall@5 | Recall@10 | MRR |
|---|---:|---:|---:|---:|---:|
| child=384 | 0.33 | 0.33 | 0.33 | 0.33 | 0.333 |
| child=512 | 0.33 | 0.33 | 0.33 | 0.33 | 0.333 |

- 问题集：从文档块生成的自然语言问题，GT = 文档 ID；按首个命中块的名次计算。
- 结论：**在本样本上没有差异**。4 条未命中的查询全部被「战斗总表」「诸天衍道」等大文档挤掉，与块大小无关。
- 边界：仅 6 条查询、3 篇文档；dev 容器里 anydoc reader 不可用，两臂统一用 `builtin`，与生产的 anydoc 解析结果不同；`Z_宗门2.0` 重切报 `'.webp'` 未纳入。**这不是基准测试，只作方向判断。**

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

不可用窗口不取决于解析：解析与嵌入合计分钟级，**取决于富化开关**。graph + wiki + question + multimodal 全开时，按 2026-11-27 的实测数据线性推算，230 个文档是数十小时量级；全部关闭时只剩主链，分钟级。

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
- 真正的重切成本在富化（graph/wiki），不在索引切换本身；先把富化开关和重切流程做对，收益远大于上版本化

### 触发条件

满足任一条再启动：
- 出现在线服务时段内必须重切的场景（改 embedding 模型、改切块参数）
- 单次重切不可用窗口 > 30 分钟且影响业务
- 需要 AB 测试两套切块参数并行对比

**实测补充（dev，2026-12-01）**：`Z_中秋国庆运营活动` 在 512 重切时于 embedding 阶段失败，旧块已被 `processChunks` 删空，最终 `parse_status=failed`、子块=0。**失败的重切会把文档打成完全不可检索，不只是"切换窗口内不可用"**——这比原判断更严重，方案 1/2 的价值应上调。

---

## D. docstore + upserts：文档级增量

**优先级**：低（必须排在 C 之后；当前无高频同步场景）

### 问题

文件内容一变就是全删全建，没有「只改差异节点」的能力。现状证据：

- 查重只到「是不是同一份文件」：同租户 + 同 KB + 同 type + 同 file_type + 同 `file_hash` → 返回 `DuplicateFileError` + 已有文档（`repository/knowledge.go:433-464`、`knowledge_create.go:98-135`）。
- 同 hash 替换是 no-op（`knowledge_replace.go:115`）。
- hash 一变 → reparse → `processChunks` 删 chunk 行（`knowledge_process.go:627`）、删向量（`:651`）、删图（`:661`），再全量重建。
- `chunks.content_hash` 列已存在，但只服务 FAQ 块同步（`repository/chunk.go:1249` `diffFAQChunkIDsByContentHash`），文档管线不读。

### 目标

`doc_id` + 节点 `content_hash`：未变节点保留（向量不重算），变更节点 upsert，消失节点删除。

### 方案

1. 切块后按 `sha256(normalized_content)` 算每个 chunk 的 `content_hash`。
2. 与旧 chunk 比对：相同 → 保留行与向量；新增/修改 → 写入；旧有新无 → 删除。
3. 全部成功后单事务切「当前版本」。
4. 失败时保留旧版本，新块由版本过滤屏蔽。

### 为什么必须先做 C

没有版本字段时，「边删边改」一旦中途失败无法回滚，破坏性大于全量重建。D 的收益只在「同一文档反复变更」时成立，而这类场景恰恰不能接受半成品状态。

### 触发条件

满足任一条再启动：

- 同一文档每周被同步/替换 > 1 次
- 单文档 > 100 MB 且每次只改少量行
- 数据源（飞书 / 钉钉 / Seafile）日更，且有成本压力

### 验证方法

改一个 sheet 的 10 行 → 重切：未变 chunk 的 id 不变、embedding 调用数 ≈ 变更 chunk 数、检索结果无回退。

---

## 已识别的其他设计债

| 项 | 现状 | 建议 |
|---|---|---|
| 重切成本被富化主导 | graph + wiki + question + multimodal 合计占 95% 以上；解析 + 嵌入 < 5%（见「实测成本构成」） | 重切前：KB 级关 wiki、批次级关 graph/question/multimodal；**只关 graph 等于没关** |
| 抽图任务按 chunk 粒度爆炸 | `chunk_size=512` + 233 个大文档 = 82,911 个 LLM 任务，实测 2 任务/分钟 | 减少任务数而非加并发：`chunk_size` 调大或对抽图做 chunk 采样。**不要动 `WEKNORA_MODEL_MAX_CONCURRENCY`**（前台问答共用） |
| `WEKNORA_MODEL_MAX_CONCURRENCY=3` 是全局瓶颈 | 前台问答与后台抽图抢同一个上限 | 若要隔离，需要拆成两个模型调用池（改代码） |
| 解析产物不落盘 | 改切块参数需重新调用 DocReader（实测全库约 4 分钟，非瓶颈） | 已由 B 项解决（见下） |
| 5 个 failed + 4 个 draft 文档 | 历史遗留，不影响检索 | 按需清理 |

---

## 已完成：B. 解析产物缓存

**目标**：reparse 时若原文件未变，跳过解析，直接对已存文本重新切块。**实测修正**：它省掉的是 DocReader 调用（全库合计约 4 分钟），**不改变 embedding 与富化（graph/wiki/question）成本**——后者才是重切耗时的大头。

**实现**（迁移 `versioned/000139`、`sqlite/000055`）：

- `knowledges` 新增 `parse_cache_path` + `parse_cache_fingerprint`。
- 指纹 = `sha256(v1|file_hash|file_type|parser_engine|排序后的 overrides)`；**不含切块参数**——改切块必须命中缓存，这是本功能的意义。
- `convert()` 在解析前比对指纹：命中则从对象存储读回 gzip JSON（含 `ImageRefs.ImageData`）并补发 DocReader `endStage(cached=true)`，跳过 DocReader。
- 解析成功后落盘并写两列；写库失败会删除刚写入的对象，旧缓存对象在新对象落库后才删。
- 仅对**文件模式、有 `file_hash`、非音频/非图片**的文档生效（音频走 ASR，图片走 VLM）。
- 删除知识、`cleanupKnowledgeResources`（换文件/手工重建）时一并删除缓存对象并清空两列；**原地 reparse 不经过该清理，缓存保留**。

**已知边界**：同一文件跨 KB 各存一份独立对象（删除互不影响）；引擎升级不会自动失效，需要时把 `knowledgeParseCacheVersion` 从 `v1` 抬到 `v2`。
