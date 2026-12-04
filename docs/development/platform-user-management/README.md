# KnowHub 平台用户管理：源码核查与交付记录

## 固定源码与上游复用

|来源|commit|
|---|---|
|KnowHub 最新 main（开始开发时）|`2a392ee9264e342b3f237292e47d8583638f84d1`|
|Tencent/WeKnora 最新 main（开始开发时）|`59a400f3659580031b28f65775c30ef352621c91`|
|v0.8.2|`3e8b0bfc80b845b2d4b2ed683994748741450a97`|
|v0.8.3|`3e22822c1d2397be730c458c7539d0eb8c113a24`|
|v0.9.0|`f17ee8a8da901bd658a4cb25f40b5fd41adbfdd7`|
|v0.9.1|`71c32af9273482e0dad013d0e3bea2f4d719516c`|

[上游 #4153](https://github.com/Tencent/WeKnora/pull/4153) 已合入 `643f64180eb1898a7a2e32d517ff73f978d5448f`，复用独立 UserManagement、系统设置入口调整、创建/密码弹窗、列表/状态 API、事务管理员锁及状态保护。
[上游 #5643](https://github.com/Tencent/WeKnora/pull/5643) 已合入 `4f3ad8a5b6847512186c34c81aba86eea31a7fc6`，复用后端分页搜索、LIKE 转义及前端 debounce/过期响应保护；继续复用 `39f2ae1c7` 的搜索失败恢复、分页锁和测试，未仅移植初始 PR。
[上游 #4133](https://github.com/Tencent/WeKnora/pull/4133) 核查时 OPEN，head `61c5a7bfa17ce929f55949f8f35056901863ff98`，仅参考认证来源区分设计，未移入 LDAP/OIDC 改造。

v0.8.2 没有 UserManagement.vue；v0.8.3、v0.9.0、v0.9.1 和上游 main 有该模块。没有用不同版本的整个 user.go 覆盖 KnowHub：保留 SID、租户为空、权限和本地兼容代码，按具体变更移植；未引入上游无关的会话回收体系。

## 功能差异与实际实现

|能力|原 KnowHub main|上游与本次处理|
|---|---|---|
|平台用户目录|仅管理员目录、创建及密码重置|复用上游全平台目录、服务端分页、跨页搜索；增加状态筛选和工号查询|
|账号启停|没有平台管理入口|复用上游事务启停/会话撤销；增加 expected_updated_at 校验，过期变更 HTTP 409|
|管理员角色|已有授予/撤销；通用 Save 可回写旧角色|统一锁定管理员集合；专用授予/撤销及版本检查；通用资料更新不写启停或管理员位|
|最后管理员与自身|已有撤销保护|同时保护最后一位有效管理员、禁止自身停用；保留上游 SQLite/PG 并发测试|
|OA 身份|SID 验证、RJEMAIL 首次关联、RJGH 稳定绑定|保留原流程；OA 或待首次 OA 账号拒绝本地密码重置；停用不恢复、不模糊匹配|
|平台鉴权|已有 SystemAdmin 与 API Key 路由默认拒绝|所有新增接口放在原平台管理组；修复无空间的管理员受 TENANT_REQUIRED 阻断的问题，仍由 SystemAdmin 授权|
|Go Personal MCP|实时 owner 状态、协议及工具阶段授权、输出重校验已有|复用原能力；增加真实 Key 预热后停用、读取/检索/add_content 拒绝和其他员工保持访问的 PG HTTP 回归|
|旧 Python MCP|网络透传可接受任意有效 API Key|生产只读核实确在运行且为 weknora_api_key；收紧为有效员工个人 Key，拒绝网络 shared 启动；保留请求和 SSE 后续调用重验|
|批量人员与空间|无 Excel 管理|Excel 白名单列、200 行、预览/确认、稳定工号去重；既有账号/密码/管理员/空间授权不覆盖；失败逐行回滚|
|空间与 MCP 状态|分散在现有接口|新增账号详情，返回有效空间、Key 数量/可用数量、最后 MCP/OA 时间；不选取 Key 明文列|
|物理删除|有旧内部能力|新模块不提供用户删除，不删资产或成员；停用只改用户状态并撤销 Web Token|

## 企业账号与批量语义

既有用户始终按 issuer + employee_no 在 external_identities 精确定位；未绑定但已审核的员工按既有 source_id_enrollments 定位。姓名、邮箱不用于选择历史账号。对新工号，如 username 或 email 已存在，返回“需要身份映射审核”，不抢占或自动绑定已有账号。

新员工导入创建 tenantless、无管理员/跨空间权限、随机不可见本地口令的待 OA 账号，并创建管理员审核的既有 enrollment。该登记不是外部 identity，不制造 sub、ownership 或认证证明。首次登录仍需原 SID 校验；既有 verifiedEmailKnownEvidence/JIT 规则会拒绝不同员工/登记用户冲突。导入不能自动启用已停用账号。

空间角色仅允许 viewer、contributor、admin，Owner 移交另行执行。显式选择空间才新增成员；任何已有成员行（包括停用或软删除）均保留，不借导入恢复撤销授权。每行事务独立，错误不留下半个账号或半个成员关系。同一文件重复工号明确跳过；跨请求重复导入复用原 user_id。

批量启停必须先预览，将各行版本带回服务端；并发变更后该行失败，其他有效行继续执行。未返回本地密码、SID 凭据或完整 MCP Key。

## API 与修改范围

新增/扩展均位于 `/api/v1/system/admin`：`GET /users?q=&status=&offset=&limit=`、`POST /users/status`、`POST /users/bulk`、`GET /users/:user_id/details`；复用 `/users/create`、`/users/reset-password`、`/promote`、`/revoke`。启停提交 expected_updated_at；角色 UI 同样带版本。

`GET /auth/me` 增加只读 credential_scope_type，不包含凭据，供实际仍在运行的旧网络 MCP 区分个人 Key 与空间/平台服务 Key。旧网络 MCP 只接受 user_mcp + 有效用户；stdio 服务集成不扩展为平台用户管理权限。生产发现：`WeKnora-mcp` 映射 8082，auth_mode=weknora_api_key；见只读 [inventory](evidence/production-legacy-mcp-inventory.json)。该证据不冒充停用或客户端操作验收。

主要源码：frontend 的 UserManagement、BulkUserManagement、UserAccountDetails、API、系统设置与语言包；internal 的 user repository/service、platform_user_*、system/auth handler、鉴权身份级路由、UserInfo 投影；旧 Python 仅网络认证边界及其测试。精确文件清单以 [PR #456](https://github.com/suoak/WeKnora/pull/456/files) 为准。

## 数据库与回滚

本模块没有新增数据库迁移：复用 users.is_active/is_system_admin/updated_at/preferences、auth_tokens、external_identities、source_id_enrollments、tenant_members、tenant_api_keys 与 audit_logs。未复制任何上游迁移号，也未修改现有迁移 SQL。此前企业档案 PR #454 尚未合入，不把其表当作 main 已有字段。

上线前按既有发布流程备份数据库并记录 users、身份/登记、成员、Key、知识资产与审计摘要；APP、前端及实际仍使用的 Python MCP 安全补丁使用同一冻结源码构建。新 Python 验证依赖新 APP 的 credential_scope_type，必须协调切换。不得在新 Python 切换后回滚 APP 而保留不匹配的认证投影。

回滚应用及前端不删除数据，也不自动恢复被停用账号、已撤销 Token 或管理员权限；已导入账号/登记和新增成员保留并由管理员审阅。旧版管理功能不具备本次并发保护，回滚后停止新增批量变更。不得物理删除员工或重写历史文档提交人来“恢复”。

## P2 生命周期评估

员工部门需企业档案及组织接口确认，当前 main 无可靠部门名称/路径，不推断。现有 external_identities.last_login_at 仅可称“最近 OA 登录”；不能把刷新 Token 时间当成本地最后登录。tenant_api_keys.last_used_at 可展示最近持久化 MCP 使用时间，不能据此声称完整活跃度。

知识提交者为响应中的可追溯归属信息，部分历史/连接器资料是系统贡献，不能直接将所有文件记为某员工贡献。本次不生成误导性的统计。离职资产移交宜复用现有空间 Owner/成员与共享授权机制，保留 user_id 和历史提交者；私人知识的可见性、审计和所有权迁移需独立设计及验收。没有物理删除用户或知识资产。

## 测试与发布状态

详细结果另见测试报告。初始前端 10 项分页/搜索/弹窗测试和本地仓储状态/导入测试通过；Linux 专项 security 在修复 tenantless 路由与 fixture 后已通过（run 47251846795）。后续工号展示、旧 Python 收紧及浏览器修复正在重新验证，不能沿用旧提交的通过结论。

Chromium 测试连接真实 Go 登录/Token、Auth/SystemAdmin、Handler/Service/Repository 和隔离数据库，不伪造 API 响应。账号与知识均为 fixture；该结果不代表生产员工 OA 登录、生产 Codex 客户端或统一部署验收。

尚未合入、部署或完成真实 Codex MCP 客户端验收。开始时的 Codex MCP 配置清单只有 lark_open_doc_search，没有 KnowHub 服务，不把 HTTP 协议测试冒充 Codex 客户端结果。共享测试机部署仍须通过既有资源准入，不能跳过关键失败测试。
