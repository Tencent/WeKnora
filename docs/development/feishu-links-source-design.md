# 现有 ReferenceLinks 持续同步能力复核

上一轮新增独立 `feishu_links` 的建议撤回，不创建重复 Connector，并移除重复的 test-only 链接计划原型。现有实现来自 [KnowHub #54](https://github.com/suoak/WeKnora/pull/54)，提交 `6a3989dd675565b3d7b991424acd61e4ff16a1b7`；后续 `75b737f04` 增加迁移、隐私及原生回归门禁。

## 实际接入链

- 前端 `FeishuAccessV2.vue` / `FeishuImportManagement.vue` 提供链接、目标知识库、资源浏览及导入历史。当前快捷入口固定 `user_oauth`；不存在独立命名的 feishu_links 来源入口。
- `POST /api/v1/me/feishu/imports` / 知识库批次 API 创建导入；已验证正文首次安全发布后，`feishu_batches_v2.go` 自动调用 `EnableImportSource`。也保留 `POST /knowledge-bases/:id/feishu/imports/:importID/source` 及 sync/pause/resume/rebind 接口。
- `EnableImportSource` 创建单对象 `ConnectorTypeFeishu` 来源，`resource_ids=["links"]`，settings 保存 `credential_reference`、`links`。它绑定 owner、connection、应用及身份版本，默认现有每日 02:00 增量调度，并以首次已验证版本初始化 `reference_times`。
- Wiki Connector 的 FetchAll、FetchIncremental、FetchStream、FetchFullStream、FetchDocument 均接入 `ReferenceLinkOps`。Drive Connector 未接入显式 links 模式；普通文件/Drive URL 解析后仍使用 Wiki Connector 作为引用来源，不代表普通文件不能持续同步。
- `ResolveBoundResource` 按绑定应用/个人身份解析 canonical type:token 和修改时间。正文完成后再次检查修改版本；共享 engine 负责游标、失败重试和安全发布。首次来源接管保留原 Knowledge ID，后续通过既有 source publication/权限 fence 保护 Chunk、向量和旧版本。
- `bindFeishuSource`、实时 read guard、事务 commit guard 和下游访问策略校验当前用户/KB、OAuth connection/grant、配置代际和资源权限；不以应用可访问推断个人 OAuth 用户可访问，也不回退到系统身份。

## 身份及上游对比

[Tencent #3312](https://github.com/Tencent/WeKnora/pull/3312) 的多类型链接解析/元数据思路已在本地使用。本地额外具备 owner/身份版本绑定、首次发布接管、持久化刷新、实时失权、事务发布及调度隔离，应保留，不整体复制上游。

现有引用来源支持 user_oauth 和受现有能力开关限制的 application_grant。#575 的系统应用和自定义应用目录来源是另一条兼容路径，不能把它们直接等同于 credential_reference 的两种身份。当前快捷 UI 固定个人 OAuth；“自定义应用+显式单链接持续同步”的统一入口仍需独立确认授权与身份版本契约。若业务需要补齐，应扩展现有来源配置和绑定机制，单独提交最小变更；本轮不新增 Connector、不放宽现有权限或审批规则。

实际文档修改、稳定 Knowledge ID、无变化增量不重建、权限撤销后 REST/MCP/附件访问仍以真实全链路验收为准。代码追踪与 mock 不是这些项目的 PASS 证据。
