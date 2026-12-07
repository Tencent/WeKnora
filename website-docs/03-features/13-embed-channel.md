# 网页嵌入（Embed Channel）

嵌入渠道用于在官网或帮助中心提供知识库问答挂件。创建渠道并绑定智能体后，将生成的脚本加入网页，访客无需 WeKnora 账号即可对话。访客的检索范围和模型完全由渠道绑定的智能体决定：服务端会丢弃请求里的知识库、文档、标签、@提及、技能和模型覆盖。

在「设置 → 网页嵌入」新建渠道，绑定智能体并设置允许嵌入的域名，然后复制接入代码。公开使用前应配置域名白名单和限流，限制访问来源与请求量。

<Screenshot
  src="/screenshots/embed-channel.png"
  caption="网页嵌入渠道：配置、代码片段与挂件效果"
  hint="展示渠道配置（绑定 Agent、允许域名、外观设置）与生成的 script 片段；如有可能再附一张挂件在网页上展开的效果图。" />

渠道支持静态 token 和安全模式接入，也可通过 Webhook 接收对话事件。

访客侧图片走的是渠道维度的鉴权代理，与主站不同；图片不显示时见[图片与文件的对外访问](21-file-access.md)。

## 前端挂件接入

挂件 SDK 是一个无依赖的 loader 脚本 `frontend/public/weknora-widget.js`（部署后从 WeKnora 服务根路径提供），负责渲染悬浮按钮 + iframe 面板，iframe 指向嵌入页 SPA `/embed/{channel_id}`（入口 `frontend/src/embed-main.ts`）。

### 方式一：静态 Token 模式（token 对访客可见） {#方式一-静态-token-模式-最简单-token-暴露在页面}

```html
<script
  src="https://your-weknora.example.com/weknora-widget.js"
  data-channel="你的渠道UUID"
  data-token="em_你的publish_token"
  data-position="bottom-right"
  data-primary-color="#07C05F"
  data-title="AI Assistant"
></script>
```

publish token 直接写在页面 HTML 中，任何访客可见；轮换 token 需要同步更新所有部署页面。适合内部站点或低敏感场景。

### 方式二：安全模式（Secure Mode，推荐）

publish token 只保存在业务后端，页面通过 `data-token-endpoint` 指向业务后端的一个换取接口：

```html
<script
  src="https://your-weknora.example.com/weknora-widget.js"
  data-channel="你的渠道UUID"
  data-token-endpoint="https://your-backend.example.com/weknora/embed-token"
  data-position="bottom-right"
></script>
```

业务后端实现该 endpoint：服务端持有 `em_` token，调用 `POST /api/v1/embed/{channel_id}/exchange` 换取 `ems_` 短效 token 并返回 `{ "token": "ems_...", "expiresIn": 1800 }`。挂件会在约 80% TTL 时（不早于 30 秒）自动刷新 token（见 `weknora-widget.js` 中的 `scheduleRefresh`）。**publish token 永不到达浏览器。**

换取接口必须先验证业务侧 Session/JWT 的有效性和访客访问权；仅判断 Cookie 或 Authorization 头是否存在不构成身份验证。服务端调用 exchange 时须手动发送与渠道白名单一致的业务宿主 `Origin`，例如 `Origin: https://shop.example.com`；不要把 WeKnora 的管理 Token 暴露给访客。

其余可选属性：`data-base-url`（默认从 script src 推导）、`data-width` / `data-height`（面板尺寸，默认 400×600）、`data-sandbox`（iframe sandbox 策略；跨域嵌入时自动加 `allow-scripts allow-forms allow-popups allow-modals allow-same-origin`）。

### 方式三：编程式 API

```html
<script src="https://your-weknora.example.com/weknora-widget.js"></script>
<script>
  WeKnora.init({
    channel: '渠道UUID',
    tokenEndpoint: 'https://your-backend.example.com/weknora/embed-token', // 或 token: 'em_...'
    position: 'bottom-right',
    primaryColor: '#07C05F',
    title: 'AI Assistant',
    baseUrl: 'https://your-weknora.example.com',
  });
  WeKnora.setContext({ userId: 'u_123', page: location.pathname }); // 上下文随每次提问注入
  WeKnora.setLocale('en-US');
  WeKnora.openWithQuery('如何重置密码？');   // 打开面板并自动发送提问
  WeKnora.on('ready', () => console.log('widget ready'));
  // 其他：WeKnora.open() / close() / toggle() / destroy() / off(event, fn)
</script>
```

### 直接 iframe 接入

也可以不用 loader，直接内嵌 iframe（此时需要通过 URL/postMessage 提供 token，通常建议使用 loader）：

```html
<iframe src="https://your-weknora.example.com/embed/渠道UUID"
        width="400" height="600" style="border:none"></iframe>
```

### postMessage Bridge 协议

宿主页（loader）与 iframe 内嵌入页之间通过 `postMessage` 通信，双方都做严格的 Origin 校验（loader 只向推导出的 `embedOrigin` 发消息，绝不使用 `*`；嵌入页对首个可信消息做 origin 固定 —— 见 `frontend/src/composables/useEmbedBridge.ts`）：

- 宿主 → iframe（`source: "weknora-host"`）：`provide_token`（下发 token）、`reset_identity`（注销/切换账号时立即清空当前访客视图与上下文）、`set_context`、`set_locale`、`open_with_query`；
- iframe → 宿主（`source: "weknora-embed"`）：`ready`、`bootstrap_request`（请求 token）、`message_sent`、`message_received`。

## 本浏览器的对话历史

访客可点击嵌入页顶部的「对话历史」返回旧对话。最近 30 个已有消息的会话保存在当前浏览器，按渠道、绑定智能体及匿名访客隔离；新建对话不会覆盖这些记录，空白会话不会占用历史列表。标题产生后会更新列表。此列表不提供跨设备同步。

浏览器只保存会话 ID、签名、标题和更新时间，不保存完整消息或 API token。选中历史时，前端先通过现有消息接口校验签名，再切换对话。已删除、被拒绝或明确失效的记录会移除；网络超时和服务端临时错误保留记录以便重试。渠道重新绑定智能体后，不会显示原智能体的历史。刷新恢复当前会话时遇到临时错误，也会保留原会话并提供「重试」，不会直接新建替代会话。

「清除本地历史」需要确认，会先创建新会话再移除当前范围内的本地记录，不会删除服务端消息；创建失败时保留原聊天及记录。清除会同步到同源的其他标签页；已打开的旧聊天仍可继续使用，但不会再自动加入历史，新建对话后恢复正常记录。共享设备上的访客可用此入口清除浏览器中保留的对话句柄。浏览器禁用或限制 localStorage 时，聊天和当前页面内的历史仍可使用，但刷新后可能无法恢复。

## 鉴权与匿名会话

### 两种 Token

| Token | 前缀 | 生命周期 | 用途 |
| --- | --- | --- | --- |
| Publish Token | `em_` | 长效（直到轮换） | 渠道发布令牌，可直接嵌入页面（静态模式），或仅保存在业务后端（安全模式） |
| Session Token | `ems_` | **30 分钟**（Redis TTL） | 由 publish token 通过 `/exchange` 换取的短效令牌，浏览器侧使用 |

所有公开接口通过请求头 `Authorization: Embed <token>` 携带令牌（**不接受 query string**）。`EmbedAuth` 中间件（`internal/middleware/embed_auth.go`）依次执行：

1. 按 `channel_id` 查渠道，校验 token 与 `publish_token` 匹配，或在 Redis（key `embed:session:{token}`）中查到 session token 归属该渠道；
2. 校验渠道 `enabled`；
3. 允许 iframe 内的同源 API 请求；跨源 API 请求及安全模式服务端 exchange 的 `Origin` 需命中 `allowed_origins`。空白名单仍拒绝一切；宿主限制由嵌入 HTML 的 CSP 执行；
4. 限流（Redis Lua 脚本，滑动窗口）：
   - 单 IP 每分钟 ≤ `RateLimitPerMinute`；
   - 渠道全局每分钟 ≤ `max(RateLimitPerMinute × 20, 120)`——防止攻击者轮换 IP 绕过单 IP 限流；
   - 渠道每日总量 ≤ `RateLimitPerDay`。

### 宿主来源与部署

A 网站嵌入 B 的 WeKnora 时，白名单填 A。标准 Nginx 使用 `/api/v1/embed-frame-policy` 获取渠道策略（无需 token，仅返回 CSP，不返回渠道配置），并在 `/embed/:channelId` 的 HTML 响应中设置 `frame-ancestors`；Lite 使用同一策略。该页面不缓存，策略获取失败时不返回嵌入 HTML。

升级时，过去仅填 B 的渠道需改填实际宿主 A，并同时更新前后端。自定义反向代理需保留 CSP、原始 Host（含端口）、协议及 `Sec-Fetch-Site`。白名单限制浏览器嵌入，不能代替访客认证或阻止持有 token 的非浏览器客户端；此类访问控制使用安全模式和限流。

#### 独立子域（可选） {#embed-subdomain}

默认 embed 页面和管理端共用域名即可。需要独立入口或 Cookie 隔离时，可以把 embed 页面放在 `https://embed.example.com`，管理端留在 `https://app.example.com`，业务宿主为 `https://shop.example.com`。

管理端通过 `frontend/public/config.js` 的 `window.__RUNTIME_CONFIG__.EMBED_BASE_URL` 指定 embed 源站，或使用构建期 `VITE_EMBED_BASE_URL`；留空则跟随当前页面 origin。修改后确认生成的 Widget/iframe 代码指向新地址。

独立 Nginx server 只提供 `/embed/*`、`/weknora-widget.js`、`/assets/*` 和必要的后端代理，不挂管理端 `index.html`。保留标准 `frontend/nginx.conf` 中 `/embed/` 的 `auth_request`、内部 `/_embed-frame-policy` 和 CSP 响应头：获取策略失败时必须拒绝返回页面，网关/CDN 不应缓存或丢弃该策略。

白名单仍填写实际业务宿主 `https://shop.example.com`，安全模式 exchange 声明相同 Origin；不需要为正常同源聊天请求额外加入 embed 源站。Widget 在宿主与 embed 不同源时自动添加 iframe sandbox。验证时从实际宿主打开页面，检查 iframe、API、CSP 和生成代码，不能只在管理端预览。

### Token 交换（安全模式核心）

`POST /api/v1/embed/:channel_id/exchange`，请求头 `Authorization: Embed em_xxx`（**只接受 publish token**，session token 会被拒绝）。响应：

```json
{ "success": true, "data": { "session_token": "ems_...", "expires_in": 1800 } }
```

实现见 `internal/application/service/embed_session.go` 的 `IssueSessionToken`：随机 32 字节 base64 加 `ems_` 前缀，写入 Redis，TTL 30 分钟。

#### 多用户 / 多租户宿主系统的访客隔离（Host-Bound Visitor）

若宿主系统有独立登录态，并希望在同一浏览器切换账号时**严格隔离对话历史与 MCP OAuth 凭据**、且同一账号重新登录或换设备后**自动恢复自己的历史会话**，业务后端可在调用 `/exchange` 时传入当前已认证用户的确定性短标识（不超过 128 字符，无控制字符），支持 JSON 请求体 `{"visitor_id": "<user_id>"}` 或请求头 `X-Embed-Visitor: <user_id>`（两者同时提供且不一致时返回 400）：

```json
POST /api/v1/embed/:channel_id/exchange
Authorization: Embed em_xxx
Origin: https://your-site.example.com
Content-Type: application/json

{ "visitor_id": "tenant_a:user_123" }
```

> **安全前置要求**：启用绑定访客隔离的渠道**必须仅使用安全模式**（`publish_token` 仅保存在业务后端，切勿在同一渠道的页面 HTML 中直接暴露 `data-token="em_..."`）。如果同一宿主系统服务多个业务租户，建议在业务后端将 `visitor_id` 构造为渠道内全局唯一标识（如 `<host_tenant_id>:<host_user_id>`），并在未登录时直接返回 401，不要回退为空字符串。

绑定访客后的行为：

- **强身份绑定与独立命名空间**：`ems_` 在 Redis 中绑定 `(channel_id, visitor_id)`；服务端以 `EmbedUserPrincipal(tenantID, channelID, visitorID)`（`embed_user:<tenant>:<channel>:<visitor>`）作为会话属主与 MCP OAuth Principal，与匿名浏览器头 `embed_visitor:*` 完全隔离，并忽略浏览器侧任意伪造的 `X-Embed-Visitor` 请求头；
- **严格隔离**：会话签名（v3 绑定访客签名）与数据库属主双校验，不同 `visitor_id` 之间、以及匿名令牌与绑定访客之间均不可互相读写或删除会话，也不会串用 `mcp_oauth_tokens`；
- **历史恢复**：`GET /api/v1/embed/:channel_id/config` 会回传当前绑定令牌的 `visitor_id`，前端通过 `GET /api/v1/embed/:channel_id/sessions`（仅接受绑定访客的 `ems_` 令牌）拉取该访客在此渠道的历史会话与签名句柄，不再依赖浏览器 `localStorage`；
- **SPA 注销 / 切换账号**：单页应用在注销或切换账号后调用 `await WeKnora.refreshToken()`（或重新 `WeKnora.init(...)`），挂件会先向 iframe 发送 `reset_identity` 立即清空上一用户的聊天视图与 `hostContext`，再拉取新 token 并等待新用户会话就绪。

### 匿名会话建立

`POST /api/v1/embed/:channel_id/sessions` 创建聊天会话，返回：

```json
{ "success": true, "data": { "id": "<session_uuid>", "sig": "<HMAC-SHA256 base64>" } }
```

- 会话写入 `sessions` 表，`Description` 标记为 `embed_channel:{channel_id}`，`UserID` 使用 `EmbedSessionPrincipal(tenantID, channelID, sessionID).StorageID()` 生成的不透明访客标识；
- `sig` 为 **会话签名**：`HMAC-SHA256(channel.PublishToken, "{channel_id}|{session_id}")`。此后每次访问 `/sessions/:session_id/*` 都必须携带请求头 `X-Embed-Session: <sig>`，服务端做常量时间比较（`internal/handler/embed_channel.go`）。这防止仅凭 session_id 冒用他人会话；轮换 publish token 后所有签名同时失效。

前端还可附带 `X-Embed-Visitor: <uuid>` 用于访客维度统计。会话 id 与 sig 会按渠道缓存到 `localStorage`，页面刷新后直接恢复会话（`frontend/src/composables/useEmbedBridge.ts`）。

## Webhook 回调

配置了 `webhook_url` 的渠道会在以下事件时向业务后端 POST JSON（`internal/application/service/embed_webhook.go`）：

| 事件 | 触发时机 | 载荷字段 |
| --- | --- | --- |
| `message_sent` | 访客发出提问 | `type`、`channel_id`、`session_id`、`timestamp`、`query` |
| `message_received` | 助手回复完成 | `type`、`channel_id`、`session_id`、`timestamp`、`content` |

安全与投递语义：

- 配置了 `webhook_secret` 时附带签名头 `X-WeKnora-Signature: sha256=<hex(HMAC-SHA256(secret, raw_body))>`；
- URL 必须 HTTPS，出站请求走 SSRF 安全客户端（每次重定向重新校验，最多 5 跳），超时 5 秒，User-Agent 为 `WeKnora-Embed-Webhook/1.0`；
- 异步 best-effort 投递，失败仅记录日志、**不重试**；
- 前端也可通过 `POST /api/v1/embed/:channel_id/sessions/:session_id/events` 显式转发事件。

## 配置与接口参考

### 数据模型

`internal/types/embed_channel.go` 中的 `EmbedChannel` 是渠道的完整定义（表 `embed_channels`，软删除，`publish_token` 上有部分唯一索引）：

```go
type EmbedChannel struct {
    ID                     string         // UUID 主键
    TenantID               uint64         // 所属租户
    AgentID                string         // 绑定的 Agent（默认 builtin-quick-answer）
    Name                   string         // 渠道名称
    Enabled                bool           // 是否启用
    PublishToken           string         // 长效发布令牌，"em_" 前缀
    AllowedOrigins         JSON           // 允许的来源 Origin 列表（JSONB）
    WelcomeMessage         string         // 欢迎语
    RateLimitPerMinute     int            // 单 IP 每分钟限流（默认 30）
    RateLimitPerDay        int            // 渠道级每日限流（默认 10000）
    PrimaryColor           string         // 主题色
    PageTitle              string         // 页面标题
    HeaderTitleMode        string         // "channel" | "session"
    ShowSuggestedQuestions bool           // 推荐问题开关
    WidgetPosition         string         // 挂件位置
    AllowWebSearch         bool           // 允许联网搜索
    AllowFileUpload        bool           // 允许文件/图片上传
    DefaultLocale          string         // 默认语言
    WebhookURL             string         // 出站 webhook（HTTPS）
    WebhookSecret          string         // HMAC-SHA256 签名密钥
    ...
}
```

#### 渠道配置项

创建/更新渠道时（`internal/handler/embed_channel.go` 中的 `embedChannelRequest`）可配置：

| 配置项 | 类型 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `name` | string | — | 渠道显示名称 |
| `enabled` | bool | `true` | 渠道开关，关闭后所有公开接口拒绝访问 |
| `agent_id` | string | `builtin-quick-answer` | 绑定的 Agent，决定知识库范围与对话能力 |
| `allowed_origins` | string[] | — | **必填至少一项，填写嵌入宿主 A，不是 WeKnora 地址 B**。支持三种形式：完整 `http(s)://` Origin（不含路径、查询参数）、子域名通配 `*.example.com`（只匹配子域，不含 `example.com` 本身；未写端口时匹配任意端口）、全通配 `*`（`GIN_MODE=release` 时拒绝保存，仅供开发） |
| `welcome_message` | string | 空 | 打开挂件时的欢迎语 |
| `rate_limit_per_minute` | int | `30` | 单 IP 每分钟请求上限 |
| `rate_limit_per_day` | int | `10000` | 渠道级每日请求总量上限 |
| `primary_color` | string | — | 挂件主题色（CSS 颜色值，如 `#0052d9`） |
| `page_title` | string | 空 | 嵌入页浏览器标题 |
| `header_title_mode` | string | `channel` | 标题模式：`channel`（固定渠道名）/ `session`（随会话自动生成） |
| `show_suggested_questions` | bool | `true` | 是否展示推荐问题 |
| `widget_position` | string | `bottom-right` | `bottom-right` \| `bottom-left` \| `top-right` \| `top-left` |
| `allow_web_search` | bool | `false` | 访客侧是否允许联网搜索开关 |
| `allow_file_upload` | bool | `false` | 访客侧是否允许上传图片/文件 |
| `default_locale` | string | 空（跟随浏览器） | `zh-CN` \| `en-US` \| `ko-KR` \| `ja-JP` \| `ru-RU` |
| `webhook_url` | string | 空 | 事件回调地址，**必须为 HTTPS 且通过 SSRF 校验**（禁止内网/链路本地地址） |
| `webhook_secret` | string | 空 | webhook 签名密钥（API 响应中永不回显） |

渠道和绑定 Agent 均开启图片上传后，访客可在聊天输入框中粘贴截图，确认预览后发送，也可移除预览中的图片。粘贴与文件选择共用限制：JPEG、PNG、GIF、WebP，每张不超过 10 MB，每次最多 5 张。纯文本粘贴保持原有行为；剪贴板同时包含图片和文本时，按主聊天的方式仅添加图片。

### 管理 API（需登录鉴权）

由 `RegisterEmbedChannelRoutes`（`internal/router/routes_agent.go`）注册，支持 API Key 的 `ManageChannels` 能力：

| 方法 | 路径 | 权限 | 说明 |
| --- | --- | --- | --- |
| POST | `/api/v1/agents/:id/embed-channels` | Admin | 为 Agent 创建渠道 |
| GET | `/api/v1/agents/:id/embed-channels` | Viewer | 列出某 Agent 的渠道 |
| GET | `/api/v1/embed-channels` | Viewer | 列出租户全部渠道 |
| GET | `/api/v1/embed-channels/:channel_id` | Viewer | 渠道详情（含 `publish_token`） |
| PUT | `/api/v1/embed-channels/:channel_id` | Admin | 更新渠道配置 |
| DELETE | `/api/v1/embed-channels/:channel_id` | Admin | 删除渠道（软删除） |
| POST | `/api/v1/embed-channels/:channel_id/rotate-token` | Admin | 轮换 `publish_token`（旧 token 及所有已签发会话签名立即失效） |
| POST | `/api/v1/embed-channels/:channel_id/preview-session` | Viewer | 签发预览用短效会话 token（管理台预览挂件） |
| GET | `/api/v1/embed-channels/:channel_id/stats` | Viewer | 渠道会话统计 |

### 公开 API（匿名访问，Embed 鉴权）

由 `RegisterEmbedPublicRoutes` 注册在 `/api/v1/embed/:channel_id` 前缀下，全部经过 `middleware.EmbedAuth` 中间件（token 校验 + Origin 校验 + 限流）：

```go
embed := r.Group("/api/v1/embed/:channel_id", middleware.EmbedAuth(embedService, tenantService, redisClient))
{
    embed.POST("/exchange", embedHandler.ExchangeEmbedSession)
    embed.GET("/config", embedHandler.GetEmbedConfig)
    embed.GET("/suggested-questions", embedHandler.GetEmbedSuggestedQuestions)
    embed.GET("/chunks/:chunk_id", embedHandler.GetEmbedChunk)
    embed.POST("/sessions", embedHandler.CreateEmbedSession)
    embed.POST("/knowledge-chat/:session_id", embedHandler.EmbedKnowledgeChat)
    embed.POST("/agent-chat/:session_id", embedHandler.EmbedAgentChat)
    embed.GET("/messages/:session_id/load", embedHandler.EmbedLoadMessages)
    embed.POST("/sessions/:session_id/stop", embedHandler.EmbedStopSession)
    embed.POST("/sessions/:session_id/events", embedHandler.EmbedRelayWebhookEvent)
    // 消息推荐问题、MCP OAuth、工具审批、文件服务等路由略
    embed.GET("/files", newFileServeHandler(...))
}
```

#### 公开配置下发

`GET /api/v1/embed/:channel_id/config` 返回 `EmbedChannelPublicConfig`（`internal/types/embed_channel.go`）——只包含渲染挂件所需的展示与能力信息：

- 下发：`channel_id`、`name`、`display_title`（服务端按 `PageTitle → Name → AgentName → "AI Assistant"` 顺序解析）、`agent_id/agent_name/agent_avatar`、`knowledge_base_ids`、`welcome_message`、`primary_color`、`header_title_mode`、`show_suggested_questions`、`widget_position`、`allow_web_search`、`allow_file_upload`、`agent_web_search_enabled`、`agent_image_upload_enabled`、`default_locale` 等；
- **永不下发**：`publish_token`、`webhook_url`、`webhook_secret`。

### 端到端时序

```mermaid
sequenceDiagram
    autonumber
    participant Visitor as "访客浏览器"
    participant Host as "宿主页面 (weknora-widget.js)"
    participant Backend as "业务后端 (安全模式可选)"
    participant Iframe as "嵌入页 SPA (/embed/:channel_id)"
    participant API as "WeKnora API (/api/v1/embed/:channel_id)"
    participant Webhook as "站长 Webhook"

    Visitor->>Host: 加载页面, script 标签自动初始化
    Host->>Iframe: 创建 iframe (悬浮面板)
    Iframe-->>Host: postMessage "bootstrap_request"
    alt 安全模式 (data-token-endpoint)
        Host->>Backend: GET /weknora/embed-token
        Backend->>API: POST /exchange (Authorization: Embed em_...)
        API-->>Backend: "{ session_token: ems_..., expires_in: 1800 }"
        Backend-->>Host: "{ token: ems_... }"
    else 静态模式 (data-token)
        Note over Host: 直接使用页面内的 em_ token
    end
    Host-->>Iframe: postMessage "provide_token"
    Iframe->>API: GET /config (Authorization: Embed token)
    API-->>Iframe: "EmbedChannelPublicConfig (无任何密钥)"
    Iframe->>API: POST /sessions
    API-->>Iframe: "{ id, sig (HMAC-SHA256) }"
    Note over Iframe: session id + sig 存入 localStorage
    Visitor->>Iframe: 输入问题
    Iframe->>API: POST /agent-chat/:session_id (X-Embed-Session: sig)
    API-->>Webhook: 异步 POST message_sent (X-WeKnora-Signature)
    API-->>Iframe: SSE 流式回复
    API-->>Webhook: 异步 POST message_received
    Iframe-->>Host: postMessage "message_received"
```

### 安全要点小结

- **宿主白名单**：嵌入 HTML 设置渠道级 `CSP frame-ancestors`，限制所有祖先页面；iframe 内同源 API 正常放行。`allowed_origins` 为空时拒绝所有请求；`*` 仅开发模式可用；支持 `*.example.com` 子域名通配。同源管理端预览允许。
- **双 token 体系**：安全模式下 publish token 不出服务端，浏览器只持有 30 分钟短效 `ems_` token。
- **会话签名**：`X-Embed-Session` HMAC 签名把会话绑定到（渠道、会话、当前 publish token）三元组，轮换 token 即可全量吊销。
- **三层限流**：单 IP/分钟、渠道/分钟（20 倍单 IP、下限 120）、渠道/天，Redis Lua 原子实现。
- **Webhook SSRF 防护**：仅 HTTPS、内网地址拒绝、重定向逐跳校验、5 秒超时。

## 删除会话后回收生成文件

Embed 会话删除后，后台存储回收器自动清理无其他引用的生成文件，以及上传附件的源文件和解析图片。会话和消息仍保留软删除记录，文件回收后不能通过恢复记录找回文件。此策略也适用于升级前已经删除的 Embed 会话；普通 Web/IM 会话的生成文件保留策略不变。

回收复用现有的 10 分钟定时清理任务，不阻塞删除接口。每轮最多扫描 50 个仍有关联活跃资源的已删除 Embed 会话，产物按每页 200 条处理；超过 50 个会话时，后续轮次继续并循环重扫，存储或数据库失败将在后续轮次重试。共享引用释放后也会再次尝试回收，因此回收时间取决于积压量和存储可用性。

需要主动清理生成文件时，服务端也可调用：

```http
DELETE /api/v1/sessions/{session_id}/artifacts
X-API-Key: <本空间的 full-access API key>
```

管理端登录用户需要本空间 Admin 或 Owner 权限；Embed token、会话签名和仅含 `chat` capability 的 API key 不可调用。接口只接受本空间**已经删除的 Embed 会话**，其他情况返回 404。不要把 full-access key 放到访客浏览器。

每次最多处理 200 条产物记录。响应的 `data` 包括：

| 字段 | 含义 |
| --- | --- |
| `scanned` | 本批处理的产物记录数（含历史版本和墓碑） |
| `removed` | 本次成功删除的存储对象数 |
| `retained` | 仍有引用或无法安全确认归属而保留的对象数 |
| `failed` | 引用释放或存储删除失败的对象数 |
| `has_more`、`next_cursor` | 是否还有下一批；将游标作为 `?after=...` 参数继续调用 |
| `retry_cursor` | 本批出现失败时返回；用它重试当前批，空字符串表示首批 |

先重试失败批次，再推进下一批。墓碑保留原引用以支持重试，响应不会包含存储路径。已完成批次重复调用时，已删除而无法再解析的资源计入 `retained`，不能将该字段当作剩余文件总量。

回收会释放本会话消息的资源绑定，但分叉会话的未删除产物、知识库文档及其他资源绑定仍会保留文件。旧版未登记到资源目录、无法确认归属的产物 provider 路径仍会保留，不承诺对未知文件进行无条件删除。该手动接口仅处理生成文件；上传附件及解析图片由同一后台任务自动清理，仍被存活分叉会话引用的附件会保留。尚在排队或解析的未到期附件会等待解析结束，避免清理过程中产生新的孤立图片；过期记录仍由原到期机制兜底。物理删除失败时保留附件记录以支持重试。会话数据库记录不被物理删除；回收后不提供文件恢复能力。后续生成的新产物也会在循环扫描中被发现。

## 实现参考

以下路径均相对仓库根目录：

| 层 | 文件 |
| --- | --- |
| 数据结构 | `internal/types/embed_channel.go` |
| HTTP Handler | `internal/handler/embed_channel.go` |
| 渠道服务 | `internal/application/service/embed_channel.go` |
| 匿名会话/Token | `internal/application/service/embed_session.go` |
| Webhook 分发 | `internal/application/service/embed_webhook.go` |
| 鉴权中间件 | `internal/middleware/embed_auth.go` |
| 路由注册 | `internal/router/routes_agent.go`（`RegisterEmbedPublicRoutes` / `RegisterEmbedChannelRoutes` / 嵌入页 CSP 策略） |
| 宿主来源规则 | `internal/embedpolicy/origin.go` |
| 挂件加载器（SDK） | `frontend/public/weknora-widget.js` |
| 嵌入页 SPA 入口 | `frontend/src/embed-main.ts`、`frontend/src/composables/useEmbedBridge.ts`、`useEmbedChatSession.ts` |
| 数据库迁移 | `migrations/versioned/000060_embed_channels.up.sql` |
