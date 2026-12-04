# 用户管理与企业档案整合检查点

## 已接受的企业档案

[PR #454](https://github.com/suoak/WeKnora/pull/454) 已于 2026-12-04 03:12:21 UTC 合入 main，合并提交 `6ede01ad914ee19f5192360d4e7be6c2e7dfe418`。最终候选 `e11d252f56cfc99a958fc85c43017b980d4e2f55` 的 25 项检查通过、3 项条件跳过，无失败。原失败是 repository 的 128 字符长行；修复仅拆行，没有改变身份或档案逻辑。

## 整合与测试边界

[PR #456](https://github.com/suoak/WeKnora/pull/456) 已合入上述 main。平台账号目录使用 `GET /system/admin/users`；企业档案投影使用 `GET /system/admin/enterprise-users`，均保留系统管理员及 API Key 守卫。两个页面入口位于系统设置的用户管理分区，企业档案仅在该分区打开后加载。

本地重新执行 UserManagement 与 ResetPasswordDialog 的实际 Node 测试，10 项通过。新一轮整合 CI 尚待最终结果；以前提交上的通过结果不替代最终提交的检查。浏览器测试使用真实隔离 HTTP 服务和实际 Chromium，员工数据为合成数据；不等同生产员工或真实 SID 登录验收。

旧 Python MCP 的代码、默认配置及 Dockerfile 改动已根据用户明确指示撤回。本次权限联动范围为 Go Personal MCP。

## 测试机只读观察

`evidence/test-host-resource.json` 记录 2026-12-04 03:15:23 UTC 的真实只读采样：可用内存约 20.6 GiB，IO/memory full pressure 均为零，artifact staging 无拒绝原因；新容器启动检查仍返回 `kernel cannot enforce container swap limits`。这不是实际部署或回滚演练成功的证据。没有修改生产数据库、启动新容器或切换服务。

后续仍需最终 CI、测试环境统一版本部署与页面验收、真实 OA 回调验收以及云内外 Go Personal MCP/Codex 客户端验收。当前没有可报告的部署镜像版本。组织字段含义及组织查询接口仍以 SID 官方文档为准，不构造接口地址。

## 实际浏览器与安全作业

候选 `065c09998` 的 [Platform user management 作业 47259250940](https://github.com/suoak/WeKnora/actions/runs/47259250940) 中，browser、security 均已 SUCCESS。浏览器实际执行登录、20 行分页、跨页搜索、OA 用户停用/启用，以及 Excel 预览、首次导入、重复导入和冲突行处理。截图已实际下载并检查；当时 Linux 缺少中文字库，因此随后为截图环境补充 CJK 字体，界面提示也改为全平台搜索。最终提交仍须完成全部适用检查。

本地 Orca 手工检查完成真实隔离 HTTP 登录和员工查询；四分钟交互窗口结束前未完成批量导入，该次运行按实际保留为 deadline failure，不计完整页面通过。临时本地服务已停止；没有使用生产员工账号。后续 Linux Chromium 成功不抹除这次本地失败。
