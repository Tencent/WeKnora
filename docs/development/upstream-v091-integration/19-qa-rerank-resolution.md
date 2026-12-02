# KnowledgeQA 默认 Rerank 模型接入

最新状态：#346 已合入 main `824320ba95e30e87c44255a71e09ba06b882568d`，最终 **14 PASS/3 SKIPPED**，含真实 PostgreSQL/父块/race 与完整后端、模型默认及浏览器相关检查，凭据见 `evidence/pr-346-acceptance.json`。下文的 CI 未完成/夹具失败是开发过程记录，Windows 链接失败未冒充通过；真实业务 A/B、部署及生产验收仍 NOT_RUN。

源码基线为 main `82a778c619bb5dee4fd3063935934dc2929a0bef`。上游 #5259，commit `dd09f4f03ecf97b2bbe8441bdf20f8ae164ac9e8`，以及 v0.9.1 最终 `session_knowledge_qa.go`、`session_qa_helpers.go`、`session_qa_rerank_model_test.go` 已核查。

## 缺陷和适配

本地 `session_qa_helpers.go` 已有 `resolveRerankModelID`，优先级为显式 Agent、空间 RetrievalConfig、企业模型策略、当前租户可用模型。它原来仅由 AgentQA 使用。普通 KnowledgeQA 在 `applyAgentOverridesToChatManage` 后没有补齐空模型 ID；未显式配置 Agent 模型时，`PluginRerank.OnEvent` 会报告 `empty_model_id` 并跳过重排。已有解析函数和其单元测试不代表真实调用链已接通。

本批为 **ADAPT**：复用现有优先级，先解析 Agent/空间/企业默认，只有都未配置时才列出当前调用租户的模型，选择 active Rerank。纯聊天不查 Rerank 目录；目录失败仍可无重排运行，沿用现有阶段诊断。不增加模型推理、预热调用或自动请求重试。Embedding 仍按各知识库所属租户解析；未改变 Rerank 阶段的模型可用性检查、exact 来源证明或防重复计费机制。

不直接复制上游仅空间/首个模型的默认逻辑。未新增 API、迁移或配置项，不要求普通用户重新配置模型。

## 验证和发布边界

- 新用例验证 Agent、空间、企业、active legacy 优先级、无可用模型、目录失败及调用租户。
- 新用例通过真实 `KnowledgeQA` 初始化及 EventManager 分发观察到达 `CHUNK_RERANK` 的模型；纯聊天不列目录。仅测解析函数无法发现原调用缺口。
- 现有父块专项工作流增加本批路径和测试选择，同时运行真实 ParadeDB、父块及权限相关 race 回归。CI 尚未完成，保持 **NOT_RUN**，不得用其他 head 的结果代替。
- 本地 Windows service 测试 **FAIL（build/link）**：旧 MinGW 缺少 `-lrstrtmgr`，未执行测试断言。Linux 首轮真实事件分发用例 **FAIL**：测试 fixture 未初始化 Conversation 配置，已补齐；旧运行 `46805155915` 保留，修正后必须以新 head 的实际 CI 为准。没有访问不可用测试机，未追加远端负载。
- 真实业务问答排序 A/B、测试环境部署、网页/Codex及生产验收均 **NOT_RUN**。检索质量发布仍须针对性真实 A/B；完整 300 题不作为其他独立修复的统一门槛。
