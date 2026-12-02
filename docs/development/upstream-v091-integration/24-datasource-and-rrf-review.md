# Confluence 与 RRF 最终实现复核

本批从 main `b7fe1019fd9a71e3f9449dbc4a7d99e478ca3ab5` 继续核查，并在合入已验证 #346/#348/#347 后对照 `9652a3602b230da1391d8356a1e63129a99f3329` 刷新。逐项检查 v0.9.1 最终实现、实际调用及测试，与前批合计 41 项语义复核，0 项 STALE；原 853 项中仍有 812 项待复核。祖先/patch-id 的 389 项没有因此自动算作语义完成。

| 上游 PR / commit | 当前实现与决策 | 依赖、风险、验证方法及交付 |
|---|---|---|
| #4795 / `8bb2a3680` | **MERGE**：当前 Confluence markdownItem 使用默认转换，缺表格保护；上游最终 tokenizer + NormalizeHTMLTables 可直接复用，最终两个新增源码/测试文件无后继差异 | 候选 #349 已开发，本地完整包 PASS（3.263s），包括 Server/Cloud 实际流式入口、字段/来源/checkpoint；不覆盖本地私有图片预处理。CI/真实页面/生产未完成；历史失真 Markdown 必须定向抓取原始页，不能仅重新分块或空间全量重建。未算入 main 已有能力 |
| #4549 / `0c3c7c5cc` | **ADAPT**：本地仅 Server 用户密码和 Cloud API token，不等价于 Server/DC PAT。上游 PAT 可无 username，API 与私有图片共用 authenticate，选择器 cache key 加入认证模式，表单按模式切换必填 | 已检查最终 PAT 196 行测试的 Basic/Cloud/PAT、缓存隔离、同域重定向，以及后端和前端字段差异。本地独有 builtin systemAccount、系统凭据保密和来源权限必须保留，不得整份覆盖 types/client；尚未开发/运行 PAT 用例，NOT_RUN |
| #4953 / `0551dd79c` | **ADAPT**：本地有页面和私有图片，不含独立附件镜像。上游默认关闭 sync_attachments、20MiB 有界 PDF/Office 下载，子项独立版本、owner、完整列表和删除基线；须连同 RetryOnFailure 的服务层确认协议适配 | 已读完整 321 行附件实现、397 行测试、cursor/connector 接线及 service/FetchedItem/75 行确认测试。上游最终附件文件与本提交相同。测试涵盖页版本不变的附件更新、未完成列表不误删、全量中断不重放已确认子项、取消、HTML 登录页、大小、重定向、类型变化和失败删除。现有本地 ingest/drain/来源 fence 与上游不同，不能只复制 attachments.go；继承父页撤权、Office/IRM 和未接收不 checkpoint 均待实现/验证，NOT_RUN |
| #4869 / `cfdfe9b82` | **MERGE**：当前融合比较器同分返回 0，map/输入顺序影响名次。最终修复按 ChunkID 打破同分；bestRanks、单路去重、RRF 共用 | 候选 #350：同用例旧实现 FAIL，修复后真实 fusion 文件全部回归 PASS；原始未配置 -lssp 的构建失败不计算法结果。仅受控数值/顺序验证，真实业务 A/B/生产 NOT_RUN；没有调权或换模型，未算入 main 已有能力 |
| #4300 / `a77d83fe0` | **PARTIAL**：main 后端已读 RRF K/weights，前端仍缺三字段；修改其他项的 PUT 会遗漏 RRF 设置 | 候选 #351 已与 #4722 最终保存链一起开发并验证核心控件/字段保留，尚未合入；保留 Admin 限制与企业继承，不整体替换导航，popover 布局未移植。真实业务网页/生产 NOT_RUN |
| #4722 / `d8e380046` | **ADAPT**：main 仍可能将请求期间尚未发送的编辑标记为已保存，并发保存/空间切换失效保护不足 | 候选 #351 已接入最终完整保存链及 38 项选择回归，保留本地导航、主题、五语言结构与企业权限；仅移植测试 helper 所需部分，不引入助手事件模块。完整本地测试、类型/构建以及 Linux Frontend CI 已通过；其他 CI/合入/真实网页/生产仍未完成 |

当前本批没有修改运行代码、数据库迁移、来源权限、同步任务或生产配置。附件/PAT 不以新增审批门槛代替既有授权同步机制。已开发候选仍以各自 PR 的实际 CI/main 状态为准，其余项保留缺口。

## 当前验证补充

#346 已合入 `824320ba95e30e87c44255a71e09ba06b882568d`（14 PASS/3 SKIPPED），#348 已合入 `331e9fb36a63e80980df24684acca1ad7df45a00`（11 PASS/3 SKIPPED）。复读合入后的 KnowledgeQA 真实调用和 Agent XML 格式后，两项更新为 BETTER_LOCAL，分别保留企业模型优先级与 Personal 来源/协议增强。此前未合入的 PARTIAL 结论不再代表当前 main。

#351 本地完整前端测试首次 FAIL（1,814 PASS、3 FAIL、1 cancelled、1 SKIPPED），包含 MCP dev 超时/cancel、preview 500、Bash/POSIX shell 路径问题；第二次仍因未指定 POSIX shell FAIL（1,817 PASS、1 FAIL、1 SKIPPED）。使用本机既有 Git Bash 与 POSIX shell 并控制并发 2 后，同一完整测试 **PASS（1,818 PASS、0 FAIL、0 cancelled、1 SKIPPED，106.267s）**。38 项选择回归、类型检查、生产构建也已通过。没有放宽断言或修改相关 MCP/shell 产品实现；原始日志摘要与哈希见 `evidence/retrieval-settings-local.json`。Linux Frontend 测试/类型/构建和镜像检查 PASS，不代替真实业务网页验收。
