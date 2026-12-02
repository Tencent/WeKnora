# 飞书嵌套表格与令牌日志的窄范围复核

首次复核使用 main 源码基线 `6c3f3aa6ff31a64cae5aad3bc2b47e35e27bbeb9`，对照上游最终 `71c32af9273482e0dad013d0e3bea2f4d719516c`；该 SHA 不是生产部署版本。本批复用已有实现，不修改 OAuth、同步、发布、权限、模型或解析配置。

| 上游 | 当前源码、差异与决策 | 依赖、风险与验证 |
|---|---|---|
| [#4400](https://github.com/Tencent/WeKnora/pull/4400) / `b373374bf38a1437281d475109089962e1cb8389` | **ALREADY_PRESENT**。`core/markdown.go:cellText` 已在本地 `b9d21b196095f13b2273cfe05941129c0c68d9e2` 实现单元格子树按顺序遍历、重复/环检测、缺失引用跳过；文件和图片子树交给外层处理且只出现一次。已有 `markdown_cell_nested_test.go` 覆盖嵌套 callout/list、环和媒体。 | 已读最终上游 `cellSubtreeText`、本地 `textBearingField/tableDescendants/renderNativeTable` 以及 `personal_blocks.go`、`shared.go` 的实际入口。本地 renderer/类型结构不同，不能用整个文件 diff 判缺失，也不复制上游替换飞书个人链路。上游 Board 采集/对齐等 #3497 大功能没有被本项狭义结论宣称完成。真实飞书资料保真验收仍 NOT_RUN。 |
| [#4399](https://github.com/Tencent/WeKnora/pull/4399) / `2c0d8384398ca756ee414eef01b71caf91e2caa6` | **ALREADY_PRESENT**。本地 `104f6f6d9382c33109371944b8c7aa24184222b9` 起，`core/client.go:GetTenantAccessToken` 只记录 expiry，不输出令牌首尾。`doRequestBytes` 的成功/重试日志只使用操作、状态、字节、分类等诊断字段。 | 个人身份分支使用请求作用域 provider，保留一次同用户刷新且不回退租户令牌。已有 `client_security_test.go` 检查实际 HTTP 认证请求和日志；本次在这个既有测试内补短令牌、缓存第二次调用及安全 expiry 诊断，并用上下文 logger 替代修改全局输出。没有再增加重复测试入口；计数使用 atomic 适配 race。该用例不代表真实 OAuth 同步、撤权或全部恶意错误消息场景已验收。 |

本地选择用例已实际 PASS：`go test ./internal/datasource/connector/feishu/core -run 'TestGetTenantAccessTokenDoesNotLogCredentials|TestNativeTable' -count=1 -timeout=90s`，Go 1.26.11/Windows、`CGO_LDFLAGS=-lssp`，补齐认证请求路由断言后最终包耗时 2.752s。日志内容均为测试合成令牌，未使用任何真实飞书凭据。完整 Linux/race CI、真实资料与生产验收仍按执行结果分别记录；没有触发同步、重解析、向量重建或额外人工审批。

PR #345 已合入 `0dddfb94edf360dd160149e0e53d7d9183285a4a`，最终 10 项执行检查 PASS、3 条件项 SKIPPED，包含飞书有界恢复/真实 PostgreSQL 发布专项、完整后端/MCP 兼容及镜像烟测。合入后的安全测试源码已复读，ledger 新 blob 经核对刷新；凭据见 `evidence/pr-345-acceptance.json`。真实企业飞书/生产验收仍 NOT_RUN。
