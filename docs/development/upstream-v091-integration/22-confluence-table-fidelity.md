# Confluence 表格保真适配

核查 main `82a778c619bb5dee4fd3063935934dc2929a0bef` 的 `confluence/connector.go:markdownItem`：私有图片完成原有 Resolve 后，直接使用 html-to-markdown 默认转换，表格行列结构被展平。上游 #4795 / `8bb2a368062c6cfa41c8c6fa0ddaddfcc6296751` 的两个新增源码/测试文件截至 v0.9.1 无后续改动；本批直接复用最终实现。

`markdown.go:convertPageHTML` 用 HTML tokenizer 隔离完整 table，简单表使用已有 `docparser.NormalizeHTMLTables` 输出 GFM；合并、复杂单元格保留 HTML，嵌套 table 不被内层误替换，行保持独立。非表格仍走原转换。碰撞检测避免原文与占位标识冲突，恢复后不持久化内部标识。

企业适配仅替换 `markdownItem` 的转换调用，位置仍在既有私有图片处理之后，保留正文、来源 URL、真实创建者、来源更新时间、页面/空间身份及原同步 checkpoint。未引入上游整个 connector、PAT、附件或删除回收流程；这些功能不能据此计为已完成。不增加日常同步人工审批。

验证：本地 Windows Go 1.26.11 / `CGO_LDFLAGS=-lssp` 完整 `go test ./internal/datasource/connector/confluence -count=1 -timeout=180s` **PASS（3.263s）**。其中复用上游四个转换回归，并新增 Server/Cloud 实际 FetchStream → markdownItem → Emit → cursor 用例，验证 `00123`、`13%`、合并单元格和 source metadata/checkpoint。现有私有资源、错误、分页、同步恢复与删除保护用例一起运行通过。这是受控 fixture，真实企业页面保真 **NOT_RUN**，不能计为业务评测完成。CI/测试环境/生产验收 **NOT_RUN**。

本批无迁移、无自动全量重同步。已保存的失真 Markdown 仅重新分块无法恢复丢失结构，历史修复须先定位受影响页面并从原始来源定向重抓；该定向修复工具和现场验收尚未执行，不以空间全量重建代替。

## 完整 CI 暴露的独立依赖

原 head `81239903b` 的 App CI 首次在既有飞书 canary 出站用例 FAIL，原 head 仅重跑失败检查后，又在既有二进制下载总预算用例 FAIL（transient 分类漏为 unclassified）。原测试、日志和安全断言保留。已通过确定性的真实 limiter 用例确认并修复预测排队预算的分类缺口，形成独立 PR #353，详见 26 文档。

本候选预先吸收 #353 和已验证 main `9652a3602`，并行运行完整组合 CI，避免等待依赖合入后才启动验证；**必须先合入 #353，再按本候选新 head 的全部适用检查决定 #349 合入**。这不是把原 head 的失败计为通过；本地 3.263s 保真测试也不能代替新组合的 CI 或真实页面验收。
