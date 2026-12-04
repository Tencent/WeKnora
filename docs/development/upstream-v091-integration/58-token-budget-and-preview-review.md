# 显式 token 预算与预览估值复核

当前状态更正：下文为 `139f04e5` 的历史失败/设计快照，八项原始 FAIL 证据继续保留。后续 #387 已按同一契约完成保真适配并合入；实现见 [64](64-token-budget-fidelity-adaptation.md)，实际合入及 CI 见 [67](67-retrieval-provider-semantic-batch.md)。这不代表真实模型 tokenizer、部署、企业数据及成本 A/B 已验收；这些仍为 NOT_RUN。

重新完整生成台账并冻结 main `139f04e5ef832df49c602e6558bc30251da3f7d9`。全表 **63 REVIEWED、0 STALE、1179 PENDING**；原 853 项已复核 60 项、剩余 **793**，另 3 项祖先人工复核未重复抵扣。11 项共享文件变化已检查实际 `3d14cd4d → 139f04e5` 差异后重验：围栏、零重叠、上传默认值、JSONL 准入/完整语料、原模型 governor。指标公式、源坐标映射和 protected-span 排序未被这些修改改写。

## #5181：ADAPT，尚未实现

上游 `26723dca3ba555c2baaed83e6e8276664b8fa395`，检查最终 budget.go（147 行）、token_budget_test.go（381 行）、splitter.go、strategy.go，以及唯一后续 budget.go 修复 #5444。原生已有近似收缩 ChunkSize，但不保证所有直接/protected/父子/上下文路径满足新契约；旧 SplitText 注释也明确只处理 size/overlap/separators。

提取最终上游八项仅使用已有公共 API 的回归，在冻结 `a52bfbd1` 的实际 chunker 包运行，**八项顶层行为测试全部 FAIL**，不是编译或环境失败；相关分块/预览文件至 `139f04e5` 无差异。测试源码及 SHA256 见 `verification/token-budget-a52-probe.go.txt`，原始判定见 `evidence/token-budget-a52-probe-receipt.json`。临时文件只放入自有隔离 worktree，核验内容后移除，没有提交失败测试到生产包。这是新上游契约尚未满足，不是已发生的生产故障或真实业务质量 A/B。

不能直接复用最终实现：

- enforceChunkBudget 在上下文/表头挤满预算时会丢弃它们；合成前缀即使能容纳，也仅附到第一个输出片段。源位置正确不能证明后续片段保留字段和行身份。
- splitOversizeUnits 强制切开 protected units。XLSX row-aware、PRESERVE_PARSER_CHUNKS 必须继续走原生保留路径，不能普通字符切开后宣称结构完整。
- 语言比例和安全系数只是近似字符预算；上游也要求在模型边界验证真实 tokenizer。
- 本地最终向量文本经过 buildKnowledgeIndexContent，额外增加文档标题及换行，超出上游仅检查 Chunk.EmbeddingContent 的范围。

适配验收须覆盖所有入口、原文重建/源范围、每片行身份/列名、前导零/日期/百分比、标题/章节/表头总开销，以及无法容纳必需上下文时的明确失败诊断。不能默默丢上下文换取预算断言通过；不全库重解析。候选实现、真实模型与业务验收 **NOT_IMPLEMENTED / NOT_RUN**。

## #5444：ADAPT，HTTP 验证尚未执行

上游 `3ff8f28edd9a6022f1a4aa1632354cb5b3fd6cd3`。读取最终 handler、37 行 HTTP 回归、预算语言 helper、原生 tokens.go 舍入，以及 frontend types/chunker.ts 与 KBChunkingDebug.vue 的字段消费。

原生预览按检测语言估算，配置预算按首个语言提示或 mixed。最终上游在 token_limit 非零时改变现有 size_tokens_approx 的基准，其 345 个中文字符用例预期 mixed=115、English hint=86；这是配置估值，不代表真实中文模型输入消耗这些 token。

企业适配应兼容检测估值，明确配置预算估值及完整 embedding 上下文开销，提示语言/文档不一致，实际 tokenizer 另验；不能静默改变已有字段语义或把小数字作为模型上限保证。HTTP 行为、实现与业务验收 **NOT_RUN / NOT_IMPLEMENTED**。

## 其他交付状态

#381 最终 head 全部 15 项 CI SUCCESS 后合入 `139f04e5`，真实隔离 Redis before/after、评测和 limiter race PASS，凭据 `evidence/pr-381-acceptance.json`。这只恢复原 governor 入口，不等于费用硬预算、全 provider 限流或任务/逐题持久化。

固定 `d9b39b9e` 构建 SUCCESS，不含后来 #378/#379/#381，没有部署。测试机 03:18 只读采样仍有恢复实例及显著 I/O 等待，见 [55](55-test-host-readonly-resource-followup.md)，未修改 MySQL/备份/服务。统一部署、真实企业业务 A/B、网页/Codex/MCP 业务验收和生产发布/验收均 **NOT_RUN**。
