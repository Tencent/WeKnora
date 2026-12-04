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

## 界面统一与全量回归修复

根据用户反馈，重新对照 Tencent/WeKnora main `59a400f3659580031b28f65775c30ef352621c91` 的 UserManagement、userManagement.less 和共享设置表格样式，保留其列表、工具栏、字体、主题变量和按钮层级。批量管理和企业档案改为按需打开的 TDesign 弹窗，状态筛选、表单、结果表和账号详情统一使用现有组件。主页面不再纵向堆放两块原生表单。截图 fixture 也加载真实 KnowHub 主题、字体初始化、离线图标及主题切换，不将简化页面当作正式样式。

本地 Chrome 对实际隔离 Go HTTP 服务完整执行通过（70.88 秒），包含分页、跨页搜索、OA 停用/启用、XM/RJXM 分开展示与姓名查询、组织原值、账号详情、Excel 预览/导入/重复/失败行；生成浅色、深色、企业档案、账号详情和批量弹窗五张截图。合成账号与业务字段不作为真实 SID 业务验收。前端 10 项测试、类型检查通过。

先前全量 App 作业 `47260391867` 发现 accountprep 清理仍依赖 UpdateUser 写入 is_active，与新加入的过期资料更新保护冲突。修复为仅对本次已创建、已锁定、经批准清理的普通测试账号显式停用，保留既有 Token 撤销和事务回滚；PostgreSQL 在锁用户行前与 SID/平台管理取得相同用户表锁。没有取消普通资料更新对权限位和启停位的保护。本地 accountprep 完整测试通过；专项 CI 加入此包，PostgreSQL 回归仍以新提交结果为准。

用户已明确测试环境暂不可用：当前继续源码、浏览器和 CI 验证，部署、真实 OA 及云内外 Codex/MCP 客户端验收保持待执行，不再要求新增 OA 测试回调。

对普通 UpdateUser 的启停/管理员位调用链再次完整扫描后，也修复首次部署 bootstrap：改为专门的原子授予操作，在同一用户表/管理员锁下确认系统完全没有管理员，并重新核对目标账号 ID、配置邮箱和有效状态。不会通过普通资料更新授予权限，也不会在重启时覆盖已有管理员配置。新增 SQLite/PostgreSQL 共用的双目标并发初始化回归，检查仅一个目标获得管理员、停用账号与邮箱变化均拒绝、重复初始化不再授予。本地 SQLite 测试通过，PostgreSQL 交由专项 CI，未将本地跳过计为通过。
