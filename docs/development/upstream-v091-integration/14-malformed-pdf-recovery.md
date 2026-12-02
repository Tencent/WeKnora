# 原生 PDF 损坏结构回退

复核 main `704b7ced521f7f325caace61c718e58eff464961` 后确认，上游 [#4716](https://github.com/Tencent/WeKnora/pull/4716) / `52e4cf8f8e0741d34ba82f1a2e61e9c6364248ae` 的 malformed PDF 分类与回退仍缺失，不能因已有 scanned PDF 回退就判定完整实现。

本批按 v0.9.1 最终行为适配：原生 binding 的 typed `malformed` 错误进入既有 builtin reader；typed encrypted、resource_limit、I/O、unavailable 继续原有拒绝路径。只有没有 typed 分类的旧错误才使用明确的 invalid PDF structure 文本兼容判断。保留本地 resource-limit 错误包装、Office/IRM 识别、飞书候选图片完整性检查与来源上下文。

回退使用原始 PDF 字节和同一 context，仅在请求副本上改 parser_engine。保留 builtin 返回的文本层/混合 PDF 分类和页定位元数据，不将结构损坏恢复误标为扫描 OCR；原 scanned_pdf 分类保持。没有可用回退、回退失败、返回 nil 均报告错误；取消和预算错误保留 errors.Is 链，不报告伪成功，不自动重试模型。没有迁移、模型切换或历史文档重建。

新增上游最终 legacy/typed 分类、malformed PDF 实际 native Read、回退元数据、原字节、不可用回退、取消及预算错误测试。typed 和实际 native Read 必须在链接 AnyDoc 的 CI 中执行；stub 下的 SKIP 不算 native 通过。当前最新测试结果待记录，CI、测试环境原文件、真实业务效果及生产部署均 **NOT_RUN**。

后续实绩：本地 [#341](https://github.com/suoak/WeKnora/pull/341) 已合入 `47dab72f4d98fcb1e0259a6738d69a11ff888d44`，最终 10 个已执行 CI PASS/3 SKIPPED，含链接后原生 AnyDoc 的上述分类与实际 `Read` 回退测试，见 `evidence/pr-341-acceptance.json`。新 main `6c3f3aa6…` 再次对照上游最终分类、调用入口和回退分支，确认能力已适配存在；本地资源限制在 `backend_cgo.go:classifyConversionError` 分类并保留 `errors.Is`，无需照搬上游位于外层的另一套包装。

分类判断、原字节/context 传递、PDF 页元数据及保留 scanned_pdf 分支已核查；已有飞书资产完整性与 Office 权限拦截保持。对应正式语义台账更新为 **ALREADY_PRESENT（#341 已适配）**，并不是全部 PDF/OCR/来源业务验收完成。`46791960778` 与 `46795123706` 的原生发布构建也通过链接后解析回归。测试服务器原文件、真实业务效果及生产发布仍单独记 **NOT_RUN**，不将 native CI 或 HTTP 烟测替代这些项目。
