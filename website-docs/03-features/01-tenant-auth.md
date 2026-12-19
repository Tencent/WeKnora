# 租户、用户与认证授权

工作空间是 WeKnora 的资源与权限边界，知识库、模型、智能体、会话和存储配额均归属空间。一个用户可以加入多个空间，并在各空间拥有不同角色。组织用于连接多个空间，共享知识库和智能体。后端使用 Tenant 表示工作空间。

成员邀请、资源共享和 API 接入的入口如下。管理整个部署需要独立的平台权限。

| 操作 | 入口与要求 |
| --- | --- |
| 邀请团队成员 | 空间设置 → 成员 → 邀请，并给对方一个角色（Owner / Admin / Contributor / Viewer） |
| 把知识库共享给另一个团队 | 建组织 → 把两个空间都加进去 → 在知识库上「共享到组织」 |
| 接入 API | 空间设置 → API Key，按需勾选能力（检索 / 问答 / 入库 / 管理），必要时限定可访问的知识库 |
| 管理整个部署（全局设置、任务队列、跨空间审计） | 需要**系统管理员**身份，与空间 Owner 独立授予，见[平台管理与系统管理员](20-platform-admin.md) |
| 删除整个空间 | 空间设置里由 **Owner** 触发（`DELETE /tenants/:id`）；空间与全部成员关系被软删除，成员立即失去访问，界面上无法恢复 |

<Screenshot
  src="/screenshots/settings-members.png"
  caption="空间成员管理：成员角色与邀请入口"
  hint="展示成员列表、角色下拉与「邀请成员」按钮，最好含一条 pending 邀请。" />

Viewer 可浏览和提问，Contributor 可创建知识库与上传文档，Admin 管理成员和空间设置，Owner 还可删除或转让空间。资源修改同时受所有权或共享权限约束，角色矩阵见参考部分。

用户可通过密码或 OIDC 单点登录；程序通过 API Key 访问。登录用户的权限由空间角色和资源归属决定，API Key 则按授予的能力与知识库范围校验。

## 邀请成员与分配角色

在空间设置的「成员」中邀请用户，并按其工作范围分配角色。受邀用户接受后加入当前空间；公开注册关闭时，可通过有效邀请完成注册。已有用户也可接受邀请加入新空间，无需创建第二个账号。

空间成员角色与组织成员角色分别管理。需要共享资料时，应同时检查知识库的共享权限、接收空间在组织中的角色，以及用户自身的空间角色。

## 共享知识库与智能体

先让来源空间和接收空间加入同一组织，再由有权限的成员将知识库或智能体共享到该组织。接收方的实际权限受到共享记录和成员角色共同限制，组织共享不会自动提升用户的空间角色。

## 配置知识库内的文档权限

在 PostgreSQL 部署中，已有文档默认继承知识库权限。指定授权只会缩小访问范围。即使成员在文档名单里，也要先有知识库访问权。空名单表示无人可读，管理权限不会额外授予阅读权。

在测试环境中，将服务端的 `DOCUMENT_ACL_LOCAL_MANAGEMENT` 设为 `true` 并重启。该开关默认关闭，开启后会注册管理接口，并不限制客户端来源。关闭开关后，已有授权继续控制读取和检索。

- **上传和导入**。文件和网页默认继承知识库权限。选择“仅指定成员”时默认勾选自己，搜索并勾选其他成员即可。同一批文件和网页共用一份名单，随上传请求一起保存。若无法加载权限配置，请重新加载后再上传。
- **修改单篇文档**。有管理权限时，在列表或卡片点击文件名旁的权限标识，也可以从上传任务面板或“更多”菜单打开“权限设置”。勾选或取消勾选成员，点击“保存”。已有名单会完整保留，首次从继承切换到指定成员才预选自己。“其他授权对象”旁的数字表示已选的 API Key、MCP 端点和外部身份数量。点击关闭、取消或按 Esc 都会放弃本次修改。
- **批量修改**。勾选多份文档后点击“设置权限”。“添加可查看成员”和“移除可查看成员”会跳过继承权限的文档。“重新指定成员”会替换原有授权，全部文档都继承权限时默认选用此项。“恢复知识库权限”会清空指定名单。更新和跳过的份数随选择变化，可展开“查看明细”核对每份文档。
- **保存和找回**。移除自己、清空名单、批量替换或恢复继承时，保存前会提示确认。若失去阅读权限，可在“受限文档”中按编号找回并重新授权。批量修改按文档独立生效。遇到版本冲突时，点击“重试”读取失败项的最新名单，核对后再提交。若正在复制知识库或移动文档，请等操作完成后重试。

外部来源的既有策略只能读取。此功能不提供外部身份映射管理或来源同步服务。

知识库列表和详情的 `knowledge_count` 只统计当前调用者可读且未进入删除流程的文档。若无法核验文档权限，接口返回 HTTP 500，提示“文档数量查询失败，请稍后重试”。列表中任一知识库统计失败时，整个请求失败。检索无结果时，问答提示仅列出可读文档，跳过无法核验权限的知识库。

PostgreSQL 的向量、关键词和混合检索在排序选取结果前过滤文档。Shared Agent 依据实际调用者的权限访问文档。Agent 的表格结构和数据分析工具会在读取数据前及返回结果前复核文档权限。普通问答在分析表格和使用分析结果时也检查文档权限。更新授权无需重新解析文档或生成向量。

打开会话历史时，服务会复核回答所用文档的当前权限。缺少来源证明的旧图片描述会被省略，用户原文和原图链接仍会返回。

PostgreSQL 部署需要在应用工作目录下保留 `extensions/document-acl/migrations`，使用 `docker/Dockerfile.app` 构建时会一并复制该目录。即使关闭权限管理入口，启动时仍会检查文档 ACL 结构。若部署使用 `AUTO_MIGRATE=false`，请先用同版本应用在迁移环境中对目标库执行一次自动迁移。仅运行原生迁移脚本会缺少 ACL 迁移记录，应用将无法启动。

使用现有数据库回滚时，应选仍能执行文档 ACL 且支持已应用迁移版本的应用。SQLite 主库沿用原生权限。

## 为程序配置 API Key

在空间设置中创建 API Key，按任务选择检索、问答、入库或管理能力；需要限定资料范围时，再指定可访问的知识库。程序通过 `X-API-Key` 请求头携带凭据，具体能力与资源限制见参考部分。

## 管理空间与平台权限

删除空间由 Owner 执行。空间记录与成员关系会被软删除，所有成员随即失去访问；空间内的知识库、模型等数据不会被立即物理清除，但自 v0.8.2 起，已删除空间排队中的 Wiki 任务不再调用模型。全局设置、平台任务队列及跨空间审计由系统管理员管理，详见[平台管理与系统管理员](20-platform-admin.md)。

## 概念总览

```mermaid
graph TB
    subgraph identity["身份层"]
        U["User (登录主体, email 唯一)"]
    end
    subgraph tenants["租户层 (资源隔离边界)"]
        T1["Tenant A (个人空间)"]
        T2["Tenant B (团队空间)"]
    end
    subgraph org["协作层"]
        O["Organization (组织 / 共享空间)"]
        KBS["KnowledgeBaseShare (KB 共享记录)"]
        AGS["AgentShare (Agent 共享记录)"]
    end
    U -- "TenantMember (owner)" --> T1
    U -- "TenantMember (contributor)" --> T2
    T1 -- "OrganizationTenantMember (admin/editor/viewer)" --> O
    T2 -- "OrganizationTenantMember" --> O
    O --- KBS
    O --- AGS
    K["TenantAPIKey (机器主体, capabilities + KB allow-list)"] --> T2
```

关键点：

- 一个 User 可以通过 `tenant_members` 表同时属于多个 Tenant，每个成员关系有独立角色。
- 组织成员关系是**租户级**的（`OrganizationTenantMember` 以 `tenant_id` 为单位），共享也是"某个租户把 KB 共享给某个组织"。
- API Key 是与 JWT 用户完全独立的机器主体，不复用租户角色阶梯。

## 认证与授权参考

### 注册与登录 {#_2-注册与登录}

#### 注册模式（invite-only） {#_2-1-注册模式-invite-only}

`internal/handler/auth.go` + `internal/config/config.go`：

```go
type AuthConfig struct {
    RegistrationMode  string // "self_serve"（默认，公开注册） | "invite_register"（仅限邀请注册） | "invite_only"（禁止注册，保留旧配置值）
    DefaultTenantMode string // "create_personal"（默认，自动建个人租户） | "tenantless"（无租户等待邀请）
}

func (c *AuthConfig) IsInviteOnly() bool {
    return c != nil && c.RegistrationMode == AuthRegistrationModeInviteOnly
}
```

判定分两层，理解这一点才能解释「改了 env 没生效」：

**启动时**（`applyAuthAndTenantDefaults()`）合成 `cfg.Auth.RegistrationMode`：`DISABLE_REGISTRATION=true` 会直接把它改写成 `invite_only`，**盖过 YAML** 里的值。之所以让 env 盖 YAML，是为了让「接口拒绝注册」和「前端隐藏注册入口」（前端读 `/auth/config`）两道闸门一致，否则会出现按钮还在、点了报 403。

**每次请求时**（`resolveRegistrationMode()`）只比较两个来源：数据库 `system_settings` 的 `auth.registration_mode` 行 > 上面合成的 cfg 值 > 硬编码兜底 `self_serve`。`DISABLE_REGISTRATION` **不会**被逐请求重新读取。

后果是：系统管理员在界面上把 `auth.registration_mode` 设成 `self_serve` 后，即使部署里仍写着 `DISABLE_REGISTRATION=true`，公开注册也是开着的。要彻底关掉，得把数据库里那一行重置（`DELETE /system/admin/settings/auth.registration_mode`）。

注册模式有三个档位，可在全局设置中即时切换：

| 模式 | 公开注册 | 有效邀请链接注册 | 已有账号接受邀请 |
| --- | --- | --- | --- |
| `self_serve`（开放注册） | 允许 | 允许 | 允许 |
| `invite_register`（仅限邀请注册） | 禁止 | 允许 | 允许 |
| `invite_only`（禁止注册，保留旧配置值） | 禁止 | 禁止 | 允许 |

`DISABLE_REGISTRATION=true` 仍映射到原有的 `invite_only`。需要让受邀的新用户注册时，将全局设置改为 `invite_register`。禁止注册时，`POST /auth/register-by-invite` 也返回 403，与登录页行为一致。

这些档位控制密码注册。**OIDC 首次登录**仍由 IdP 的应用可见性、用户组等策略控制；管理员创建账号也不受此设置影响。

#### 密码注册 / 登录 {#_2-2-密码注册-登录}

- `POST /auth/register`：`{username(2-50), email, password}`；按 `DefaultTenantMode` 决定是否自动创建个人租户（`TenantProvisioningCreatePersonal` / `TenantProvisioningTenantless`）。
- `POST /auth/login`：`{email, password}`，返回 `LoginResponse{user, active_tenant, memberships[], token, refresh_token}`；激活租户按 `Preferences.LastActiveTenantID` 恢复。
- 注册、邀请注册、修改密码及管理员设置新密码均执行统一密码策略：默认 8–32 位，至少字母和数字。`GET /auth/config` 返回当前的 complex_password_enabled；开启后还要求大小写字母和特殊字符。
- 系统管理员可用 `auth.complex_password_enabled` 调整，未落库时回退 `WEKNORA_AUTH_COMPLEX_PASSWORD_ENABLED`。改变策略只约束之后创建或修改的密码，不强迫已有账号立即改密。
- 在个人资料中自助改密需提供旧密码，新密码不能相同；成功后撤销该用户全部会话，需重新登录。接口错误与参数见[认证 API](../04-api/02-api-auth.md)。

#### 邀请注册（register-by-invite） {#_2-3-邀请注册-register-by-invite}

`internal/handler/auth_register_by_invite.go`。租户 Owner 生成的**共享邀请链接**（share link，见 [共享邀请链接（invite link）](#_7-2-共享邀请链接-invite-link)）持有 token，注册页凭 token 完成注册，支持 `self_serve` 和 `invite_register` 模式：

```go
// POST /auth/register-by-invite
type registerByInviteRequest struct {
    Token    string `binding:"required"`
    Email    string `binding:"required,email"` // 注册者自填，与 token 不绑定
    Username string `binding:"required"`
    Password string `binding:"required"`       // 另经统一密码策略校验（8–32 位，含字母和数字）
}
```

流程：校验 token（`LookupByToken`）→ 检查邮箱未注册（已注册返回 409）→ 以 `tenantless` 模式创建用户 → 将邀请租户设为用户首租户 → `AcceptByToken` 创建 `tenant_members` 行（状态 `active`，角色取邀请中指定的角色）。

配套端点 `POST /auth/invitations/lookup`（无需认证）返回邀请上下文 `{tenant_id, tenant_name, role, expires_at}` 供注册页展示；token 通过 POST 请求体传递，避免出现在 URL 访问日志中；token 无效/被撤销返回 410。

#### 已注册用户通过邀请链接加入

invite_only 部署中，邀请页面引导用户先登录，再向 `POST /me/invitations/accept-by-token` 提交 token 加入空间；不需要为已注册邮箱再创建账号。没有默认空间的用户首次加入后，以该空间作为默认空间。`invite_register` 模式下，新用户可凭有效邀请注册；已有账号可切换到登录表单加入，且可以切回注册表单。

邮箱邀请已注册用户还受 `tenant.auto_accept_invitation` 控制：默认 false，创建 pending 邀请并等收件箱确认；true 时直接加入，返回 active 成员并处理已有 pending 邀请。前端从 `GET /auth/me` 的 `capabilities.auto_accept_invitation` 感知该开关。它不把任意共享链接变成免登录入口。

### 租户成员、邀请与邀请链接 {#_7-租户成员、邀请与邀请链接}

#### 成员管理与定向邀请 {#_7-1-成员管理与定向邀请}

Handler：`internal/handler/tenant_member.go`、`tenant_invitation.go`。`/tenants/:id` 组统一挂 `PathTenantMatch()`（URL 租户必须等于 token 中的激活租户，超级用户除外）。

| 端点 | 最低角色 | 说明 |
| --- | --- | --- |
| `GET /tenants/:id/members` | Viewer | 分页列出 active 成员，`q` 按邮箱/用户名模糊过滤 |
| `POST /tenants/:id/members` | Owner | 直接添加现有用户 `{email, role}` |
| `PUT /tenants/:id/members/:user_id` | Owner | 修改角色 |
| `DELETE /tenants/:id/members/:user_id` | Owner | 移除成员 |
| `POST /tenants/:id/invitations` | Owner | 定向邀请现有用户 `{email, role, message}` |
| `GET /tenants/:id/invitations` | Viewer | 列出邀请 |
| `DELETE /tenants/:id/invitations/:inv_id` | Owner | 撤销邀请 |
| `GET /me/invitations` | 本人 | 邀请收件箱 |
| `POST /me/invitations/:inv_id/accept` / `.../decline` | 本人 | 接受 / 拒绝 |

`TenantInvitation` 状态机：`pending → accepted / declined / revoked / expired`（过期由惰性清扫转移并审计 `rbac.invitation_expired`）。成员与邀请全生命周期都有审计事件：`rbac.member_added` / `member_removed` / `member_role_changed` / `member_left` / `invitation_sent` / `invitation_accepted` / `invitation_declined` / `invitation_revoked`（`internal/types/audit_log.go`）。

#### 共享邀请链接（invite link） {#_7-2-共享邀请链接-invite-link}

`internal/handler/tenant_invite_link.go`。与定向邀请同表存储：`InviteeUserID` 为空即共享链接（多人可用，`AcceptedCount` 计数），非空即定向邀请。

- `POST /tenants/:id/invite-links`（Owner）：`{role, message}` → 返回 `invite_url`（`{FrontendBaseURL}/register?token=...`，`FrontendBaseURL` 取 YAML `frontend_base_url` → 环境变量 `FRONTEND_BASE_URL` → 相对路径兜底）；
- 邀请链接与定向邀请同表，列出用 `GET /tenants/:id/invitations`（Viewer），撤销用 `DELETE /tenants/:id/invitations/:inv_id`（Owner）。

链接持续有效直到过期或撤销，配合 [邀请注册（register-by-invite）](#_2-3-邀请注册-register-by-invite) 的 `register-by-invite` 打通 invite-only 模式下的开户闭环。

### 组织与共享空间 {#_8-组织与共享空间}

#### 组织生命周期 {#_8-1-组织生命周期}

`internal/application/service/organization.go`：

- 创建组织时生成唯一 `InviteCode`，有效期 `invite_code_validity_days ∈ {0(永久), 1, 7, 30}`，默认 7 天（`ValidInviteCodeValidityDays` 白名单，非法值报 `ErrInvalidValidityDays`）；
- `GetOrganizationByInviteCode` 按邀请码入组（区分 `ErrInviteCodeNotFound` / `ErrInviteCodeExpired`）；`RequireApproval=true` 时产生待审批的 join request；
- `Searchable=true` 的组织可被 `SearchSearchableOrganizations` 发现；
- 邀请码与待审批数仅对"组织 admin 或 owner 租户"可见（`internal/handler/organization.go` 中 `isAdmin || isOwner` 判定）。

#### 邀请候选：按空间 ID 精确解析 {#_8-2-邀请搜索-按空间-租户-而非按用户}

组织邀请以工作空间为目标。`GET /organizations/:id/search-tenants?q=<空间 ID>` 仅组织 admin 可调用，自 v0.8.2 起只按**精确的空间 ID** 解析候选，不再跨空间按名称搜索（避免借此枚举其他空间的名称）：`q` 不是有效 ID、空间已在组织内或不存在时返回空列表，否则返回唯一的 `{tenant_id, tenant_name}`。被邀请方可在自己的空间设置中查到空间 ID 并告知组织管理员；也可以继续使用组织邀请码或邀请链接加入。

旧端点 `GET /organizations/:id/search-users` 保留为兼容别名，行为与 `search-tenants` 相同。

`POST /organizations/:id/invite`（仅组织 admin）直接添加成员：优先走 `tenant_id`，兼容旧 SDK 的 `user_id` 路径（反查该用户的默认空间）。直接添加不再附带代表用户（`representative_user_id` 被忽略）；组织成员列表只向调用者自己的空间返回代表用户的邮箱。

#### KB 共享模型与权限计算 {#_8-3-kb-共享模型与权限计算}

`internal/types/organization.go` + `internal/application/service/kbshare.go`：

```go
type KnowledgeBaseShare struct {
    ID              string
    KnowledgeBaseID string
    OrganizationID  string
    SharedByUserID  string
    SourceTenantID  uint64        // 共享来源租户
    Permission      OrgMemberRole // 共享授予的最高权限（viewer/editor/admin）
}
// AgentShare 结构同形，面向 Agent。
```

**共享的前置条件**（`ShareKnowledgeBase`）：调用者租户必须**拥有**该 KB（`kb.TenantID == tenantID`），且在目标组织中角色为 **editor+**。重复共享转为更新权限。

**谁能管理共享**（`canManageShare`，KB 共享与 Agent 共享共用，用于改权限 / 撤销共享）：

1. 原共享人，且仍在来源租户内操作、租户角色为 Contributor+；
2. 来源租户的 Admin+（所有权是租户级的，原共享人离开后租户 Admin 仍可管理）；
3. 目标组织中角色为 admin 的租户，其 Admin+ 用户可以撤销共享或**降低**权限，但不能把权限提升到超过当前值，否则等于把别人的 KB 写权限交给全体 editor 成员。

路由上的 `share_id` 必须属于路径中的 KB / Agent，否则返回 404。

**接收方对共享 KB 配置的限制**：只有 KB 所在空间可以调用 `POST /initialization/initialize/:kbId`；其他空间修改 KB 配置（`PUT /initialization/config/:kbId`）需要 admin 级共享，且不能改动存储绑定；接收方读取配置时只看到凭据是否已配置，看不到模型 Base URL、存储桶位置等细节，KB 详情也不再返回旧版内联的存储/VLM 凭据。

**共享何时失效**：共享只在组织未删除、且来源租户仍是组织成员时生效。来源租户退出或被移除时，它共享进该组织的 KB 与 Agent 会被一并撤销；查询侧也会按来源租户的成员关系过滤，旧版本遗留的共享同样不再生效。

**有效权限 = 多层交集（取最小）**：

```go
// 最终权限 = Min(共享记录的 Permission, 调用者租户在组织中的 OrgMemberRole)
// 再叠加租户角色封顶：
func applyTenantRoleCap(p types.OrgMemberRole, callerTenantRole types.TenantRole) types.OrgMemberRole {
    // 租户内只是 Viewer 的用户，即使共享侧给到 editor+，也被压到 viewer
    if callerTenantRole == types.TenantRoleViewer && p.HasPermission(types.OrgRoleEditor) {
        return types.OrgRoleViewer
    }
    return p
}
```

共享相关操作会写入 KB 活动流：`kb.share_added` / `kb.share_permission_changed` / `kb.share_removed`。

**Agent 共享的额外规则**（`internal/application/service/agent_share.go`、`agent_share_scope.go`）：

- 内置智能体不能共享：每个空间都有同 ID 的内置智能体，共享后接收方无法区分。未指定来源空间的对话请求总是先使用自己空间的智能体。
- 共享 Agent 会把它的 KB 范围以只读方式开放给组织成员，因此共享人必须有权直接共享这些 KB，即 KB 创建者或租户 Admin+。`kb_selection_mode: all` 会自动包含之后新建的 KB，只有 Admin+ 可以共享。已共享的 Agent 被编辑时，新加入范围的 KB 适用同一规则。
- 共享运行时，Agent 未设置 MCP 选择模式按「不使用」处理，与共享范围里的展示一致；快速问答模式下联网搜索需 Agent 本身开启，请求中的 `summary_model_id` 被忽略。
- 接收方看到的共享 Agent 不含系统提示词与创建者用户 ID，能力与知识库范围仍可见。
- 启用了技能的 Agent 共享后，技能在来源空间的沙箱中运行，并带上管理员为技能配置的环境变量（如 API Key）；成员可以让智能体读出这些值。共享设置页会对此给出提示。

```mermaid
flowchart LR
    subgraph srcT["来源租户 (SourceTenant)"]
        KB["KnowledgeBase (TenantID = 来源租户)"]
    end
    subgraph orgS["Organization"]
        SH["KnowledgeBaseShare (Permission: editor)"]
    end
    subgraph dstT["消费租户"]
        M["OrganizationTenantMember (Role: viewer)"]
        UV["用户 (租户角色: Viewer)"]
    end
    KB -- "ShareKnowledgeBase (须 editor+ in org)" --> SH
    SH --> M
    M --> EP["有效权限 = Min(share.Permission, org role) 再经 applyTenantRoleCap 封顶 = viewer"]
    UV --> EP
```

### RBAC：角色、所有权与守卫矩阵 {#_6-rbac-角色、所有权与守卫矩阵}

授权由三套正交机制组成，全部汇聚在 `internal/router/rbac.go` 的 `rbacGuards` 中：

1. **角色守卫**（role-only）：`Viewer()` / `Contributor()` / `Admin()` / `Owner()` / `SystemAdmin()`，问"调用者在本租户的角色是什么"。
2. **所有权守卫**（ownership-or-role）：`OwnedKBOrAdmin()` 等，问"调用者是否是**这个资源**的创建者，或至少 Admin+"。
3. **KB 访问守卫**（KB-access）：`KBAccessRead()` / `KBAccessWrite()`，问"调用者的租户能否触达这个 KB"（自有 / 组织共享 / 经共享 Agent 可见）。

#### 角色能力矩阵 {#_6-1-角色能力矩阵}

| 能力 | Owner (40) | Admin (30) | Contributor (20) | Viewer (10) |
| --- | --- | --- | --- | --- |
| 删除租户 / 转移所有权 / 管理 API Key | ✓ | ✗ | ✗ | ✗ |
| 添加 / 移除成员、改角色、发邀请 | ✓ | ✗（handler 限 Owner） | ✗ | ✗ |
| 配置租户基础设施（模型 / 向量库 / IM / MCP / Web 搜索 / 存储后端 / 数据源） | ✓ | ✓ | ✗ | ✗ |
| 清空知识库内容（`DELETE /knowledge-bases/:id/knowledge`） | ✓ | ✓ | ✗ | ✗ |
| 修改 / 删除**他人**创建的 KB / Agent / 知识 / chunk / Wiki / 标签 | ✓ | ✓ | ✗ | ✗ |
| 创建 KB / Agent；复制 Agent 给自己 | ✓ | ✓ | ✓ | ✗ |
| 修改 / 删除**自己创建**的 KB 及其子资源 | ✓ | ✓ | ✓ | ✗ |
| 创建/管理自己的会话、发起问答（`/sessions`、`/knowledge-chat`、`/agent-chat` 均为 Viewer+） | ✓ | ✓ | ✓ | ✓ |
| 查看成员列表 / 邀请列表 / KB 列表 / 知识 / 检索 / 预览 | ✓ | ✓ | ✓ | ✓ |

`internal/router/rbac.go` 顶部的设计注释总结了产品语义：

> - Owner / Admin：管理租户内一切；
> - Contributor：管理自己创建的资源，他人资源等同只读；
> - Viewer：全部只读；
> - 创建新资源至少需要 Contributor；配置租户基础设施需要 Admin+。

两处容易踩空的例外：**成员增删改角色与发邀请是 Owner 独有**，Admin 也不行（`routes_auth_tenant.go` 上挂的是 `g.Owner()`，成员列表才是 Viewer+）；**Viewer 并非「什么都不能建」**——会话属于自己的工作数据，Viewer 也能建会话、提问，只是建不了知识库和 Agent。

#### 守卫选择规则（Q1 / Q2） {#_6-2-守卫选择规则-q1-q2}

`rbac.go` 明文规定了新增路由的守卫选择方法：

- **Q1：资源有 creator 吗？** 有（KB、Agent、知识文档、Chunk、WikiPage、FAQ 条目、KB 标签）→ 变更路由用 `OwnedXxxOrAdmin`；没有（Model、VectorStore、IM 渠道、WebSearchProvider、DataSource、MCPService 等租户级基础设施）→ 用 `Admin()`；创建入口（资源尚不存在）→ `Contributor()`。
- **Q2：副作用私有还是公开？** 私有（如 `POST /agents/:id/copy` 只给自己复制）→ `Contributor()` 足够；公开（共享 KB 到组织、禁用全租户 Agent、转移所有权）→ `OwnedXxxOrAdmin` 或 `Admin`。

#### 所有权守卫清单 {#_6-3-所有权守卫清单}

| 守卫 | 解析路径 | 适用路由 |
| --- | --- | --- |
| `OwnedKBOrAdmin` | `:id` → KB.CreatorID | KB 更新 / 删除 / pin / 上传知识 / 标签 CRUD |
| `OwnedKBOrAdminFromKbIDParam` | `:kbId` → KB.CreatorID | `/initialization/*` KB 配置路由 |
| `OwnedAgentOrAdmin` | `:id` → Agent.CreatorID（内置 Agent creator 为空，仅 Admin+ 可改） | Agent 变更 |
| `OwnedKnowledgeKBOrAdmin` | knowledge `:id` → 所属 KB.CreatorID | 知识更新 / 删除 / 重解析 / 图片编辑 |
| `OwnedChunkKBOrAdmin` / `...FromChunkID` | `:knowledge_id` 或 chunk `:id` → KB.CreatorID | chunk 变更 |
| `OwnedWikiKBOrAdmin` | `:kb_id` → KB.CreatorID | Wiki 页面 CRUD |

子资源必须继承父 KB 的门禁（注释明确点名曾修复过 FAQ/Tag、agent share、KB share 接错轴的 bug）。

#### 中间件语义（`internal/middleware/rbac.go`） {#_6-4-中间件语义-internal-middleware-rbac-go}

`RequireRole` / `RequireOwnershipOrRole` 的判定顺序：

1. API Key 主体直接放行（其授权走 [路由声明机制](#_4-2-路由声明机制) 的 APIKeyGate，且合成系统用户不可能匹配 `creator_id`）；
2. 角色满足 → 放行；
3. 跨租户超级用户（`IsCrossTenantSuperuser`）→ 放行；
4. RBAC 未强制执行（`tenant.enable_rbac=false`，灰度模式）→ 仅记日志放行；
5. ownership 守卫执行 creator 查询：资源不存在 → 放行让 handler 返回 404；查询失败 → 503；creator == 当前用户 → 放行；
6. 否则 403 + 审计日志（`AuditActionAccessDenied = "rbac.access_denied"`）。

强制执行开关 `TenantConfig.EnableRBAC`：`nil` 或 `true` = 强制（当前默认），`false` = 只记日志不拒绝（发布过渡用）；可用环境变量 `WEKNORA_TENANT_ENABLE_RBAC` 覆盖。该开关只作用于空间内的角色检查，知识库访问守卫（`RequireKBAccess`）对跨空间访问始终拦截。

`RequireSystemAdmin`：JWT 用户须 `IsSystemAdmin=true`；API Key 须为 platform key（tenant key 一律 403）。

#### KB 访问守卫（跨租户共享通道） {#_6-5-kb-访问守卫-跨租户共享通道}

`middleware/kb_access.go`（由 `rbac.go` 的 `KBAccess*` 系列包装，判定规则位于 `internal/application/access`）统一了三条访问路径：

```text
1. 自有 KB                    → 等效 Admin 级完全访问
2. 组织共享 KB (Plan 3)       → 受共享权限封顶
3. 经共享 Agent 可见          → 仅只读（只在 KBAccessRead 层激活）
```

守卫成功后把 `(KB, 有效租户 ID, 权限)` 存入 context 并**改写请求的租户 ID 为有效租户**，下游 handler 无需感知 KB 是自有还是共享。变体 `KBAccessReadFromKnowledgeIDParam` / `...FromChunkIDParam` 支持从 knowledge / chunk ID 反查 KB。读路由最低 `OrgRoleViewer`，写路由最低 `OrgRoleEditor`。

### API Key 体系 {#_4-api-key-体系}

#### 能力（Capabilities）清单 {#_4-1-能力-capabilities-清单}

`internal/types/tenant_api_key.go`。API Key **不复用租户角色**：一把 key 要么 `FullAccess`，要么携带显式能力集合；未声明策略的路由对 API Key 默认拒绝（default-deny）。

| 能力 | 说明 |
| --- | --- |
| `retrieve` | 读取 / 搜索知识库数据（KB 列表、知识详情、hybrid-search、共享 KB 清单发现等） |
| `chat` | 会话流：创建 session、knowledge-chat / agent-chat、加载与删除消息 |
| `read_agents` | 列出与查看 Agent（不含创建修改） |
| `ingest` | 写内容：上传文档、编辑 chunk / FAQ / 标签 / Wiki、批量删除与移动知识 |
| `manage_kbs` | KB 生命周期：创建 / 复制 / 副本 / 更新 / 删除 / 初始化配置 |
| `manage_agents` | Agent 增删改与复制 |
| `message_history` | 搜索与查看租户级聊天历史（`POST /messages/search` 等，独立于 chat） |
| `manage_models` | 管理模型定义与凭证 |
| `manage_mcp_services` | 管理 MCP 服务与凭证 |
| `manage_datasources` | 管理数据源连接器与同步任务 |
| `manage_channels` | 管理 Embed / IM 渠道集成 |
| `manage_vector_stores` | 管理向量库与解析器 |
| `manage_storage_backends` | 管理对象存储后端 |
| `manage_web_search` | 管理 Web 搜索配置 |
| `run_evaluations` | 运行与查看评估任务 |
| `manage_members` | 管理租户成员与邀请 |
| `manage_spaces` | 管理组织 / 共享空间成员关系 |
| `manage_tenant_settings` | 读写租户整合设置 |
| `system_tenants_read` / `system_tenants_manage` | 平台级：租户管理（仅 platform key） |
| `system_settings_read` / `system_settings_manage` | 平台级：系统设置 |
| `system_runtime_read` / `system_runtime_manage` | 平台级：运行时队列 / 任务 |
| `system_audit_read` | 平台级：审计日志 |

#### 路由声明机制 {#_4-2-路由声明机制}

`internal/router/rbac.go` 中每条 API-Key-可访问的路由都通过 `apiKeyGroup` / `apiKeyRoute` 显式登记一条 `APIKeyRoutePolicy`（`middleware.APIKeyRouteAuthorizer` 是唯一事实来源）：

```go
// 策略构造器
apiKeyAny()                    // 任何有效 key
apiKeyFullAccess()             // 仅 FullAccess key
apiKeyPlatform(caps...)        // 仅 platform key + 指定能力
apiKeyRetrieve(base) / apiKeyChat(base) / apiKeyIngest(base) / ...
```

启动时 `assertAPIKeyPoliciesMatchRoutes` 校验每条声明的策略都对应真实注册的路由，配置漂移直接 panic。`router_api_key_capabilities_test.go` 佐证的典型映射：

| 路由 | 要求能力 |
| --- | --- |
| `POST /sessions`、`POST /knowledge-chat/:session_id`、`POST /agent-chat/:session_id`、`GET /messages/:session_id/load` | `chat` |
| `GET /agents`、`GET /agents/:id`、`GET /agents/:id/suggested-questions` | `read_agents` |
| `POST/PUT/DELETE /agents`、`POST /agents/:id/copy` | `manage_agents` |
| `PUT/DELETE /knowledge-bases/:id`、`POST /initialization/initialize/:kbId` | `manage_kbs` |
| `POST /messages/search`、`GET /messages/chat-history-stats` | `message_history`（不是 chat） |
| `GET /system/admin/settings` | platform key + `system_settings_read` |
| `POST /system/admin/runtime/queues/:queue/tasks/:task_id/actions/:action` | platform key + `system_runtime_manage` |

#### KB Allow-list {#_4-3-kb-allow-list}

`KnowledgeBaseIDs` 非空时 key 只能触达清单内的 KB（`knowledge_api_key_scope_test.go` 佐证）：

```go
// 越界单个 KB → 403
requireTenantAPIKeyKnowledgeBase(ctx, "kb-2") // scope 只含 kb-1 → forbidden
// 批量操作中任一 KB 越界 → 整体 403（拒绝部分重叠）
requireTenantAPIKeyKnowledgeBases(ctx, "kb-1", "kb-2") // → forbidden
```

其他硬限制：platform key 不能创建其他 platform key；API Key 主体不参与 ownership 判定（见 [RBAC：角色、所有权与守卫矩阵](#_6-rbac-角色、所有权与守卫矩阵)）。

### OIDC 单点登录 {#_5-oidc-单点登录}

#### 配置 {#_5-1-配置}

`internal/config/config.go` 的 `OIDCAuthConfig`：

| 配置项 | 说明 |
| --- | --- |
| `enable` | 是否启用 OIDC |
| `issuer_url` | 预期 Issuer，参与 id_token 验证 |
| `jwks_uri` | 签名公钥集地址；环境变量 OIDC_AUTH_JWKS_URI |
| `discovery_url` | OpenID Connect Discovery 地址（`.well-known/openid-configuration`） |
| `provider_display_name` | 登录按钮展示名 |
| `client_id` / `client_secret` | 客户端凭证（secret 序列化为 `json:"-"`，不下发前端） |
| `authorization_endpoint` / `token_endpoint` / `user_info_endpoint` | 手动指定端点 |
| `scopes` | 请求的 scope（如 `openid email profile`） |
| `user_info_mapping.username` / `.email` | claims 字段映射（默认 `name` / `email`） |

授权/Token 端点可显式配置；即使二者已填写，只要 issuer 或 jwks_uri 不完整，仍需通过 discovery 补齐验证信息。缺少可靠的验证配置时不能仅解析 id_token 的载荷就登录。

路由（`internal/router/routes_auth_tenant.go`）：

```go
r.GET("/auth/oidc/config",   handler.GetOIDCConfig)           // 前端探测是否启用
r.GET("/auth/oidc/url",      handler.GetOIDCAuthorizationURL) // 获取授权 URL
r.GET("/auth/oidc/start",    handler.OIDCStart)              // 直接 302 发起登录
r.GET("/auth/oidc/callback", handler.OIDCRedirectCallback)    // 授权码回调
```

企业门户可直接链接到 `/api/v1/auth/oidc/start`，后端返回 302 跳转 IdP，并根据请求 origin 构造回调地址。部署在反向代理后时，应正确传递外部 scheme/host，并在 IdP 登记对应回调地址。该接口不接受任意登录后跳转目标。

#### 流程与安全设计 {#_5-2-流程与安全设计}

`internal/application/service/user.go`：

- `GetOIDCAuthorizationURL`：生成 24 字节随机 `nonce`，用 `secutils.SignOIDCState` 把 `{nonce, redirect_uri}` **签名进 state**（防 CSRF / 重放 / 回调地址篡改）；nonce 通过 HttpOnly cookie 下发（响应 JSON 中 `json:"-"` 省略）。
- `LoginWithOIDC`：授权码换 token → 若使用 id_token，先用 JWKS 验证签名、issuer、audience 与有效期 → 合并 UserInfo 端点的用户信息（按 `user_info_mapping` 映射）→ **按 email 匹配本地用户**；未找到则 `provisionOIDCUser` 自动开户 → 签发与密码登录完全相同的本地 JWT 对。

只有 access_token 时可从 UserInfo 取身份；无 JWKS 时不能使用未验签的 id_token claims，但有 access_token 和 UserInfo 端点仍可走 UserInfo。已验签 id_token 可在 UserInfo 请求失败时作为回退。

自动开户细节：

- 租户模式取自 `auth.default_tenant_mode`（`create_personal` 自动建个人租户 / `tenantless` 等待邀请）；
- 用户名候选：OIDC username → email 前缀 → `oidc-user`，冲突时追加 `-1..-20` 数字后缀，仍冲突则用 Unix 时间戳；
- 生成 32 字符随机密码写入（用户不知晓，只能走 OIDC 登录）；
- 响应带 `is_new_user` 供 SPA 做首登引导；`IsActive=false` 的账户拒绝登录。

```mermaid
sequenceDiagram
    participant B as "浏览器 (SPA)"
    participant W as "WeKnora 后端"
    participant IdP as "OIDC Provider"
    B->>W: GET /auth/oidc/url?redirect_uri=...
    W->>W: 生成 nonce(24B), 签名 state={nonce, redirect_uri}
    W-->>B: authorization_url + state (nonce 走 HttpOnly cookie)
    B->>IdP: 302 authorization_endpoint?response_type=code&client_id&scope&state
    IdP->>IdP: 用户在 IdP 完成认证
    IdP-->>B: 302 redirect_uri?code=...&state=...
    B->>W: GET /auth/oidc/callback?code&state
    W->>W: 验证 state 签名与 nonce
    W->>IdP: POST token_endpoint (code + client_secret)
    IdP-->>W: access_token / id_token
    W->>W: 有 id_token 且有 JWKS 时验证签名与 claims
    W->>IdP: GET user_info_endpoint
    IdP-->>W: claims (email, name)
    W->>W: 按 email 查用户，不存在则自动开户 provisionOIDCUser
    W->>W: 签发本地 JWT (access 24h + refresh 7d)
    W-->>B: LoginResponse {user, memberships, token, refresh_token, is_new_user}
```

### 配置速查 {#_9-配置速查}

| 配置项 | 取值 | 默认 | 作用 |
| --- | --- | --- | --- |
| `auth.registration_mode` | `self_serve` / `invite_register` / `invite_only` | `self_serve` | 密码注册模式（DB system_settings 可热改） |
| `auth.default_tenant_mode` | `create_personal` / `tenantless` | `create_personal` | 新用户是否自动建个人租户 |
| `tenant.enable_rbac` | `true` / `false` | `true` | RBAC 强制执行 / 仅日志模式 |
| `JWT_SECRET`（环境变量） | 任意字符串 | 随机 32 字节 | JWT HMAC 密钥 |
| `SYSTEM_AES_KEY`（环境变量） | AES 密钥 | 未设置 | API Key 明文落库加密 |
| `oidc.*` | 见 [配置](#_5-1-配置) | 关闭 | OIDC 单点登录 |
| `frontend_base_url` / `FRONTEND_BASE_URL` | URL | 相对路径 | 邀请链接注册页地址 |
| `Tenant.StorageQuota` | 字节 | 10737418240（10GB） | 租户存储配额 |

### JWT 机制 {#_3-jwt-机制}

实现于 `internal/application/service/user.go`，使用 `github.com/golang-jwt/jwt`（HMAC-SHA256）。

#### 密钥来源 {#_3-1-密钥来源}

```go
func getJwtSecret() string {
    // 1) 环境变量 JWT_SECRET
    // 2) 否则启动时生成 32 字节安全随机密钥（Base64），进程重启后旧 token 失效
}
```

#### 签发（Access + Refresh 双 token） {#_3-2-签发-access-refresh-双-token}

```go
accessClaims := jwt.MapClaims{
    "user_id":   user.ID,
    "email":     user.Email,
    "tenant_id": activeTenantID, // 请求的租户作用域写死在 token 里
    "exp":       time.Now().Add(24 * time.Hour).Unix(),
    "iat":       time.Now().Unix(),
    "type":      "access",
}
refreshClaims := jwt.MapClaims{
    "user_id": user.ID,
    "exp":     time.Now().Add(7 * 24 * time.Hour).Unix(),
    "type":    "refresh",
}
```

| Token | 有效期 | Claims 要点 |
| --- | --- | --- |
| Access Token | 24 小时 | `user_id` / `email` / `tenant_id` / `type=access` |
| Refresh Token | 7 天 | `user_id` / `type=refresh`（不含 tenant_id） |

两个 token 都会写入 `auth_tokens` 表，用于**服务端撤销**。

#### 校验与刷新 {#_3-3-校验与刷新}

`ValidateToken` 的检查链：

1. 签名算法必须是 HMAC 族（防算法混淆攻击）；
2. `type=refresh` 的 token **不能**当 access token 用（`isRefreshTokenClaims`）；
3. 查 `auth_tokens` 表检查 `IsRevoked`（登出 = 撤销记录）；
4. 从 claims 提取 `user_id` 加载用户、`tenant_id` 作为激活租户。

**租户切换即换发 token**：`SwitchTenant` 校验目标租户的 active 成员资格（跨租户超级用户除外）后，先把目标空间写入「最近活跃租户」偏好（`Preferences.LastActiveTenantID`），再签发携带新 `tenant_id` claim 的 token 对，并尽力撤销旧 refresh token。refresh JWT 不含 `tenant_id`，下次登录与 refresh 都按该偏好落点；偏好写入失败则整次换签失败。切回 home 时写入 home ID（与 SPA 发送 `0` 清偏好在当前落点语义上等价）。该偏好是账号级的，一次换签会改变所有设备的下次落点。

### 数据模型 {#_1-数据模型}

#### Tenant（租户 / 工作空间） {#_1-1-tenant-租户-工作空间}

`internal/types/tenant.go`：

```go
type Tenant struct {
    ID                      uint64               `json:"id" gorm:"primaryKey"`
    Name                    string               `json:"name"`
    Description             string               `json:"description"`
    Status                  string               `json:"status" gorm:"default:'active'"`
    RetrieverEngines        RetrieverEngines     `json:"retriever_engines" gorm:"type:json"`
    Business                string               `json:"business"`
    StorageQuota            int64                `json:"storage_quota" gorm:"default:10737418240"` // 默认 10GB
    StorageUsed             int64                `json:"storage_used"  gorm:"default:0"`
    ContextConfig           *ContextConfig       `json:"context_config" gorm:"type:jsonb"`
    WebSearchConfig         *WebSearchConfig     `json:"web_search_config" gorm:"type:jsonb"`
    ParserEngineConfig      *ParserEngineConfig  `json:"parser_engine_config" gorm:"type:jsonb"`
    Credentials             *CredentialsConfig   `json:"credentials" gorm:"type:jsonb"`
    StorageEngineConfig     *StorageEngineConfig `json:"storage_engine_config" gorm:"type:jsonb"`
    DefaultStorageBackendID *string              `json:"default_storage_backend_id,omitempty"`
    ChatHistoryConfig       *ChatHistoryConfig   `json:"chat_history_config" gorm:"type:jsonb"`
    RetrievalConfig         *RetrievalConfig     `json:"retrieval_config" gorm:"type:jsonb"`
    APIPrincipalConfig      *APIPrincipalConfig  `json:"-" gorm:"type:jsonb"`
    // CreatedAt / UpdatedAt / DeletedAt（软删除）
}
```

租户是配额（`StorageQuota` / `StorageUsed`，默认 10GB）与各类租户级配置（检索引擎、Web 搜索、解析引擎、凭证、存储引擎、聊天历史等）的挂载点。

#### User（用户） {#_1-2-user-用户}

`internal/types/user.go`：

```go
type User struct {
    ID                  string          `json:"id" gorm:"type:varchar(36);primaryKey"`
    Username            string          `json:"username" gorm:"uniqueIndex;not null"`
    Email               string          `json:"email" gorm:"uniqueIndex;not null"`
    PasswordHash        string          `json:"-" gorm:"not null"`
    Avatar              string          `json:"avatar"`
    TenantID            uint64          `json:"tenant_id" gorm:"index"` // 首选/默认租户
    IsActive            bool            `json:"is_active" gorm:"default:true"`
    CanAccessAllTenants bool            `json:"can_access_all_tenants" gorm:"default:false"` // 跨租户超级用户
    IsSystemAdmin       bool            `json:"is_system_admin" gorm:"default:false;index"`  // 平台管理员
    Preferences         UserPreferences `json:"preferences" gorm:"type:jsonb"`
}

type UserPreferences struct {
    // 上次活跃的租户 ID，登录时用于恢复上下文
    LastActiveTenantID *uint64 `json:"last_active_tenant_id,omitempty"`
}
```

两个特殊标志：

- `CanAccessAllTenants`：跨空间超级用户。**必须两个开关同时为真**才生效——用户行上的 `CanAccessAllTenants`，以及部署级的 `tenant.enable_cross_tenant_access` / `WEKNORA_TENANT_ENABLE_CROSS_TENANT_ACCESS`（`middleware/access.go` 的 `IsCrossTenantSuperuser()` 先查配置再查用户；配置关掉时登录响应里这个字段也会被抹成 false）。生效后可绕过空间角色检查，访问 `/tenants/all`、`/tenants/search` 等跨空间端点。注意 `POST /tenants`（新建空间）**不属于**跨空间端点，任何已登录用户都能调（受自助创建策略与配额限制）。
- `IsSystemAdmin`：平台级管理员（system admin），独立于任何租户角色，用于 `/system/admin/*` 控制面。它管的是整个部署而不是某个空间，怎么产生第一个、能做什么见[平台管理与系统管理员](20-platform-admin.md)。

#### TenantMember 与租户角色 {#_1-3-tenantmember-与租户角色}

`internal/types/tenant_member.go`：

```go
type TenantRole string

const (
    TenantRoleOwner       TenantRole = "owner"       // 完全控制：删除租户、转移所有权、管理 API Key、成员
    TenantRoleAdmin       TenantRole = "admin"       // 管理成员、模型、向量库、MCP、IM 等租户基础设施
    TenantRoleContributor TenantRole = "contributor" // 创建 KB / Agent，编辑自己创建的资源
    TenantRoleViewer      TenantRole = "viewer"      // 只读
)

var tenantRoleLevel = map[TenantRole]int{
    TenantRoleOwner: 40, TenantRoleAdmin: 30,
    TenantRoleContributor: 20, TenantRoleViewer: 10,
}

func (r TenantRole) HasPermission(required TenantRole) bool {
    return r.Level() >= required.Level()
}
```

```go
type TenantMember struct {
    ID        uint64
    UserID    string
    TenantID  uint64
    Role      TenantRole         // 默认 contributor
    Status    TenantMemberStatus // active / invited / suspended
    InvitedBy *string
    JoinedAt  time.Time
}
```

登录响应里返回 `Membership{TenantID, TenantName, Role}` 投影列表，前端据此渲染工作空间切换器。

#### TenantAPIKey（API Key） {#_1-4-tenantapikey-api-key}

`internal/types/tenant_api_key.go`：

```go
type TenantAPIKey struct {
    ID               uint64
    TenantID         *uint64         // platform key 为 NULL
    ScopeType        APIKeyScopeType // "tenant" | "platform"
    Name             string
    KeyHash          string      `json:"-" gorm:"uniqueIndex"` // 查表用哈希
    APIKey           string      // 明文（落库前 AES-256-GCM 加密，见 BeforeSave/AfterFind）
    FullAccess       bool        // 全量访问（不受 capabilities 限制）
    KnowledgeBaseIDs StringArray // KB allow-list（空 = 不限制）
    Capabilities     StringArray // 能力列表
    LastUsedAt / ExpiresAt / RevokedAt *time.Time
}
```

- **落库加密**：配置了 `SYSTEM_AES_KEY` 时，`BeforeSave` 钩子将 `api_key` 列以 AES-GCM 加密存储，`AfterFind` 自动解密；查表始终走不可逆的 `KeyHash`。
- **校验流程**：请求携带 `X-API-Key` → 计算哈希 → 按 `KeyHash` 查表 → 检查 `RevokedAt` / `ExpiresAt` → 将 `TenantAPIKeyScope{KeyID, ScopeType, FullAccess, KnowledgeBaseIDs, Capabilities}` 注入 context，后续用 `types.TenantAPIKeyScopeFromContext` 读取。

#### Organization（组织 / 共享空间） {#_1-5-organization-组织-共享空间}

`internal/types/organization.go`：

```go
type Organization struct {
    ID                     string
    Name / Description / Avatar string
    OwnerID                string  // 创建者用户
    OwnerTenantID          uint64  // 拥有组织的租户
    InviteCode             string  `gorm:"uniqueIndex"` // 组织邀请码
    InviteCodeExpiresAt    *time.Time
    InviteCodeValidityDays int     // 允许 0(永久)/1/7/30，默认 7
    RequireApproval        bool    // 加入需审批
    Searchable             bool    // 是否可被搜索发现
    MemberLimit            int     // 默认 50
}

type OrganizationTenantMember struct { // 成员单位是"租户"
    OrganizationID       string
    TenantID             uint64
    Role                 OrgMemberRole // admin / editor / viewer，默认 viewer
    RepresentativeUserID string        // 代表用户（信息性字段）
}

const (
    OrgRoleAdmin  OrgMemberRole = "admin"  // 完全控制组织与共享资源
    OrgRoleEditor OrgMemberRole = "editor" // 可编辑共享 KB 内容，不能改组织设置
    OrgRoleViewer OrgMemberRole = "viewer" // 只读
)
```

## 实现参考

以下路径均相对仓库根目录：

| 层 | 文件 |
| --- | --- |
| 租户模型 | `internal/types/tenant.go` |
| 用户模型 | `internal/types/user.go` |
| 租户成员与角色 | `internal/types/tenant_member.go` |
| 租户邀请 | `internal/types/tenant_invitation.go` |
| API Key 模型与能力 | `internal/types/tenant_api_key.go` |
| 组织 / 共享模型 | `internal/types/organization.go` |
| 注册 / 登录 Handler | `internal/handler/auth.go` |
| 邀请注册 Handler | `internal/handler/auth_register_by_invite.go` |
| 成员 / 邀请 / 邀请链接 Handler | `internal/handler/tenant_member.go`、`tenant_invitation.go`、`tenant_invite_link.go` |
| 组织 Handler | `internal/handler/organization.go` |
| JWT / OIDC / 用户服务 | `internal/application/service/user.go` |
| 组织 / KB 共享服务 | `internal/application/service/organization.go`、`kbshare.go` |
| RBAC 中间件 | `internal/middleware/rbac.go` |
| RBAC 路由守卫矩阵 | `internal/router/rbac.go` |
| 认证配置 | `internal/config/config.go`（`AuthConfig` / `OIDCAuthConfig` / `TenantConfig`） |
