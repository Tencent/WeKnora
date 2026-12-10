# feishu_links：独立持续同步来源技术方案与测试原型

参考 [Tencent #3312](https://github.com/Tencent/WeKnora/pull/3312)，截至本轮查询仍未合并。本轮只交付方案和不注册的测试原型，不复制上游实现，不开放新的生产来源类型。

## 语义边界

现有个人 OAuth 多类型链接导入保持一次性个人导入语义，已存在记录的更新仍返回 `ErrPersonalUpdateDisabled`。新增 `feishu_links` 应是明确创建、独立拥有 DataSource ID 的持续同步来源，不从历史个人 Knowledge 自动迁移，也不复用其可写权。

本地已有 `ReferenceLinks` / `ReferenceLinkOps` 和绑定身份来源的增量路径，不应重复实现。新来源在此基础上增加显式来源标识与独立凭证模式，复用 PR #575 SystemCredentialProvider、区域校验、自定义应用与 Feishu Client。Docx、Sheet、Bitable、普通文件均使用现有链接解析与下载适配；表格应用身份功能仍需独立能力验证，不能因为新来源而自动开放所有候选能力。

## 身份、游标与发布

- 初始仅大陆 Feishu，Lark 需独立凭证与区域 URL 解析，不能共用平台大陆应用。链接只接受 HTTPS、飞书官方域及支持路径；最多100个，规范化后按 `type:token` 去重。Wiki 链接待 canonical metadata 解析和范围证明完善后再决定是否开放，不能把 Wiki目录当作单篇列表。
- 平台模式仅保存 credential_source=system；不落明文 AppSecret。每轮执行重新读取启用状态/凭证版本；同轮共享凭证作用域，每个内容/API读取保留实时授权 provider。用户 OAuth 模式必须拥有当前 connection/user/version 绑定，不回退应用身份。
- 游标以来源内 canonical object identity 保存修改版本与检查点；修改链接集合不清除未完成的安全发布状态。发现新 revision 时仍走现有暂存、完整性校验、原子发布、历史 Knowledge/Chunk/向量保护与重试预算。权限失败或部分 metadata 解析失败不得变成删除证据。
- 单文档删除或从列表移除，只有完整枚举且当前配置代际仍有效时才执行现有删除协议。凭证轮换、禁用或权限撤销停止后续读取，不用失败内容覆盖已发布知识。
- 复用共享限流/冷却与现有本地 Cron，默认每日北京时间02:00增量，确定性 Asynq ID与执行锁继续防重，不另建调度系统。

## 本轮原型与未验收内容

`core/links_datasource_prototype_test.go` 为 test-only：验证四类链接、100项边界、不可信主机拒绝、canonical去重、同对象修改后的身份稳定与版本变化；HTTP fixture仅模拟 metadata，不导出正文，不接入生产注册表。原型复用了真实 Client 与当前绑定身份机制，测试不是飞书真实 API 验收。

正式实现前需在受控测试租户分别验证四类真实资源的正文路径、权限撤销、Scope不足、应用轮换、并发暂停恢复、断点重试、源列表修改、失败不删除与历史向量不变性。本轮已验证Sheet/Bitable/Docx所对应的Wiki节点和一个Drive文件夹metadata，另读取脱敏Docx首20块；这些结果不能替代四类完整正文同步与安全发布验收。

## 回滚

本轮仅测试与文档，不改变运行行为。将来来源上线必须采用可关闭的注册入口；关闭后保留来源和历史知识，停止调度，不能回滚为个人导入更新或删除历史数据。
