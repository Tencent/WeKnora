# 原生 PDF 损坏结构回退

复核 main `704b7ced521f7f325caace61c718e58eff464961` 后确认，上游 [#4716](https://github.com/Tencent/WeKnora/pull/4716) / `52e4cf8f8e0741d34ba82f1a2e61e9c6364248ae` 的 malformed PDF 分类与回退仍缺失，不能因已有 scanned PDF 回退就判定完整实现。

本批按 v0.9.1 最终行为适配：原生 binding 的 typed `malformed` 错误进入既有 builtin reader；typed encrypted、resource_limit、I/O、unavailable 继续原有拒绝路径。只有没有 typed 分类的旧错误才使用明确的 invalid PDF structure 文本兼容判断。保留本地 resource-limit 错误包装、Office/IRM 识别、飞书候选图片完整性检查与来源上下文。

回退使用原始 PDF 字节和同一 context，仅在请求副本上改 parser_engine。保留 builtin 返回的文本层/混合 PDF 分类和页定位元数据，不将结构损坏恢复误标为扫描 OCR；原 scanned_pdf 分类保持。没有可用回退、回退失败、返回 nil 均报告错误；取消和预算错误保留 errors.Is 链，不报告伪成功，不自动重试模型。没有迁移、模型切换或历史文档重建。

新增上游最终 legacy/typed 分类、malformed PDF 实际 native Read、回退元数据、原字节、不可用回退、取消及预算错误测试。typed 和实际 native Read 必须在链接 AnyDoc 的 CI 中执行；stub 下的 SKIP 不算 native 通过。当前最新测试结果待记录，CI、测试环境原文件、真实业务效果及生产部署均 **NOT_RUN**。
