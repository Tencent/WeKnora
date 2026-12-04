# 解析专项：最终源码与已合入修复链

复核 main：`78f7e2ccb1e29238295d4d48ce48ce2e1468dbfd`；上游最终树：`71c32af9273482e0dad013d0e3bea2f4d719516c`。本轮核对 19 个原 UNRESOLVED 提交。每项 commit、全部变更路径、最终源码 blob、本地依赖 blob 与验证证据已写入 `semantic-reviews.json`，完整覆盖矩阵同步到 01；不是依据 patch-id 不同判定缺失。

| 功能与最终修复链 | 当前源码与已合入实现 | 决策 / 依赖 / 验证 |
|---|---|---|
| #3978 HTML/MHTML 空白内联元素 | `mhtml_parser.py` 最终 blob 一致；`html_parser.py` 通过共享转换器调用它。恢复上游的普通空格、不换行空格、嵌套格式、空链接及图片链接保留用例。 | ALREADY_PRESENT，来源 #329；没有引入另一项 HTML 主内容提取功能。 |
| #4433 HTML 单元格 pipe → #4494 表格规范化代码围栏保护 → #4893 fenced base64 → #5131 图片标题 → #5448 inline base64 | `markdown_parser.py` 与 v0.9.1 最终源码完全一致；保留整条最终链，不重复移植。相应最终专项测试均存在；本地 endecode 的额外旧正则可达性检查保留。 | ALREADY_PRESENT，来源 #329；纯文本、围栏和图像引用测试 PASS。 |
| #4441 footer → #4636 显式 MHTML root → #4998 charset → #5061 隐式 root | `mhtml_parser.py` 最终源码一致，最终专项测试一致。HTML/MHTML 在注册解析器和共享 Markdown 转换阶段复用这些能力。 | ALREADY_PRESENT，来源 #329；不把 footer 移到表外，不因 MIME 遍历顺序选错正文。 |
| #4448 内容控件/修订插入 → #4999 DOCX 嵌套表 → #5147 缺失 grid 单元格 | `docx_parser.py` 最终源码一致。审计发现本地测试曾缺少上游控件、修订、TOC 排除和多种缺列用例，本轮补回 205 行测试，保留本地模块注册表恢复方式。`Docx2Parser` 仍是 Markitdown 优先、DocxParser 回退；新增注册入口用例验证嵌套字段及前后文本顺序。 | ALREADY_PRESENT，来源 #329；直接 fallback 与真实注册路由控制样例 PASS，不代表全部 Word/原文定位业务验收完成。 |
| #5000 PDF 组合字形映射 | `source_locator.py` 及 `test_source_combining_marks.py` 最终 blob 一致；PDFParser 引用同一 locator 模块。 | ALREADY_PRESENT，来源 #329；NFKD/原始偏移测试 PASS。原生 AnyDoc 路由不能据此自动视为具备全部定位能力。 |
| #4930 HTML layout 属性原文保护 | `html_table_normalizer.go` 与最终测试源码一致，tokenizer 不修改正文中的属性样文字。 | ALREADY_PRESENT，来源 #329；Go 解析组合 CI 通过。 |
| #4931 C#/F# 标题尾号 | `chunker/patterns.go` 与最终测试源码一致；只移除实际 Markdown 终止标题标记。 | ALREADY_PRESENT，来源 #329；Go chunker 组合 CI 通过。 |
| #4986 Excel 文本类型、编号和 NA | `excel_parser.py` 读取 object dtype、禁用默认 NA；本地另恢复物理空白的 mask，保留 auto/row-aware/legacy、长行字段上下文和 SourceLocators。 | BETTER_LOCAL，来源 #329；不是覆盖整份上游 ExcelParser。 |
| #4423 显式百分比格式 → #4997 十进制舍入 | `xlsx_percent.py` 两个核心函数移除 docstring 后 AST 与 v0.9.1 一致；在本地合并单元格、XML 只读 styles 快路和完整回退中适配。缺少百分比格式时按邻格猜测仍明确 REJECT。 | BETTER_LOCAL，来源 #336；默认关闭、单次上传/KB nullable override 保留，人工标签/向量均不重建。 |

以上 16 个最终核心源码一致的提交，加 3 个 Excel 适配提交，均有实际源码和调用链依据。所有本地 blob 仍指向复核时 main；本轮增加的测试另以测试源码 commit 和凭据记录，不能伪称它们已经部署。

本轮 parser 源码/测试 commit `6f8e64611`：248 项本地回归，244 PASS、4 SKIP，凭据 `evidence/parsers-parser-final-chain.json`；此前 `2a2eafbe8` 的 247 项凭据单独保留。组合 Linux/ParadeDB CI run `46778356548` 通过，其中 Go parser/chunker 源码与本轮复核 main 相同。新增测试分支 CI **NOT_RUN**，测试环境实际解析及生产 **NOT_RUN**。四个 SKIP 不算执行通过。

`#4716` 原生损坏 PDF 回退、飞书 #4400、Confluence #4795 等不属于上述一致源码结论，继续单独审查和适配。既有 Office 加密/IRM、只读解析及企业来源权限不可因移植被移除。历史文档仍只按原文件核对结果定向处理，不进行全库重建。

人工复核总计 20 项（含 Wiki #4797），原 853 个 UNRESOLVED 提交中仍有 833 项待语义复核；祖先/patch-id 项的行为审查也不能因此推定完成。源码一致、单元测试、真实业务 A/B 和生产效果分别记录。
