# 第三批：Wiki 对象去重及文档完整性

初始基于 KnowHub `819a6f4`，收尾已重放到最新main `13d4ebc828e81a6904a35979ae630cecbd4494aa`，独立于第一、二批，保留新main的Wiki重解析和任务重新入队修复。没有复制上游整个 PR。

## 对应来源及本地缺陷

- [#6727](https://github.com/Tencent/WeKnora/pull/6727)、[#6744](https://github.com/Tencent/WeKnora/pull/6744) 均未合并。本地 `wikiOps.List` 直接返回递归结果，无对象去重。本补丁使用 `obj_type + obj_token`，不使用上游两种目录裁剪算法。部分目录失败不影响已知对象去重；缺失的原文子树仍可从快捷方式获得。优先已检查点节点，恢复后沿用同一 ExternalID，避免删除/重建。`ListingOnly` 保留重复节点的枚举存在性与旧检查点，跳过再次发布；因此历史重复知识不会自动清理，需后续独立评估。跨多个选中根共享本轮对象表，但未上市的原文不能作为排除可访问快捷方式的理由。
- [#5862](https://github.com/Tencent/WeKnora/pull/5862)：`xlsx_merge.py` 复制 value 会重新推断 `=1+2` 和 `#N/A` 类型，现复制源 `data_type`。保留现有 data_only 公式缓存读取语义与只读优化。
- [#6274](https://github.com/Tencent/WeKnora/pull/6274) 未合并：`_render_fields` 原逗号直接拼接。改为 CSV 最少引号序列化，保留原字段编号、上下文字段、行来源及父子块逻辑。
- [#6114](https://github.com/Tencent/WeKnora/pull/6114)、[#6420](https://github.com/Tencent/WeKnora/pull/6420) 未合并：plainText 仅 TextRun，代码固定三反引号。本补丁处理 MentionUser、MentionDoc、Equation，表格共享同一提取函数；动态 Fence 长于全部反引号串，覆盖缩进结束 Fence。JSON fixture 为脱敏合成的真实协议结构，不能冒充真实租户采样。
- [#5353](https://github.com/Tencent/WeKnora/pull/5353)：原导出预算耗尽与下载超时同为 feishu_timeout。新增结构化操作分类，errors.Is/As 沿用 APIError，不以原始响应文本决定操作。新增中英文安全错误原因，不传出原始 Message、Token、Ticket 或 URL。

## 验证

去重先添加回归测试，观察原代码缺少算法而失败，再实现。测试覆盖完整/无关失败/原文子树失败与恢复、历史重复枚举保护。实际 HTTP fixture 三轮同步验证恢复后不再次发布、不删除、不改变快捷方式 fallback 的 ExternalID。测试未连接真实知识库或向量服务，因此不能宣称完成真实端到端不变性验收。

本地 Go 飞书 core、drive、wiki 全包回归通过；新增 Docx JSON、错误分类与 Wiki 恢复测试通过。锁定完整 DocReader 环境（无 parser stub）运行 83 项，80 通过、3 跳过（LibreOffice 缺失与两个历史工作簿 fixture 缺失），新加 6 项全部通过；覆盖 Office 加密/DRM 与原文件不变性。

CI：`upstream-feishu-content.yml` 包含 Linux 原生 race 和完整锁定 Parser 环境。真实只读核查中，最初旧测试源选择枚举返回 HTTP400/code131002；继续使用既有授权链接后，成功读取真实Docx Blocks首20块（HTTP200/code0）。提交的`testdata/docx-live-redacted.json`已将正文、ID、Token和URL逐项脱敏，仅保留协议字段/结构，解码与Markdown渲染测试通过。合成fixture继续覆盖这页中未出现的人员/文档引用、公式和恶意Fence。没有启用应用、修改授权或触发同步；全量分页、真实附件/导出/下载与知识/向量发布验收仍未完成。

## 回滚

回滚本批提交。无迁移、无游标格式变更；ListingOnly 不序列化。CSV 引号只影响未来重新解析的文本，不批量重写历史 Chunk/向量。历史重复项未物理删除，回滚不需要恢复知识数据。
