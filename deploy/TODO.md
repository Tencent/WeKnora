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

## 已识别的其他设计债

| 项 | 现状 | 建议 |
|---|---|---|
| 抽图任务按 chunk 粒度爆炸 | `chunk_size=512` + 233 个大文档 = 82,911 个 LLM 任务，实测 2 任务/分钟 | 减少任务数而非加并发：`chunk_size` 调大或对抽图做 chunk 采样。**不要动 `WEKNORA_MODEL_MAX_CONCURRENCY`**（前台问答共用） |
| `WEKNORA_MODEL_MAX_CONCURRENCY=3` 是全局瓶颈 | 前台问答与后台抽图抢同一个上限 | 若要隔离，需要拆成两个模型调用池（改代码） |
| 解析产物不落盘 | 改任何切块参数都要重新解析原文件（183 个 xlsx / 910MB） | 见下方 B 项，已排期 |
| 5 个 failed + 4 个 draft 文档 | 历史遗留，不影响检索 | 按需清理 |

---

## 正在进行：B. 解析产物缓存

**目标**：reparse 时若原文件未变，跳过解析，直接对已存文本重新切块。把全量重切从 30–60 分钟降到 5 分钟。

**方案**：`knowledges` 记录解析产物路径 + 解析指纹；reparse 前比对 `file_hash` + 指纹，命中则跳过 parser。

详见 git 提交说明。
