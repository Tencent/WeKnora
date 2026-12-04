# 平台用户管理测试与发布记录

代码与检查：[PR #456](https://github.com/suoak/WeKnora/pull/456)、[完整 CI](https://github.com/suoak/WeKnora/pull/456/checks)。本报告区分合成业务数据、真实执行的软件链路与生产验收，不把 fixture 当作真实员工数据。

## 已执行记录

- 本地前端 UserManagement/ResetPasswordDialog 共 10 项通过：服务端跨页搜索、分页回退、debounce、过期响应、失败重试及弹窗状态。
- 本地仓储状态、过期版本拒绝、OA 身份识别与批量导入测试通过；无本地 PG DSN 的 PostgreSQL 子测试跳过，不记通过。
- Linux 专项 [47251846795](https://github.com/suoak/WeKnora/actions/runs/47251846795) security 作业成功，包含 SQLite/PostgreSQL 状态与最后管理员保护、SID/OA 回归、真实 HTTP 登录/Token 撤销/越权与相关 MCP 单测。当时浏览器作业失败，保留失败记录。
- 首轮真实 HTTP fixture 发现 tenantless 管理员收到 TENANT_REQUIRED，已修复为身份级平台管理入口，仍经 SystemAdmin 守卫。早期列表 fixture 缺 external_identities 表，已补齐，不弱化运行时身份检查。
- 浏览器 fixture 早期用运行时字符串模板，无法在 Vue runtime-only 包中渲染，已改为编译 SFC；又限制 Vite 仅扫描该 fixture，避免测试适配器污染主应用依赖扫描。本地 Orca 浏览器已确认登录表单真实渲染；登录后完整操作以最终 Chromium 作业为准，不提前记 PASS。
- 前端详情按钮曾引用缺失 common.view，已改为五语言均存在的专用 key。已修复编译错误、行长和资源关闭检查，未忽略失败测试或扩大 lint 豁免。
- 旧 Python MCP 曾做只读调查与安全补丁验证；用户随后明确不在本轮范围，相关源码、默认配置、Dockerfile 和 auth/me 契约改动均已撤回。该调查不计本轮验收。

## 需求证据矩阵

|要求|测试位置与边界|
|---|---|
|真实管理员页面|platform_user_browser_test.go 使用真实登录、JWT、Auth/SystemAdmin、业务 Handler/Service/Repository；browser.mjs 通过 Chromium 操作实际组件。隔离账号，非生产员工登录；最终 CI 待确认|
|超过一页及跨页搜索|真实 HTTP fixture 30 个账号；前端 20 行分页与跨页精确查询测试|
|已有用户幂等|沿用创建重复拒绝，不重复建号、不返回旧密码；批量导入重复员工复用 user_id；PG 8 路并发导入断言唯一账号和 enrollment|
|普通用户/空间管理员/API Key 拒绝|真实 HTTP fixture 分别取得普通及空间管理员 Token，平台目录 403；普通 Key 拒绝；既有路由权限回归另行执行|
|OA 登录与停用|保留既有 SID mock UserInfo/绑定/JIT 回归；对 OA 绑定用户执行停用/启用 API；真实 OA 登录需部署后复用既有回调，未宣称已执行|
|已有 Web Token 失效|实际登录取得 Token，管理 API 停用后 ValidateToken 拒绝；过期状态版本 HTTP 409|
|个人 MCP 停用|personal_next_postgres_test.go 预热真实 Key 后停用，检索、读取、add_content 返回 401，另一用户读取成功；当前提交需 PG/ParadeDB CI 最终确认。不能等同云内外客户端已验收|
|正常检索和写入|既有 Personal MCP、门户、私有授权、内容写入/只读策略回归；最终 CI 状态为准|
|最后管理员/并发变更|SQLite 和 PostgreSQL 专项，管理员集合锁、同 SID 的用户表锁顺序；更新资料不写启停和管理员位|
|批量导入/空间/失败|SQLite + PG up-to-date 表结构、预览无写入、重复不覆盖密码/管理员/状态/成员、坏空间事务回滚、普通用户拒绝；Chromium Excel 预览/确认/重复/失败行待最终作业|
|既有业务回归|项目原 CI 的飞书、空间权限、门户检索、统一模型配置、MCP 并发与完整后端/前端作业，不把单独专项通过视为全项目通过|
|数据库与回滚|本模块没有新增迁移 SQL；复用现有列和表，平台状态/导入 PG 测试均使用独立 schema。部署前真实备份及回滚演练尚未执行；方案见 README|

## 交付文件与发布边界

功能差异、上游准确 SHA、P2 生命周期评估、API、备份和回滚方案见 [README](README.md)。实际文件清单见 [PR Files](https://github.com/suoak/WeKnora/pull/456/files)。测试图片由 Platform user management 工作流的 `platform-user-browser-<sha>` artifact 提供；失败截图不得作为通过截图。

尚未发布 main SHA 或部署镜像版本：未完成的检查、真实 Codex MCP、统一部署及真实 OA/客户端验收不能填 PASS。Codex 配置只读清单当时只有 lark_open_doc_search，没有 KnowHub MCP；没有伪造客户端执行记录，也没有将 HTTP tools/call 结果当作 Codex 客户端结果。

此前企业档案 #454 只剩一条 128 字符的 lint 错误；已以 `e11d252f5` 拆行修复，业务逻辑不变，重跑结果见 [#454 checks](https://github.com/suoak/WeKnora/pull/454/checks)。两条分支后续整合必须统一 `/system/admin/users` 路由，不能同时注册两个 GET 处理器。
