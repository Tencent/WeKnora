# Wiki 扫描页 OCR 与引用链

对照 main `461414accbc2a980088721219192fa319a787d97`，实际检查 #4430 `42f91f7aa7158e3a9debf6a6f5c292ddb21461ae` 全部实现与测试；最终 v0.9.1 的新增四个 helper 与移植代码逐字相同，引用文件在该提交之后无后续变更。

当前 image_info 富文本机制已经存在，但扫描 PDF 只有 image_ocr.Content、没有 image_info 时，Map 与引用分类/Reduce 会丢失正文。采用最终完整链：Map 同时读取 text/image_ocr，按父块/页码顺序补充扫描页正文；引用分类使用内存副本补充父块；Reduce 重新加载父块 OCR 保留相同证据。禁用父块/子块、不相关普通段落旁的图片 OCR、图片 caption 不作为扫描正文，已有正文避免重复；源 chunk 不落库修改。

保留本地 classifyChunkCitations 的 kb/knowledge/operationID 参数和企业调用记账，未套用上游更旧签名。原上游取消测试文件本地不存在，不能机械移植其 mock；已检查当前 Map 缺失源/取消保护及既有 mock，运行完整 Linux CI 检查依赖。最初整补丁 check FAIL（本地签名和测试文件差异），随后适配实际入口。

新增原始扫描页与混合文档、禁用父子、页序、去重、内存副本以及 Reduce 原文回归。Windows 完整 service 选择测试 FAIL：现有 MinGW 缺少 lrstrtmgr，不能计为测试通过。Linux CI PENDING；真实扫描 PDF/Wiki 质量与权限验收 NOT_RUN；测试机 BLOCKED；生产与部署 NOT_RUN。历史已有 Wiki 不做全库重建，须后续按缺失 OCR 问题清单定向补任务。

企业化补强：原引用回查只按租户查 chunk，随后丢掉 KnowledgeID 分组标识。同租户的错误来源 ID 可能被当成当前贡献文档的证据。现于图片富化前同时核验租户、贡献文档、请求 ID 集合及启用状态，增加同租户异文档、异租户、禁用与正常证据混合回归。该项为本地适配，当前 head 须通过完整权限与 Wiki CI。
