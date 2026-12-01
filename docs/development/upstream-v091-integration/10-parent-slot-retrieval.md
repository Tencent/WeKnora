# 父块名额与候选池的统一适配

本地 PR #335，适配上游 #4740/#4402。最初实现只覆盖网页和工具的末端名额；继续补齐原始 HybridSearch、可选 Rerank 及 exact publication fan-out，不另设检索引擎。

## 结果与候选语义

- HybridSearch 的 `parent_slot_aggregation` 默认开启；显式 false 保留逐块名额。缺失 ParentChunkID 的独立记录按自身 ID 保留，不做文本相似性去重；按 KB/文档隔离父块。
- 原始检索与启用 Rerank 的 API 在知识/块状态校验后、primary TopK 截断前选择父块。最佳子块保留原文定位，已解析父块可提供父块正文，匹配子块 ID 保留作追溯。普通 enrichment 仍属于额外上下文，primary 名额不等于上下文行总数。
- 有父块需求的检索使用现有 500 条深度上限，一次计算查询 Embedding 后复用到 store fan-out，不重复调用模型来逐次扩大深度。跨 store 融合后、hydrate 的 500 条预算在文档间轮转；hydrate 后再按实际父块轮转，防止一个长文档/父块占尽候选。
- Pipeline/Agent/Go MCP 在召回时保留可重排子块，模型候选预算也先按父块分散，再送入 Rerank；模型评分之后按最高分子块折叠父块并对父块执行 MMR。避免在 Rerank 模型之前丢掉可能更相关的兄弟块，也避免末端去重时无法补回其他文档。
- keyword/grep 的工具输入和逐块行为保持；工具内显式关闭父块名额，不将精确匹配替换为其他兄弟块。网页知识搜索显式开启父块模式，原有未开启的 QA pipeline 语义保持。
- exact publication 的每文档证明、来源前后复核、owner embedding/caller rerank 租户语义、授权快照、并发/排队/限流/部分失败语义均沿用原链路；只在证明完成后的结果池调整名额。
- 允许负分，enrichment 不将已有负分强行提升为 0；父块分值来自实际最佳匹配。

## 验证与剩余边界

新增用例覆盖 120 个同父块高分命中挤占其他父块、跨文档融合池上限、原始 HybridSearch 默认/显式关闭、待 Rerank 的候选轮转、查询 Embedding 每请求只调用一次、Rerank 有/无模型回退、模型预算前的父块分散与原始索引映射，以及真实 ParadeDB 关键词/向量召回后按父块选 TopK 并保留页码。
本地 searchutil/reranking/chat_pipeline 已通过；新增 service/真实 PG 用例待最新 SHA 的 Linux CI。此前 head 的 PASS 不代替本轮验证。

500 是受控召回窗口，不能宣称窗口外的父块已经搜索到。深度增大带来更多数据库候选读取，必须进行针对性真实问题 A/B 与延迟检查后才可发布检索质量变更；这与完整 300 题多模式评测独立。当前业务 A/B、测试环境部署、生产验收均 **NOT_RUN**。
