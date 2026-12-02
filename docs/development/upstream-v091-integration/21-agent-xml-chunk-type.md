# Agent 文本结果保留 Chunk 类型

最新状态：#348 已合入 main `331e9fb36a63e80980df24684acca1ad7df45a00`，最终 **11 PASS/3 SKIPPED**，包含完整后端/MCP、原始格式回读与实际 PostgreSQL/race 相关回归；见 `evidence/pr-348-acceptance.json`。下方本地 Windows 链接 FAIL 保留，不能据此宣称 Windows 测试通过。真实客户端/业务及生产验收仍 NOT_RUN。

基线 main `82a778c619bb5dee4fd3063935934dc2929a0bef`，适配上游 #4402 / `2fac6381f7e086a204e7cc66257336535049fa2f`，使用截至 v0.9.1 的最终格式及原回归用例。

此前 #335 已保留结构化 Agent 结果和独立 Personal MCP DTO 的 `chunk_type`。但 `SearchKnowledgeTool.formatOutput` 给模型的 XML 文本仍缺该属性，模型无法从结构化旁路自动获得类型。本批在同一输出标签增加经过 `xmlEscape` 的 `chunk_type`，不改变工具名、请求或授权范围。

直接复用上游最终 `TestFormatOutputPreservesChunkType`，覆盖 text、summary、OCR、caption、vector、空类型以及包含引号/尖括号/与号的自定义类型，通过 XML 解析回读验证类型不丢失和属性转义。该用例同时检查原结构化字段；不重复实现既有 Personal 来源定位逻辑。

本地 Windows 选择测试 **FAIL（build/link）**：旧 MinGW 缺少 `-lrstrtmgr`，没有执行断言，不能算 PASS。CI **NOT_RUN**；真实模型消费、网页、Codex及生产验收 **NOT_RUN**。本批无迁移、不触发重新索引或模型调用。与完整检索质量 A/B 分别记录，未宣称完成整个 #3675/#3687 检索专项。
