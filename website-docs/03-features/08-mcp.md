# MCP（Model Context Protocol）集成

MCP 用于智能体与外部工具之间的连接。WeKnora 支持接入外部 MCP 服务，也提供独立 MCP Server 供其他客户端调用：

1. **WeKnora 作为 MCP 客户端**：在「工具箱 → MCP服务」中接入任意外部 MCP server（SSE / Streamable HTTP），其工具通过目录按需加载，供 Agent 在对话中调用。支持 API Key / Bearer / OAuth 2.0（含动态客户端注册与 PKCE，也可填写预注册客户端；支持以 JWT Bearer 断言代用户获取 token）三种认证策略、按工具粒度的启停与人工审批，以及会话内（in-conversation）OAuth 授权。
2. **WeKnora 作为 MCP Server**：在「设置 → 发布集成 → MCP Server」中为当前空间创建一个或多个 MCP 端点，每个端点有独立的令牌、知识库范围和工具清单，支持 Streamable HTTP 和 Bearer 请求头的客户端可直接连接，无需额外部署桥接进程；具体配置方式见下方说明。仓库 `mcp-server/` 目录下的 Python 服务是旧方案，已标记弃用。

接入外部服务可扩展 WeKnora 智能体的工具；运行 WeKnora MCP Server 可让外部客户端使用知识库检索、问答和管理能力。

**重排模型取决于调用的工具。** 接入外部 MCP 服务本身不需要配置 Rerank。智能推理 Agent 启用知识库范围和内置 `search_knowledge` 时，需在该 Agent 的模型设置里配置 Rerank。默认内置工具包含 `search_knowledge`。如果只使用外部 MCP，可将知识库范围设为「不使用知识库」，或在内置工具中取消勾选 `search_knowledge`。

外部客户端直连 WeKnora 内置 MCP Server 时，端点的 `search_knowledge` 和 `grep_chunks` 无需配置 Rerank。`ask` 调用端点配置的 Agent 或快速问答，沿用相应模式的模型设置。

空间 Admin 在侧边栏「工具箱 → MCP服务」新建服务（旧的「设置 → MCP 服务」链接会自动跳转到这里），填好连接后同步工具并写使用说明，再在智能体中选择所需服务。需要控制写入或外发操作时，可为相应工具开启人工审批，调用前会显示确认卡片。

<Screenshot
  src="/screenshots/mcp-services.png"
  caption="MCP 服务配置：连接外部工具服务与工具清单"
  hint="展示 MCP 服务列表、某个服务的配置表单（URL、认证方式）与连通性测试后发现的工具列表。" />

连接方式、认证配置和工具范围如下。

---

## 接入外部工具

MCP 管理页支持按服务名称和卡片显示的用途说明搜索。搜索忽略大小写，空格分隔的关键词需全部匹配；未填写用途说明时搜索服务描述。无匹配结果时可清空搜索。

新建服务分两步：

1. **连接配置**：填写名称和服务 URL，选择 SSE 或 Streamable HTTP 传输，并配置认证（无 / 自定义 Header、API Key / Token、OAuth 2.0）和超时、重试。也可以用「从代码导入」粘贴标准 `mcpServers` JSON 自动填表；只含 `command` / `args` 的 stdio 配置不支持。保存后可测试连接；OAuth 服务点「去授权」时会先自动保存，再按当前用户发起授权。
2. **工具与用途说明**：连接并拉取 Tools，系统会保存完整的工具描述和参数定义；再填写「使用说明」，说明服务用途、适用场景和关键约束。已同步工具后可点「AI 生成」，根据已启用的工具生成一段精简说明，检查后保存。工具列表中可逐个设置「启用工具」和「调用需审批」，修改即时生效，刷新目录不会覆盖这些设置。

模型先读取服务的使用说明，再按需加载具体工具，所以使用说明直接影响 Agent 能否选对服务。OAuth 服务按调用者分别授权。工具需要审批时，在对话中检查参数并确认；单独停用某个工具后，运行时不会执行该工具。WeKnora 的 MCP 客户端不支持 stdio 传输。

工具人工审批通过后，如果 OAuth 尚未授权或已经失效，对话会继续给出 OAuth 授权入口；工具审批与第三方授权是两个独立步骤。无需浏览器的调用者可使用 JWT Bearer 断言换取自身主体的 token，前提是上游支持该授权方式，详见 [OAuth API](../04-api/02-api-agent-mcp.md)。

### 示例：百智云浏览器的账户与资源管理

[百智云浏览器（Baizhi Cloud Browser，也即 CapyBrowser）](https://baizhibrowser.cloud/)
提供云浏览器账户校验、Session / Profile 管理等 MCP 工具。适用于希望在对话中查询和管理
云浏览器资源的用户，需要自行开通服务并取得 API Key；云浏览器运行费用与模型费用分别计算。

此连接由空间管理员配置。新服务可能被使用「全部 MCP 服务」的智能体发现；接入前先检查
这些智能体的使用范围，将服务只分配给获准使用该百智账户的智能体。共享此连接不等于
每位空间成员各有独立的百智账户，需要隔离时应分别配置获授权的账户和连接。

在「工具箱 → MCP服务」新建服务，通过「从代码导入」粘贴：

```json
{
  "mcpServers": {
    "baizhi-cloud-browser": {
      "type": "http",
      "url": "https://capybrowser.app.baizhi.cloud/mcp",
      "headers": {
        "Authorization": "Bearer <YOUR_CAPY_API_KEY>"
      }
    }
  }
}
```

将 `<YOUR_CAPY_API_KEY>` 替换为你自己的 Key。导入后核对传输为 Streamable HTTP，认证为
「API Key / Token」，请求头名称为 `Authorization`，密钥值为 `Bearer ` 加完整 Key。
`Bearer` 后有一个空格；不要只填 `Bearer`，也不要重复添加前缀。此表单不会自动展开
`${CAPY_API_KEY}` 等环境变量占位符。Key 会交给你部署的 WeKnora 后端，并在工具请求中
发送到百智云服务；不要把填过真实 Key 的配置放进公开文档或共享聊天。

保存后测试连接、同步工具，初次验证仅启用 `browser_auth_check`，暂时禁用其余工具。
填写使用说明，例如「仅在用户要求管理百智云浏览器资源时使用；先校验凭据，创建运行前
确认账户和费用，结束时停止本次创建的运行并核对释放状态」。在测试智能体中选中此服务，发送：

> 只调用一次 browser_auth_check，仅报告校验成功或失败，不复述账户详情，不创建浏览器运行。

发现工具或账户校验成功，仅表示连接可用。此 MCP 负责云资源管理；页面导航、点击等操作
需要另接兼容的 CDP 客户端。它不会自动把 WeKnora 的 BrowserSkill 或本地 Chrome 连接到云端。
若后续要创建运行，请先阅读[服务安装与生命周期说明](https://capybrowser.app.baizhi.cloud/docs/installation.md)，
逐项启用所需工具，并给创建、停止等操作开启「调用需审批」。

移除连接前，停止自己为本次任务创建的运行，并确认其状态为 `released`；停止失败时先保留
运行标识并通过百智控制台处理。禁用工具、删除 MCP 服务或关闭聊天均不会自动释放云运行。
仅做上述账户校验时无需创建或释放运行。

相关接入材料由 [ctcbyzx](https://github.com/ctcbyzx/baizhi-cloud-browser) 维护；
接入问题可到[反馈入口](https://github.com/ctcbyzx/baizhi-cloud-browser/issues)报告。

## 供外部客户端调用

在「设置 → 发布集成 → MCP Server」新建端点：填写名称、选择可访问的知识库（留空为全部）、勾选要暴露的工具，并按需指定 `ask` 使用的默认 Agent（留空时使用内置快速问答）和每分钟调用上限（默认 60 次）。创建后会一次性展示令牌和地址 `/mcp/<endpoint_id>`，页面给出 Cursor 可用的 `mcpServers` JSON、VS Code 专用的 `servers` JSON、Claude Code 的一行命令，以及 STDIO 备用配置。将 VS Code 选项卡中的 JSON 写入工作区的 `.vscode/mcp.json`；若已有配置，请将对应条目合并到现有 `servers` 对象中，保留其他服务。该配置使用 `type: "http"`、端点 URL 和 `Authorization` 请求头，无需桥接进程。Claude Desktop 需在自定义连接器中填写可访问的 HTTPS 地址，并在可用时选择「无需登录」和 Request headers；该请求头功能为有限开放的测试版，并非所有组织都可用。

仅支持 stdio，或无法使用原生 HTTP/Bearer 配置的客户端，可使用固定版本 `mcp-remote@0.15.1`。STDIO 示例在 `args` 中保留字面量 `Authorization:${WEKNORA_MCP_AUTH}`，完整的 `Bearer <token>` 填入对应服务的 `env.WEKNORA_MCP_AUTH`，避免将令牌直接写入命令参数。令牌仍保存在客户端配置中，请按凭证妥善管理。

`ask` 是同步调用，服务端时限默认 4 分钟，可用 `WEKNORA_MCP_ASK_TIMEOUT` 调整（Go duration，如 `10m`，也接受纯秒数，如 `600`）。客户端在请求 `_meta.progressToken` 中提供 token 后，服务端会立即发送进度通知，并在运行期间约每 15 秒发送一次 `notifications/progress`；不提供 token 时不发通知。进度通知是尽力发送，不能替代客户端或反向代理自身的超时配置；超时值只控制 WeKnora 服务端等待本次问答的时长。

使用自定义反向代理时，除 `/api/` 外，还需将 `/mcp/` 原路径转发到 WeKnora 后端，保留 `Authorization` 和 MCP 协议头，并关闭响应缓冲、为长连接设置足够的读写超时。仓库自带的 Nginx、Vite 开发及预览配置已包含该代理，可直接使用网站域名连接，无需另行暴露后端 8080 端口。若 MCP 对外地址与管理端域名不同（例如管理端位于额外认证之后、MCP 走独立域名），在 frontend 容器设置 `MCP_BASE_URL`，页面展示的地址和客户端配置会改用该地址。

<Screenshot
  src="/screenshots/mcp-server-endpoint.png"
  caption="发布集成 → MCP Server：端点创建完成后的地址、令牌与客户端配置"
  hint="新建端点后的结果页：一次性令牌与 /mcp/<endpoint_id> 地址、客户端配置与 Claude Code 命令；背景可见端点的知识库范围与四组工具勾选。" />

一个空间可以创建多个端点。例如给客服团队一个只开检索和问答、只看两个知识库的端点，给内容团队另一个开了写入工具的端点。令牌可随时轮换，端点可随时停用，删除端点后使用它的客户端立即断开。

端点暴露的工具按四组勾选，默认只开只读工具：

| 组 | 工具 | 说明 |
|---|---|---|
| 检索与阅读 | `list_knowledge_bases`、`search_knowledge`、`grep_chunks`、`list_documents`、`read_document` | 知识库参数同时接受 ID 或名称；`search_knowledge` 用 `mode`（hybrid / semantic / keyword）选择检索方式并可设 `limit`（默认 10，上限 30）；`grep_chunks` 保持大小写不敏感的正则语义：从模式里提取字面词作为关键词索引的检索词（没有关键词索引的库改用语义索引取候选），再逐条用正则校验，返回的分块都匹配该模式；不含任何字面词的模式（如 `^\d+$`）会被拒绝；`read_document` 无 `query` 时按 `offset` / `limit` 翻页；传入 `query` 时按空白分词，不区分大小写，同一分块必须包含所有词，顺序不限 |
| 问答 | `ask` | 只运行端点配置的默认 Agent（客户端不能自选 Agent；未配置时使用内置快速问答），服务端自动建会话，返回带引用的完整回答和 `session_id`，续聊时传回即可；不开启联网搜索 |
| Wiki | `wiki_search`、`wiki_read_page`、`wiki_index` | 只对开启了 Wiki 的知识库生效；`wiki_search` 的 `query` 保持原有的正则语义（大小写不敏感），不是合法正则的文本按字面匹配；`regex=false` 强制字面匹配，`regex=true` 要求合法正则 |
| 写入 | `add_document`、`update_document`、`delete_document` | 默认关闭；支持 Markdown 文本或 URL 导入 |

`search_knowledge` 可通过可选的 `knowledge_ids` 字符串数组限定文档范围，三种 `mode` 均支持。先用 `list_documents` 或搜索结果取得真实文档 ID，再传入这些 ID；文档过滤在召回和候选数截断之前生效，同库其他文档不会参与此次检索。省略该参数时沿用整库检索。传入时数组必须非空，且不能包含空白 ID；ID 两端空白会被去除，重复 ID 自动去重。

若同时传入 `knowledge_base_ids`，每个文档都必须属于所选知识库；仅检索这些文档，不会额外搜索所选库里的其他文档。不存在的文档、越权文档、与知识库选择冲突的文档或没有向量/关键词索引的文档都会返回错误，整次调用不会退回整库检索。共享知识库沿用端点授权和所属空间校验。

例如，假设 `list_documents` 已返回 `doc-a` 和 `doc-b`，`tools/call` 的参数可以写为：

```json
{
  "name": "search_knowledge",
  "arguments": {
    "query": "合同价格",
    "mode": "hybrid",
    "knowledge_ids": ["doc-a", "doc-b"],
    "limit": 10
  }
}
```

`search_knowledge` 的结构化结果 `results[].chunk_type` 和文本结果的 `chunk_type` 属性保留命中片段的原始类型，例如 `text`、`summary`、`image_ocr`、`image_caption` 或 `image_vector`。空字符串表示类型未知，不能据此认定为原文；客户端可据类型决定是否补读文档正文。

外部客户端可以直接用 `search_knowledge` 的 `structuredContent.results` 生成来源引用。文档分块包含 `knowledge_id`、`knowledge_title` 和 `chunk_id`，有原始文件名或解析定位时还分别返回 `knowledge_filename` 和 `source_locators`（例如 `[{"type":"pdf","page":3}]`）。定位取决于原始格式和解析器，缺少信息时省略相应字段。引用这些结果无需调用 `ask`。

现有 MCP 工具的返回结果会复用 REST/IM 的资源链接转换：正文、Wiki 内容以及结构化数据中的图片引用，都会在权限校验后转换为可直接访问的 HTTP(S) 链接，不需要新增工具或修改端点工具清单。`ask` 的 `references[].images` 保留图片 URL、caption 和 OCR 文本，文本引用列表也包含图片链接，避免正文摘要截断后丢失图片信息。

本地或私有存储请配置外部客户端可访问的 `APP_EXTERNAL_URL`，并确保反向代理转发 `/r/`。`resource://` 图片沿用有时效的 `/r/<token>` 链接；其他存储地址使用对应存储服务生成的 HTTP(S) URL。一次工具调用中同一资源只转换一次，返回链接不写回文档或会话记录。无法生成可访问链接时保留原引用，不中断文本结果。

生成链接前会重新检查端点知识库范围、共享权限、资源所属空间和有效文档绑定，沿用知识库图片预览的权限规则；未限定知识库的端点按调用者可查看的知识库判断，因此 `ask` 通过智能体检索到的共享知识库图片同样可以转换；原始上传文件不会因为出现在结果文本中就获得下载链接。已有绑定的历史存储路径可以转换。对于缺少图片绑定的历史文档，需要由有权限的管理员重新解析文档，完成后重新检索；不能仅凭可编辑的正文或 `image_info` 自动补授文件权限。

`read_document` 的 `offset` 是文档阅读顺序中从 0 开始的位置，不是 chunk index。无 `query` 时，`limit` 默认 20、最多 100，输出预算可能减少每页片段数。`query` 模式不使用 `limit`，每次最多返回 20 个匹配，并附加每个匹配前后各一个分块作为上下文，重叠上下文会去重，且受输出预算限制。返回 `truncated=true` 时，用响应中的 `next_offset` 作为下一次的 `offset`，并保留原 `query` 继续读取。

> **`grep_chunks` 的召回有上限。** 它基于索引取候选，每次最多 30 条，再用正则筛选，所以返回的每条都匹配模式，但不保证穷尽：库里存在的匹配也可能没进候选池。容易漏的情况有三类：`foo.*bar` 这类组合模式，候选按 foo、bar 的相关度排序，真正相邻出现的分块可能排不进前 30；`C++` 这类几乎只剩符号的模式，抽出的字面词只有 `C`，在索引里几乎没有区分度；没有关键词索引的库改用语义索引取候选，字面匹配更依赖运气。旧实现对 chunks 表做全表正则扫描，能保证"有就能找到"，但数据量大时代价过高，已经移除。需要在某篇文档里穷尽查找时，用 `read_document` 的 `query`，它会顺序扫完整篇文档。

工具实现直接复用 Agent 的原生工具（`internal/agent/tools/`），鉴权复用 API Key 的作用域模型：端点被换算成一把仅含 retrieve / chat / ingest 等能力、限定知识库范围的作用域，所以后端各服务对它的检查与对受限 API Key 完全一致。实现细节见下方内置 MCP Server 参考。

## 接入方式对照 {#两个方向的对照速览}

| 维度 | WeKnora 作为 MCP 客户端 | WeKnora 作为 MCP Server |
|---|---|---|
| 代码位置 | `internal/mcp/` + handler/service/repository + `internal/agent/tools/` | `internal/mcpserver/` + `internal/middleware/mcp_endpoint_auth.go` + `internal/handler/mcp_endpoint.go` |
| 协议库 | `github.com/mark3labs/mcp-go`（client） | `github.com/mark3labs/mcp-go`（server，Streamable HTTP，无状态模式） |
| 传输 | SSE、Streamable HTTP（stdio 因安全禁用） | Streamable HTTP；无法使用原生 HTTP/Bearer 时，可用 `mcp-remote@0.15.1` 作为 STDIO 备用配置 |
| 认证 | API Key / Bearer / OAuth 2.0（DCR + PKCE，token AES 加密、按 principal 隔离） | 入站 `Authorization: Bearer mcp_…`，每个端点独立令牌（SHA-256 存储，可轮换） |
| 安全控制 | 工具级人工审批、SSRF 校验、不可信输出前缀、DTO 级密钥隔离 | 端点级工具白名单（列表与调用双重校验）、知识库范围、每分钟限流、令牌只展示一次 |
| 消费者 | WeKnora Agent（对话中自动调用） | Claude Desktop / Cursor / Claude Code / VS Code Copilot 等任意 MCP 客户端 |

## 配置与实现参考

### MCP 客户端参考 {#第一部分-weknora-作为-mcp-客户端}

#### 总体架构 {#_1-1-总体架构}

MCP 客户端相关代码分布：

| 层 | 路径 | 职责 |
|---|---|---|
| 协议客户端 | `internal/mcp/client.go`、`types.go`、`errors.go` | 基于 `github.com/mark3labs/mcp-go` 封装 `MCPClient` 接口（Connect / Initialize / ListTools / CallTool / ListResources / ReadResource） |
| 连接管理 | `internal/mcp/manager.go` | `MCPManager` 缓存并复用连接，OAuth 服务按 principal 隔离连接 |
| OAuth | `internal/mcp/oauth_manager.go`、`oauth_lifecycle.go`、`oauth_state.go`、`oauth_tokenstore.go` | 授权码流程编排、token 生命周期与刷新、in-flight state 存储、token 持久化 |
| 数据模型 | `internal/types/mcp.go`、`internal/types/mcp_oauth.go` | `MCPService`、`MCPAuthConfig`、`MCPToolApproval`、`MCPOAuthClient`、`MCPOAuthToken`（含 AES 加密钩子） |
| HTTP 层 | `internal/handler/mcp_service.go`、`mcp_credentials.go`、`mcp_oauth.go`、`internal/handler/dto/mcp.go` | MCP 服务 CRUD、凭据子资源、OAuth 授权与审批解除接口；DTO 保证响应不泄露密钥 |
| 业务层 | `internal/application/service/mcp_service.go`、`mcp_tool_approval_service.go` | 服务增删改查、连接测试、凭据变更后的连接回收、审批策略 |
| 仓储层 | `internal/application/repository/mcp_service.go`、`mcp_oauth.go`、`mcp_tool_approval_repository.go` | GORM 持久化（`mcp_services` / `mcp_oauth_clients` / `mcp_oauth_tokens` / 工具审批表） |
| Agent 集成 | `internal/agent/tools/mcp_tool.go`、`mcp_oauth.go`、`internal/agent/approval/gate.go` | MCP 工具包装为 Agent Tool、人工审批门（Gate）、会话内 OAuth 等待 |

```mermaid
flowchart TB
    subgraph AgentLayer["Agent 引擎"]
        AR["ToolRegistry"]
        MT["MCPTool<br/>（internal/agent/tools/mcp_tool.go）"]
        GATE["approval.Gate<br/>（人工审批 / OAuth 等待）"]
    end
    subgraph MCPPkg["internal/mcp"]
        MGR["MCPManager<br/>（连接缓存，OAuth 按 principal 分键）"]
        CLI["mcpGoClient<br/>（mark3labs/mcp-go 封装）"]
        OM["OAuthManager<br/>（发现 + 动态注册 + PKCE）"]
        ORT["oauthRuntime<br/>（token 检查 / 带租约刷新）"]
        TS["managedTokenStore<br/>（per-principal token 存取）"]
    end
    subgraph Storage["持久化"]
        DB[("PostgreSQL<br/>mcp_services / mcp_oauth_clients / mcp_oauth_tokens<br/>（AES-256-GCM 加密密钥字段）")]
        RDS[("Redis<br/>OAuth state（TTL 10 分钟）<br/>审批跨实例 Pub/Sub")]
    end
    EXT["外部 MCP Server<br/>（SSE / Streamable HTTP）"]
    AS["OAuth 授权服务器"]

    AR --> MT
    MT -->|"NeedsApproval / RequestAndWait"| GATE
    MT -->|"GetOrCreateClient + CallTool"| MGR
    MGR --> CLI
    CLI -->|"tools/list, tools/call"| EXT
    CLI --> ORT
    ORT --> TS
    TS --> DB
    OM --> DB
    OM --> RDS
    OM -->|"authorize / token 交换"| AS
    GATE --> RDS
    MGR --> DB
```

#### 数据模型与传输方式 {#_1-2-数据模型与传输方式}

`internal/types/mcp.go` 定义的核心实体 `MCPService`：

```go
type MCPService struct {
    ID             string             `json:"id"                     gorm:"type:varchar(36);primaryKey"`
    TenantID       uint64             `json:"tenant_id"              gorm:"uniqueIndex:idx_tenant_name"`
    Name           string             `json:"name"                   gorm:"type:varchar(255);not null;uniqueIndex:idx_tenant_name"`
    Enabled        bool               `json:"enabled"                gorm:"default:true;index"`
    TransportType  MCPTransportType   `json:"transport_type"         gorm:"type:varchar(50);not null"`
    URL            *string            `json:"url,omitempty"          gorm:"type:varchar(512)"`
    Headers        MCPHeaders         `json:"headers"                gorm:"type:json"`
    AuthConfig     *MCPAuthConfig     `json:"auth_config"            gorm:"type:json"`
    AdvancedConfig *MCPAdvancedConfig `json:"advanced_config"        gorm:"type:json"`
    IsBuiltin      bool               `json:"is_builtin"             gorm:"default:false"`
    // ... StdioConfig / EnvVars / 时间戳 / 软删除
}
```

传输方式（`MCPTransportType`）：

| 传输类型 | 常量值 | 状态 | 说明 |
|---|---|---|---|
| SSE | `sse` | ✅ 支持 | Server-Sent Events；`client.NewSSEMCPClient` / OAuth 时 `client.NewOAuthSSEClient` |
| Streamable HTTP | `http-streamable` | ✅ 支持 | MCP Streamable HTTP；`client.NewStreamableHttpClient` / OAuth 时 `client.NewOAuthStreamableHttpClient` |
| Stdio | `stdio` | ❌ **禁用** | 出于安全原因（命令注入风险）在 `NewMCPClient`、`MCPManager.GetOrCreateClient`、`CreateMCPService`、`UpdateMCPService` 四处统一拒绝：`"stdio transport is disabled for security reasons"` |

> 注意：类型系统中仍保留 `MCPTransportStdio` 及 `StdioConfig`（`command` + `args`）字段，`mcp_tool.go` 中也有 stdio 的连接释放分支，但运行时创建 stdio 客户端的入口全部被拦截，实际可用的只有 SSE 与 Streamable HTTP。

高级配置 `MCPAdvancedConfig`（默认值来自 `types.GetDefaultAdvancedConfig()`）：`timeout` 30 秒、`retry_count` 3、`retry_delay` 1 秒。`timeout` 同时作用于 HTTP client 超时和 initialize 握手超时（`manager.go` 中 initialize 超时上限 60 秒）。Agent 单次工具调用默认有 60 秒窗口；服务的 `timeout` 大于 60 秒时会相应延长该服务的 CallTool 窗口，小于 60 秒则不缩短（`internal/agent/tools/mcp_tool.go` 的 `callToolTimeout`）。

#### 认证策略 {#_1-3-认证策略}

`MCPAuthConfig.AuthType` 定义四种策略（`internal/types/mcp.go`）：

| `auth_type` | 行为（`internal/mcp/client.go` 的 `applyAuthHeaders`） |
|---|---|
| `""`（none） | 无认证。向后兼容：若旧数据中存在 `api_key` / `token`，仍按历史行为注入对应 header |
| `api_key` | 注入 `<APIKeyHeader>: <APIKey>`，header 名默认 `X-API-Key`，可通过非密钥字段 `api_key_header` 定制 |
| `bearer` | 注入 `Authorization: Bearer <Token>` |
| `oauth` | 每用户（principal）OAuth 2.0 授权码流程，token 存于 `mcp_oauth_tokens`，详见 1.6 |

策略是**互斥**的——`applyAuthHeaders` 按 `AuthType` 只注入所选策略的 header（旧实现会把 api_key 与 bearer 同时发出）。`custom_headers` 属结构性配置，始终叠加且可覆盖策略 header。

**密钥加密存储**：`MCPAuthConfig` 实现了 `driver.Valuer` / `sql.Scanner`——写库时若配置了 `SYSTEM_AES_KEY`，`APIKey` 与 `Token` 会先做 AES-256-GCM 加密（带 `enc:v1:` 前缀）；读库时透明解密，解密失败（密钥丢失/轮换）时按「未配置」处理并打日志，绝不把密文当明文使用。

##### 动态请求头 {#mcp-dynamic-headers}

外部系统可以为一个工单或事件签发只对本次对话有效的访问令牌。使用 `auth_config.dynamic_headers` 后，WeKnora 在每次 `tools/call` 请求上直接附加凭据，模型无需从提示词中复制令牌。

```json
"auth_config": {
  "auth_type": "bearer",
  "dynamic_headers": [
    {"header": "X-Scope-Token", "source": "session_secret", "name": "scope_token", "required": true}
  ]
}
```

| 字段 | 说明 |
|---|---|
| `header` | 请求头名称 |
| `source` | 值的来源：`session_secret` 为调用方通过[会话密钥接口](../04-api/02-api-chat.md#session-secrets)写入会话的值；`builtin` 为 WeKnora 已知的调用者信息（见下文「内置值」） |
| `name` | `session_secret` 时为会话密钥名称（1–64 个小写字母、数字或下划线）；`builtin` 时为内置值名称 |
| `required` | 仅用于 `session_secret`。为 `true` 时，会话缺少该密钥则工具调用直接失败：不会请求审批，也不会联系服务器 |

创建（`POST /mcp-services`）或更新（`PUT /mcp-services/{id}`）服务时在 `auth_config` 中传入 `dynamic_headers`。一般更新时，省略字段或传入 `null` 会保留映射，传入列表会整体替换，空列表会清除。替换映射时建议同时传入读取服务时得到的 `updated_at` 作为 `expected_updated_at`：若服务在此之后已被他人保存，更新会返回 HTTP 409，而不会覆盖对方的修改。管理员可在服务详情中查看映射名称，响应不含凭据值。

**更换服务地址或传输方式会清除所有动态映射**，包括同次更新中提交的映射。请确认新的接收方可信，再单独更新映射。原会话中的密钥仍然保留。

审批只适用于当时的服务地址、传输方式、映射和工具定义。配置变化后，旧审批不能继续使用。若并发编辑返回 HTTP 409，请重新加载服务后再保存。携带动态请求头的请求不跟随重定向，SSE 公告的请求地址也必须与配置地址使用相同的协议、主机和端口。

通过控制台配置：在「工具箱 → MCP服务」新建或编辑服务，在「认证配置」中的「动态请求头」下点击「添加映射」，每行填写请求头名称并选择来源。来源为「会话密钥」时填写密钥名称，按需勾选「必需」；来源为「内置值」时从列表中选择调用者类型、调用者 ID、代为执行或对话 ID，然后保存。控制台只配置名称，会话密钥的值仍由发起对话的应用通过会话密钥接口写入；删除全部映射并保存即可清除。未改动映射时保存其他设置不会提交映射；改动映射或地址时若服务已被他人保存，对话框会载入最新的映射并提示检查后重新保存。服务器拒绝某条映射（如保留头或与固定头同名）时，对话框会说明原因并标出该行。更换地址或传输方式时，对话框会提示映射将被清除：先保存新地址，再重新添加映射并保存。内置服务不显示该项。

典型流程：

1. 管理员在 MCP 服务上配置映射。
2. 外部系统创建会话后调用 `PUT /api/v1/sessions/{id}/secrets/scope_token` 写入令牌。
3. 外部系统照常调用 `agent-chat`，提示词中不含令牌。
4. WeKnora 在请求审批前检查必需密钥，在每次实际发送工具请求前重新读取当前值。OAuth 授权、刷新或重连期间如果密钥已删除或过期，必需项缺失会阻止发送，可选项缺失则省略对应的请求头。

**内置值**

`source` 为 `builtin` 时，WeKnora 按调用者填入值，无需外部系统写入任何内容。调用者与 MCP OAuth 区分令牌所用的 principal 相同：embed 对话带有访客 ID 时指访客，否则指该次对话。

| `name` | 值 |
|---|---|
| `principal.type` | 调用者类型：`web_user`、`api_tenant`、`api_platform`、`api_external_user`、`im_user`、`embed_channel`、`embed_session`、`embed_visitor`、`embed_user`、`mcp_endpoint` |
| `principal.id` | 调用者 ID：网页用户为用户 UUID，外部用户为 `<空间 ID>:<外部用户 ID>`；没有访客 ID 的 embed 对话（`embed_session`）为 `<空间 ID>:<渠道 ID>:<会话 ID>`，其中包含会话 ID 原文。ID 只在同一类型内唯一，不同类型可能出现相同的 ID |
| `acting_via` | 代替调用者执行的主体，如 `automation:<id>`；用户亲自对话时为空，此时不附加该头 |
| `conversation.id` | 对话标识：由服务 ID 和会话 ID 派生的 32 位十六进制值，不是会话 ID 本身。同一对话的各轮保持不变；新对话、分叉出的对话和不同的服务各不相同。没有会话时不附加该头 |

委派给子智能体时，值仍为发起委派的用户，`conversation.id` 也沿用发起委派的会话；自动化任务中为自动化的所有者，并带有 `acting_via`。

要区分调用者，应同时映射类型和 ID，并以二者的组合作为键：

```json
"dynamic_headers": [
  {"header": "X-Caller-Type", "source": "builtin", "name": "principal.type"},
  {"header": "X-Caller-Id", "source": "builtin", "name": "principal.id"}
]
```

需要为同一调用者的不同对话分别保存状态时，再映射 `conversation.id`。

保存时的校验：请求头必须是合法的头名称；拒绝保留头（`Authorization`、`X-API-Key`、`Host`、`Content-Type` 等）、`Cookie` 与 `Mcp-` 前缀；拒绝与该服务的固定头（`headers`、`custom_headers`、`api_key_header`）同名（不区分大小写）以及重复映射；内置服务与 stdio 传输不支持；`builtin` 只接受上表中的名称，且不能设置 `required`。

**安全边界**

- 会话密钥只来自会话密钥接口，从不读取进入 WeKnora 的 HTTP 请求头。内置值来自 WeKnora 的调用者信息，其中部分 ID 由调用方通过请求头提供（见下文）。
- 只有会话所在空间中配置了映射的服务会收到对应的密钥；未映射的服务不受任何影响。
- 内置值标识调用者而不授予访问权限，因此共享智能体所属空间的服务也会收到；会话密钥不会发给其他空间的服务。外部用户 ID 和 IM 用户 ID 由对接方决定，可能是邮箱等个人信息，共享前请确认对方服务可以接收。
- 会话密钥是调用方自行选择的数据，不是身份声明；MCP 服务器不应把它当作用户身份。
- 内置值的可信程度取决于调用者类型。`embed_visitor` 的 ID 是浏览器通过 `X-Embed-Visitor` 提供的，任何人都可以伪造；`api_external_user` 在签名令牌模式下经过验证，在直传请求头模式下是 API 调用方自行声明的，而请求头中无法区分这两种模式。MCP 服务器不应把这两类 ID 当作已验证的身份，除非调用它的所有空间都使用签名令牌模式。
- 连接仍按服务共享，密钥只附加在单次请求上。使用协议会话（`Mcp-Session-Id`）的服务器会在同一连接上收到不同会话的请求，因此必须逐个请求读取这些头，不能把它们绑定到协议会话上。
- `tools/list`（包括调用前为读取工具定义所做的列举）从不携带动态请求头，因此工具目录不会因会话或调用者而不同。
- 请只映射到可信的 MCP 服务。服务会收到明文凭据，必须避免记录、转发和回显。WeKnora 不把密钥写入工具参数或审批记录。携带会话密钥的请求失败时会隐藏上游错误详情，检测到工具结果含会话密钥原文时会拦截整个结果。工具结果与错误信息常会包含调用者信息，因此内置值不在此隐藏与拦截范围内。此时工具可能已执行，请先确认执行状态。该检查无法识别上游对凭据的任意变换。
- 委派出的子智能体读取发起委派的会话的密钥（同一空间、同一归属人）；分叉出的新会话不继承。
- 使用来自其他空间的共享智能体时，它的 MCP 服务属于共享方空间，不会收到会话密钥；即使共享方映射了同名密钥也按未设置处理（`required` 时调用失败）。

Streamable HTTP 与 SSE 两种传输都在每次请求的 POST 上携带这些头。

#### 连接生命周期与 MCPManager {#_1-4-连接生命周期与-mcpmanager}

`internal/mcp/manager.go` 的 `MCPManager` 维护 `map[cacheKey]MCPClient` 连接缓存：

- **缓存键**（`cacheKey` 函数）：非 OAuth 服务按 `service.ID` 共享一条连接；OAuth 服务按 `service.ID + "\x00" + principal.StorageID()` **每个身份一条连接**，保证每个用户用自己的 token 连接。
- **GetOrCreateClient**：先查缓存（`IsConnected()` 才复用），未命中则 `NewMCPClient` → `Connect`（使用 manager 的长生命周期 context，SSE 需要持久连接）→ `Initialize`（受 timeout 限制）→ 存入缓存。OAuth 服务从 ctx 提取 `TenantID` 与 `MCPOAuthPrincipalFromContext`（embed 场景映射到 per-visitor principal）。
- **CloseClient(serviceID)**：断开并删除该服务的全部缓存连接——包括所有 `serviceID\x00principal` 形式的 per-principal OAuth 连接。凭据变更、服务禁用/配置变更、OAuth 授权完成/撤销后都会调用它强制下次重连。
- **后台清理**：每 5 分钟一轮 `removeDisconnectedClients()` 移除已断开的客户端。
- **会话失效自愈**：`client.go` 的 `checkErrorAndDisconnectIfNeeded` 识别服务器返回的 `"Invalid session ID"` / `"No active connection"`（SSE 与 Streamable HTTP 都用 `Mcp-Session-Id` 会话），主动断连使下次调用重建会话；`OnConnectionLost` 回调同理。

`Initialize` 握手中客户端标识为：

```go
ClientInfo: mcp.Implementation{ Name: "WeKnora", Version: "1.0.0" }
```

#### REST API 端点 {#_1-5-rest-api-端点}

路由注册在 `internal/router/router.go` 的 `RegisterMCPServiceRoutes`（均挂在 `/api/v1` 下）：

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| POST | `/mcp-services` | Admin+ | 创建 MCP 服务（URL 经 SSRF 校验 `secutils.ValidateURLForSSRF`） |
| GET | `/mcp-services` | Viewer+ | 列出当前空间的 MCP 服务（含 builtin） |
| GET | `/mcp-services/{id}` | Viewer+ | 服务详情（经 DTO 脱敏） |
| PUT | `/mcp-services/{id}` | Admin+ | 更新服务；主 PUT **忽略** `auth_config.api_key` / `auth_config.token`（打 deprecated 警告）与 `auth_config.client_secret`；`auth_config.client_id` 可在此设置或以空字符串清除 |
| DELETE | `/mcp-services/{id}` | Admin+ | 删除服务（软删除，先 `CloseClient`） |
| POST | `/mcp-services/{id}/test` | Admin+ | 连接测试：临时客户端 Connect + Initialize，并尝试读取工具与资源列表；读取失败且服务端声明支持该能力时返回失败结果，否则记录警告并按空列表继续。返回 `MCPTestResult`（含 `oauth_required` 标记） |
| GET | `/mcp-services/{id}/tools` | Viewer+ | 拉取 MCP 服务的工具列表 |
| GET | `/mcp-services/{id}/resources` | Viewer+ | 拉取 MCP 服务的资源列表 |
| PUT | `/mcp-services/{id}/credentials` | Admin+ | 写入 `api_key` / `token` / `client_secret` 凭据（见下） |
| DELETE | `/mcp-services/{id}/credentials/{field}` | Admin+ | 清除单个凭据字段（`api_key`、`token` 或 `client_secret`），幂等，成功返回 204 |
| GET | `/mcp-services/{id}/tool-approvals` | Viewer+ | 列出该服务的工具审批策略 |
| PUT | `/mcp-services/{id}/tool-approvals/{tool_name}` | Admin+ | 更新工具启停/审批：`{"enabled":bool,"require_approval":bool}`，至少一项 |
| POST | `/mcp-services/{id}/oauth/authorize-url` | Viewer+ | 发起当前用户的 OAuth 授权，返回 `authorization_url` 与 `authorization_attempt` |
| POST | `/mcp-services/{id}/oauth/assertion` | Viewer+ | 以 JWT Bearer 授权（RFC 7523）提交调用方签发的断言，为当前用户获取 token，无需浏览器；使用服务已有的 OAuth 客户端 |
| GET | `/mcp-services/{id}/oauth/status` | Viewer+ | 查询授权状态；带 `authorization_attempt` 参数时只认可本次授权流程 |
| DELETE | `/mcp-services/{id}/oauth/token` | Viewer+ | 撤销当前用户对该服务的 token，并回收连接 |
| GET | `/mcp-oauth/callback` | **公开** | 授权服务器回调（单次使用的 `state` 参数即鉴权），注册在 `/mcp-services` 组之外避免与 `:id` 路由冲突 |
| POST | `/agent/tool-approvals/{pending_id}` | Viewer+ | 审批/驳回一次待批的工具调用 `{"decision": "approve"\|"reject", "reason"?, "modified_args"?}` |
| POST | `/agent/mcp-oauth-resolutions/{pending_id}` | Viewer+ | 会话内 OAuth 完成后恢复被暂停的 Agent（`{"service_id", "decision": "authorize"\|"cancel"}`） |
| POST | `/agent/mcp-oauth-resolutions/{pending_id}/cancel` | Viewer+ | 主动跳过会话内 OAuth 提示 |

embed 渠道另有对应的会话级路由（`/embed/sessions/{session_id}/mcp-oauth-resolutions/...`、`/embed/sessions/{session_id}/mcp-services/{id}/oauth/...`，见 `internal/handler/embed_channel.go` 与 router.go）。

##### 凭据子资源（mcp_credentials.go）

密钥（`api_key` / `token` / 预注册客户端的 `client_secret`）**不走主 PUT**，而是走独立的 `/credentials` 子资源，`internal/handler/mcp_credentials.go` 的注释给出了三点理由：

1. 主 PUT body 从不携带密钥——在契约层面消灭「掩码值回写覆盖真实密钥」这类 bug；
2. 保存编辑弹窗（改 timeout / enabled 等）不可能误伤已配置的凭据；
3. 「是否已配置」的元数据随主资源返回（`MCPServiceResponse.Credentials` 的 `{"api_key": {"configured": bool}, "token": {...}}`），无需额外 GET。

PUT body 中字段为指针语义：**缺省 = 保留原值**，**空字符串 = no-op**（删除请用 DELETE），非空 = 替换。凭据变更成功后 `UpdateMCPCredentials` 会 `CloseClient` 回收连接，下次调用即用新凭据。响应侧由 `internal/handler/dto/mcp.go` 的 `MCPServiceResponse` 在**编译期**保证不含任何密钥字段（`MCPAuthConfigResponse` 不包含 `APIKey` / `Token` 字段）。

#### OAuth 2.0 授权全流程 {#_1-6-oauth-2-0-授权全流程}

当 MCP server 要求 OAuth（`auth_type: "oauth"`）时，WeKnora 实现了完整的授权码流程：**RFC 9728 / RFC 8414 发现 → RFC 7591 动态客户端注册 → Authorization Code + PKCE → token 加密持久化 → 带分布式租约的自动刷新**。token 按 `(tenant_id, principal_type, principal_id, service_id)` 维度隔离——同一服务，每个用户（或 embed 访客、IM 用户等 principal，见 `internal/types/principal.go`）都持有自己的 token。

##### 授权时序

```mermaid
sequenceDiagram
    autonumber
    participant B as "用户浏览器"
    participant FE as "WeKnora 前端"
    participant BE as "WeKnora 后端（OAuthManager）"
    participant ST as "State 存储（Redis / 内存，TTL 10 分钟）"
    participant AS as "OAuth 授权服务器"
    participant DB as "PostgreSQL（mcp_oauth_clients / mcp_oauth_tokens）"

    FE->>BE: "POST /mcp-services/{id}/oauth/authorize-url<br/>{redirect_uri, frontend_redirect}"
    BE->>AS: "元数据发现（AuthServerMetadataURL 或按 RFC 9728/8414 自动发现）"
    alt "该服务尚无已注册客户端"
        BE->>AS: "RFC 7591 动态客户端注册（client_name = WeKnora）"
        AS-->>BE: "client_id（可含 client_secret）"
        BE->>DB: "SaveClient：按（tenant, service）持久化，secret AES 加密"
    end
    BE->>BE: "生成 PKCE code_verifier/challenge 与随机 state"
    BE->>ST: "Put(state)：存 code_verifier、principal、service、frontend_redirect"
    BE-->>FE: "{authorization_url, authorization_attempt}"
    FE->>B: "弹窗打开 authorization_url"
    B->>AS: "用户登录并授权（携带 code_challenge）"
    AS->>BE: "302 GET /api/v1/mcp-oauth/callback?code=...&state=..."
    BE->>ST: "Take(state)：单次取出并删除（防重放）"
    BE->>AS: "token 交换：code + code_verifier（PKCE 校验）"
    AS-->>BE: "access_token / refresh_token / expires_in"
    BE->>DB: "TokenStore.SaveToken：按（tenant, principal, service）加密持久化"
    BE->>ST: "CompleteAttempt(state)：标记本次授权完成"
    BE->>BE: "CloseClient(serviceID)：回收旧连接"
    BE-->>B: "302 frontend_redirect#mcp_oauth_result=success"
    loop "前端轮询"
        FE->>BE: "GET /oauth/status?authorization_attempt=..."
        BE-->>FE: "{authorized: true, state: authorized}"
    end
```

##### 流程要点（对应源码）

- **发现与动态注册**（`internal/mcp/oauth_manager.go`）：`StartAuthorization` 先构造 `transport.OAuthHandler`（`AuthServerMetadataURL` 为空时由 mcp-go 依据 MCP URL 自动发现授权服务器）；服务配置了预注册客户端（`auth_config.client_id`）时直接使用它，否则若 `mcp_oauth_clients` 表中该 `(tenant, service)` 尚无客户端，调用 `h.RegisterClient(ctx, "WeKnora")` 做一次性 RFC 7591 注册并 `SaveClient` 持久化，之后所有用户复用同一 client_id。
- **PKCE**：`transport.GenerateCodeVerifier()` / `GenerateCodeChallenge()` / `GenerateState()`；`code_verifier` 是秘密，**只存服务端 state**（`internal/mcp/oauth_state.go` 注释明确禁止编码进 state 参数）。
- **State 存储**（`oauth_state.go`）：有 Redis 时写 `weknora:mcp_oauth_state:<state>`（支持 `WEKNORA_REDIS_NAMESPACE` 命名空间，回调可落在任意后端副本）；Lite 模式退化为带 GC 的内存 map。TTL 固定 10 分钟；`Take` 为**取即删**的单次消费。另存一份不含秘密的 `OAuthAttempt` 记录，`CompleteAttempt` 仅在 token 成功落库后置 `Completed=true`——因此新弹窗的授权状态查询（`status?authorization_attempt=`）**绝不会被历史 token 误判为已完成**。
- **回调**（`oauth_manager.go` 的 `CompleteAuthorization` + `internal/handler/mcp_oauth.go` 的 `Callback`）：回调路由公开无鉴权，靠单次 state 认证；由于浏览器收到重定向后 Gin 请求 ctx 即取消，token 交换用 `context.WithoutCancel + 60s` 超时（`oauthCallbackTimeout`）脱离请求生命周期。交换成功后 `CloseClientsAfterAuthorization(ctx, tenantID, serviceID, principal)` 回收当前授权主体的连接，以及同空间仍使用旧 client_id 的过期连接；其余用户的有效连接保留。注册信息读取失败时会保守清理该服务连接，请求已取消时仅清理当前主体，最后把结果编码在 URL fragment（`#mcp_oauth_result=success` / `#mcp_oauth_error=...`）重定向回前端。
- **重建 handler 的 CSRF 检查**：回调请求里 handler 是重新构造的，需 `h.SetExpectedState(state)` 重新灌入期望 state，mcp-go 的 CSRF 校验才能通过。

##### Token 的加密存储（oauth_tokenstore.go + types/mcp_oauth.go）

`mcp_oauth_tokens` 表模型 `MCPOAuthToken`：唯一索引 `(tenant_id, principal_type, principal_id, service_id)`；`AccessToken` / `RefreshToken` 通过 GORM 钩子 `BeforeCreate` / `BeforeSave` 做 AES-256-GCM 加密（`SYSTEM_AES_KEY`），`AfterFind` 解密，且两字段 `json:"-"` 永不出现在 API 响应中。`mcp_oauth_clients` 的 `client_secret` 同样加密。

`internal/mcp/oauth_tokenstore.go` 提供两层 TokenStore：

- `dbTokenStore`：实现 mcp-go 的 `transport.TokenStore`，授权/刷新成功后由 mcp-go 回调 `SaveToken` 落库（缺省 `TokenType` 补 `Bearer`，`ExpiresIn` 换算成 `ExpiresAt`）。
- `managedTokenStore`：运行时传输实际使用的包装——**`GetToken` 抹掉 `ExpiresAt`**，让 mcp-go 永远认为 token 未过期，从而禁用依赖库自身的自动刷新；刷新决策完全收归 WeKnora 的协调生命周期（否则会绕过跨实例租约，并把刷新失败折叠成笼统的 authorization-required）。

##### Token 刷新与跨实例租约（oauth_lifecycle.go）

每次 MCP 操作（Connect / Initialize / ListTools / CallTool / …）都经 `client.go` 的泛型包装 `oauthCall` 执行：

```go
// 操作前：ensureFresh(force=false) 预检；
// 操作 401：强制 ensureFresh(force=true) 刷新一次并重试一次；
// 其他错误不重试，避免网络歧义下重复触发工具副作用。
```

`oauthRuntime.ensureFresh` 的规则：

- 过期预判带 **30 秒 skew**（`oauthRefreshSkew`）：`ExpiresAt` 在 30 秒内到期即视为需刷新；但**无 refresh_token 的 token 用满真实有效期**，skew 不缩短其寿命。
- 过期且无 refresh_token → 删除 token 行并返回 `OAuthReauthorizationRequiredError`（需要用户重新授权）。
- 需要刷新时走 `refreshWithLease`：在 `mcp_oauth_tokens` 行上以 `refresh_lease_id` / `refresh_lease_until` 两列实现**数据库级刷新租约**（默认 45 秒，随 HTTP 超时上浮），`TryAcquireTokenRefreshLease` 用条件 UPDATE 抢占；抢不到的实例每 100ms 轮询，观察到 token 材料已被并发刷新者更新且未临期即直接复用——**多实例部署下同一 refresh_token 只会被消费一次**（refresh token 轮换安全）。
- 令牌端点返回 OAuth 错误码时，以错误码判断恢复方式。`invalid_grant`、`invalid_token`、`bad_refresh_token`、`expired_token` 需要重新授权；`invalid_client`、`unauthorized_client` 还会清除动态客户端注册。没有 OAuth 错误码时，令牌端点的 HTTP 400 和 401 分别按上述两种方式处理。临时故障保留令牌和客户端注册，服务恢复后可继续刷新。

`AuthorizationStatus` 把上述状态暴露为三态：`authorized`（当前可用）/ `refreshable`（已过期但有 refresh_token）/ `reauth_required`。

##### 「服务器要求 OAuth」的引导

若服务**未**配置 OAuth，但目标 MCP server 在握手时返回携带 RFC 9728 protected-resource 元数据的 401，`client.go` 的 `asOAuthRequired` 会把它包装成 `OAuthRequiredError`；`TestMCPService`（`internal/application/service/mcp_service.go` 的 `mcpTestFailure`）据此在测试结果中置 `oauth_required: true`，UI 引导用户把认证方式切换为 OAuth，而不是展示一个裸 401。注意：**不带元数据的裸 401 不会误导向 OAuth**（可能只是 API key 错了）。

##### 会话内 OAuth（in-conversation OAuth）

Agent 对话中调用 OAuth MCP 工具、而当前用户尚未授权时，不会直接失败（`internal/agent/tools/mcp_oauth.go`）：

1. `getOrCreateMCPClientWithOAuthRetry` 捕获 authorization-required 类错误（`isAuthorizationRequired`）；
2. 通过 `approval.Gate.RequestOAuthAndWait` 向前端 EventBus 发出 `EventMCPOAuthRequired` 事件（含 `pending_id`、服务与工具名、超时秒数），**阻塞等待**；等待时长取 Agent 配置的 `mcp_auth_wait_timeout`（`internal/types/custom_agent.go`），未配置时用 Gate 默认超时；
3. 用户在弹出的授权窗完成 1.6 的标准流程后，前端调用 `POST /agent/mcp-oauth-resolutions/{pending_id}`；handler（`mcp_oauth.go` 的 `ResolveMCPOAuth`）**先校验 `(tenant, principal, service)` 确实已持有 token** 才放行（否则 409），避免恢复后再次失败；用户也可 `cancel` 跳过；
4. 放行后 `CloseClient` + 重连重试一次原调用；超时/取消则以拒绝决议返回。
5. **非交互渠道**（IM 机器人等，ctx 带 `types.WithMCPOAuthNonInteractive` 标记）不会阻塞：`emitMCPOAuthRequiredNotice` 只发一条 `TimeoutSeconds: 0` 的通知事件，提示用户去 Web 控制台带外授权，Agent 跳过该工具继续。

#### 工具发现与 Agent 集成（mcp_tool.go） {#_1-7-工具发现与-agent-集成-mcp-tool-go}

Agent 启动时由 `internal/application/service/agent_service.go` 按 Agent 配置挑选 MCP 服务：

| `mcp_selection_mode` | 行为 |
|---|---|
| `all` | 注册租户下所有已启用的 MCP 服务（含 builtin） |
| `selected` | 只注册 `mcp_services` 列表指定的服务 |
| `none` | 不注册任何 MCP 工具 |
| 未设置（空字符串，默认） | 等同 `none`；编辑器也按 `none` 展示，需显式选择 `all` 或 `selected` 才会挂载 MCP 服务 |

生产默认使用持久目录与按需加载。没有历史工具需要恢复时，起始只向模型提供 `discover_mcp_tools` 和已授权服务的来源摘要；取得可用的完整定义后才同时暴露对应函数与 `call_mcp_tool`。不会把所有上游 schema 一次性发送给模型。

1. `PrepareMCPTools` 预读持久快照，不为预加载建立上游连接；缺少或过时目录会显示相应状态。运行期的目录补齐仍受权限与 OAuth 主体约束。
2. 模型通过 `list_tools` / `search` 定位，再 `describe` 获取完整工具定义与 `tool_ref`。列表摘要不能直接当作调用定义。
3. 已 describe 的工具在下一次模型请求前发布为普通函数；新 engine 可从会话历史恢复已用工具，也可经 `call_mcp_tool` 代理调用。
4. 执行时重新检查服务、主体、工具策略与参数 schema，再进入审批/OAuth/远端调用链。目录缓存不缓存权限决策。

函数名使用服务 ID 和原始工具名的稳定哈希后缀避免清洗后的碰撞；引用绑定具体 schema，定义变化后需重新读取。Schema 校验不访问外部 URL 或文件，审批修改后的参数也会校验。服务说明与工具结果按外部数据处理，不具有覆盖用户请求或扩大权限的效力。

Mention 只是优先选择，不改变 Agent 的 `all / selected / none` 范围。全量函数暴露保留为兼容路径，不是生产默认。

##### 工具调用失败与重试

远端工具可能已经执行操作，但响应在网络中丢失，或服务端在操作完成后返回错误。此时 WeKnora 会提示执行结果不确定，在同一次调用中不自动重复提交工具。请先在远端系统核实操作是否已完成，再决定是否重新调用；新调用仍按原有工具审批策略处理。

客户端尚未连接，或服务端因会话失效返回 HTTP 404 时，保留最多一次重连重试；请求取消后不发起该重试。OAuth 401 的刷新和重试仍按原有授权流程处理。

##### 持久目录的管理 {#mcp-tool-directory}

设置页先保存连接，再编辑使用说明、同步工具。已有目录可离线查看；连接或认证修改后旧快照标为 `stale`，需要刷新才能用于运行时，刷新失败不会用不完整目录覆盖上一份快照。

| 内容 | 保存位置与更新 |
| --- | --- |
| 人工使用说明 | `mcp_services.usage_instructions`；刷新不覆盖。`description` 仅作旧版兼容 |
| 上游说明、服务身份、完整 tools/schema | `mcp_metadata`；完整拉取成功后原子保存 |
| 单工具启用与审批 | `mcp_tool_approvals`；独立于目录刷新 |
| 目录隔离 | `(tenant_id, service_id, principal)`；静态认证同空间共享，OAuth 按有效授权主体隔离 |

`GET /mcp-services/:id/metadata` 只读缓存，未同步时 `data:null`；`POST /mcp-services/:id/metadata/refresh` 显式连接上游同步。静态认证刷新需要 Admin 或对应管理能力，OAuth 用户可刷新自己的授权目录。接口前缀为 `/api/v1`，见[MCP API](../04-api/02-api-agent-mcp.md)。

运行时 `list_tools(refresh=true)` 会重新拉取上游并尝试保存当前主体快照，不只是重读数据库。刷新有超时和目录大小限制，失败保留错误状态；不能把缓存成功解释为当前上游一定可达。升级前没有完整目录的服务，需要首次同步。

服务端重新部署后，已保存的目录还会在以下情况下自动按当前主体重新拉取，无需管理员逐一刷新（OAuth 目录按用户保存，管理员本来也无法代为刷新）：

| 触发 | 时机 |
| --- | --- |
| 本次调用所用连接在目录保存之后完成握手，且其 `serverInfo.version` 或说明与目录不同（目录未记录版本时也算一次） | 调用结果照常返回，后台重新拉取 |
| 调用被服务端以未知工具或参数无效拒绝（JSON-RPC `-32602`/`-32601`，或新版协议的本地「工具不在目录中」） | 在这次失败的调用内同步重新拉取；仅当该工具在新目录中缺失或参数结构不同时，错误信息才提示重新发现工具 |
| 读取的目录超过最长保存时间（`agent.mcp_directory_max_age_seconds`，默认 1 小时） | 本次使用已保存目录，后台重新拉取，下一次读取生效 |

重新拉取使用一条新连接完成握手和 `tools/list`：已有连接会一直复用，无状态服务端重新部署后旧连接仍保持打开，其握手信息是旧版本的。每个实例上，同一空间、服务和主体 5 分钟内最多拉取一次（失败也计入），并发触发合并为一次。重新拉取不会弹出 OAuth 授权，需要授权时直接放弃并保留原目录，失败也保留原目录；保存时间按开始拉取的时刻记录，与设置页刷新一致，因此较早开始的拉取不会覆盖较晚的结果。

#### 工具人工审批（issue #1173） {#_1-8-工具人工审批-issue-1173}

**审批粒度**：`(tenant_id, service_id, tool_name)` 三元组，一条 `MCPToolApproval` 记录 `enabled` 与 `require_approval`，分别决定工具是否可用和调用是否需审批。工具清单本身来自 MCP `ListTools`，该表只存覆盖项（`internal/types/mcp.go` 注释）。仓储层（`internal/application/repository/mcp_tool_approval_repository.go`）用 `ON CONFLICT (tenant_id, service_id, tool_name)` 原子 Upsert；`IsRequired` 查不到记录即视为不需要审批。

**审批流程**（`internal/agent/approval/gate.go`）：

```mermaid
flowchart LR
    A["Agent 调用 MCP 工具"] --> B{"Gate.NeedsApproval？<br/>（查 mcp_tool_approvals）"}
    B -->|"否"| E["直接执行 CallTool"]
    B -->|"是"| C["RequestAndWait：<br/>发 tool_approval_required 事件，阻塞"]
    C --> D{"用户在 UI 决定"}
    D -->|"approve（可带 modified_args）"| E2["以（可能被修改的）参数执行"]
    D -->|"reject"| F["返回失败：拒绝原因"]
    C -->|"超时（默认 10 分钟）"| F2["返回失败：approval timeout"]
    C -->|"请求取消"| F3["返回失败：request canceled"]
```

关键实现点：

- **阻塞与恢复**：`RequestAndWait` 生成 `pending_id`，向 EventBus 发 `EventToolApprovalRequired`（含工具名、参数 JSON、超时秒数），在内存 waiter 上等待；用户通过 `POST /agent/tool-approvals/{pending_id}` 传 `decision: approve|reject` 解除。审批放行后 `mcp_tool.go` 会**从 ApprovalCtx 重新派生完整的工具执行超时**（审批可能耗尽原 60 秒预算）。
- **参数修改**：approve 时可附 `modified_args`（必须是非 null JSON object，handler 侧显式拒绝 `"null"`），替换原始参数后执行。
- **鉴权**：Resolve 校验 tenant 与 session 属主（`ErrTenantMismatch` / `ErrUserMismatch`，空 userID 按不匹配处理，fail-close）；重复决议返回 `ErrAlreadyResolved`。
- **跨实例**：waiter 在发起等待的实例内存中；配置 Redis 时，落在其他副本的 Resolve 经 `weknora:mcp_approval:resolve` Pub/Sub 广播，属主实例投递决议并通过 per-pending 回复通道回 ack（3 秒窗口），使 HTTP 状态码跨实例仍准确；无 Redis 时退化为单实例（需 sticky session）。
- **超时与失败策略**：等待超时默认 10 分钟，可由 `config.Agent.ToolApprovalTimeoutSeconds` 配置。审批检查默认 **fail-close**——查询 DB 出错时按「需要审批」处理，可设 `WEKNORA_AGENT_TOOL_APPROVAL_FAIL_OPEN=true` 恢复旧的 fail-open 行为。

#### 单工具启停

在 MCP 服务的工具列表中可单独禁用某个工具，同时保留该服务的其他工具。缺省记录视为 enabled=true；禁用会影响运行时工具注册，调用时也再次检查，避免已打开会话继续调用被禁用工具。

`PUT /mcp-services/:id/tool-approvals/:tool_name` 接受 enabled、require_approval 中至少一个，未传的字段保持原值。关闭人工审批不等于禁用工具；对应[API 参考](../04-api/02-api-agent-mcp.md)。

#### 内置（builtin）MCP 服务 {#_1-9-内置-builtin-mcp-服务}

`mcp_services.is_builtin` 标记（migration `migrations/versioned/000017_mcp_builtin.up.sql` 引入）表示跨空间共享的内置服务：

- **可见性**：仓储层所有查询用 `tenant_id = ? OR is_builtin = true`（`internal/application/repository/mcp_service.go`），即 builtin 行对所有租户可见。
- **不可变**：`UpdateMCPService` / `DeleteMCPService` / `UpdateMCPCredentials` / `ClearMCPCredential` 对 builtin 行一律拒绝（"builtin MCP services cannot be updated/deleted/have credentials modified"）。
- **响应脱敏**：`dto.NewMCPServiceResponse` 对 builtin 服务额外剥离 `URL` / `Headers` / `EnvVars` / `StdioConfig` / `AuthConfig` 与 `Credentials` 元数据——这些字段可能暴露平台侧如何配置上游 provider，不能泄露给各租户。

代码中没有硬编码的 builtin MCP 预置清单。builtin 行可以由平台运营方直接在数据库中置备（`is_builtin = true`），也可以用下面的声明式配置文件 `config/builtin_mcp.yaml` 管理。

##### 声明式配置：`config/builtin_mcp.yaml` {#_1-9-1-builtin-mcp-yaml}

启动时（无论 `AUTO_MIGRATE` 取值）由 `mcp.LoadBuiltinServices`（`internal/mcp/builtin_services.go`）读取 `config/builtin_mcp.yaml`，或环境变量 `BUILTIN_MCP_CONFIG` 指定的路径，做法与 `builtin_models.yaml` 一致。文件不存在、为空或是目录时只记一行日志并跳过。仓库只附带带注释的模板 `config/builtin_mcp.yaml.example`；复制为 `config/builtin_mcp.yaml` 后，在 `docker-compose.yml` 中取消 `- ./config/builtin_mcp.yaml:/app/config/builtin_mcp.yaml:ro` 挂载行的注释。

**格式**：

```yaml
builtin_mcp_services:
  - id: example-server            # 必填，稳定不变：[a-z0-9][a-z0-9-]*，不超过 36 个字符（mcp_services.id 为 varchar(36)）
    name: Example                 # 必填，在 builtin 服务中唯一
    description: ""               # 可选
    usage_instructions: ""        # 可选，提供给模型的使用说明
    enabled: true                 # 默认 true；false 表示在所有空间隐藏
    transport: http-streamable    # sse | http-streamable（默认）；不支持 stdio，与 API 一致
    url: ${EXAMPLE_MCP_URL}       # 必填
    headers: {}                   # 可选，非敏感的静态请求头（明文存储）
    auth:
      type: none                  # none | api_key | bearer | oauth
      # api_key: ${EXAMPLE_API_KEY}              # type api_key
      # api_key_header: X-API-Key                # type api_key，默认 X-API-Key
      # token: ${EXAMPLE_TOKEN}                  # type bearer
      # client_id: ${EXAMPLE_CLIENT_ID}          # type oauth，可选：预注册客户端；留空则使用动态客户端注册（DCR）
      # client_secret: ${EXAMPLE_CLIENT_SECRET}  # type oauth，可选，必须与 client_id 同时填写
      # auth_server_metadata_url: ""             # type oauth，可选：固定元数据地址；留空则自动发现
      # scopes: ""                               # type oauth，可选：列表，或以空格/逗号分隔的字符串
    advanced: {}                  # 可选：timeout、retry_count、retry_delay，未填写的字段使用 API 默认值
```

字段对应 `types.MCPService`：`transport` → `TransportType`，`headers` → `Headers`，`auth.type` → `AuthConfig.AuthType`（`none` 存为空），其余 `auth` 字段对应 `AuthConfig` 的同名字段，`advanced` → `AdvancedConfig`。

**`${ENV}` 与密钥**：每个字符串字段在解析后从后端环境（`.env`）替换 `${NAME}`，因此环境变量的值不会改变 YAML 结构。密钥只能放在 `auth.api_key`、`auth.token`、`auth.client_secret`，设置 `SYSTEM_AES_KEY` 后它们加密存储；`headers` 始终明文存储，不要放任何密钥。

**校验**：以下条目记录告警并跳过（已存在的同 ID 行保持不变），不影响其他条目和启动：

- `id` 不符合格式，或 `id`、`name` 在文件中重复；
- `name` 为空，或 `url` 为空、仍含未解析的 `${...}`；
- `transport` 不是 `sse` / `http-streamable`，或 `auth.type` 未知；
- `api_key` / `bearer` 缺少对应的 `api_key` / `token`，或填写了 `client_secret` 却没有 `client_id`；
- URL 未通过与 API 创建相同的出站地址（SSRF）检查（`mcp.ValidateServiceOutboundURLs`），内网地址需加入 `SSRF_WHITELIST`。

**同步规则**：

- 按 `id` UPSERT 到 `tenant_id = 0`、`is_builtin = true`、`managed_by = 'yaml'`（PostgreSQL 迁移 `000138_mcp_services_managed_by`、SQLite `000054_mcp_services_managed_by` 新增 `managed_by` 列，不在 API 中返回），已软删除的行会被恢复。
- `managed_by` 不是 `yaml` 的行（手工置备的 builtin 行或 ID 冲突）一律不动，只记录告警。
- 内容未变的行不发 UPDATE：PostgreSQL 触发器 `trigger_mcp_services_updated_at` 会在每次 UPDATE 时刷新 `updated_at`，而连接缓存以 `updated_at` 为版本，无谓的更新会让每次重启都重建所有 builtin 连接。比较使用解密后的值。
- `url`、`auth_server_metadata_url` 或 `client_id` 变化时，删除 `(0, id)` 下保存的 DCR 客户端，下次授权重新注册。
- 从文件中移除的条目只置为 `enabled = false`，不删除，用户的授权会保留，重新加入后无需再次授权。
- 显式设置 `builtin_mcp_services: []` 会停用所有由 YAML 管理的服务。省略该字段或将其设为 `null` 时跳过同步。

**一次授权，所有空间可用**：builtin OAuth 服务的个人（`web_user`）令牌和 DCR 注册的客户端都存放在服务自己的租户（`tenant_id = 0`）下，由 `mcp.OAuthTokenTenant` 统一换算，覆盖运行时连接、`ReadDirectory` 重新列举、刷新与撤销。用户在任一空间授权一次，所有空间（包括共享 Agent 所在空间）都能使用；在任一空间撤销，所有空间同时失效。其他主体类型（IM、嵌入访客、API 调用方等）和空间自建服务仍按调用方租户存放令牌。

**共享的 DCR 客户端**：每个 builtin 服务在整个平台只注册一次客户端。并发首次授权时，客户端以「不存在才插入」写入（`SaveClientIfAbsent`），落败的一方改用已保存的客户端重建授权请求；刷新时遇到 `invalid_client` 只在保存的 `client_id` 仍是本连接使用的那一个时才删除（`DeleteClientIfMatches`），不会误删预注册客户端或别人刚注册的客户端。真正被吊销时，所有用户都需要重新授权。

**静态凭据的注意事项**：`bearer` / `api_key` 类型的 builtin 服务中，所有空间的所有用户都以同一个凭据访问上游，请只用于本就面向全体用户的只读或低权限凭据。

**前端**：「设置 → MCP 服务」的 **builtin** OAuth 卡片对所有角色显示当前用户的授权状态，以及「去授权 / 重新授权 / 撤销」按钮（`frontend/src/composables/useMcpOAuth.ts`）。授权不会保存服务本身，因此只读的 builtin 行也能授权；builtin 卡片不显示编辑按钮，撤销确认会说明对所有空间生效。空间自建的 OAuth 服务不在列表上显示这些按钮，仍在编辑抽屉中授权与撤销。

> **注意**：卡片根据 `auth_config.auth_type` 判断是否为 OAuth 服务，而当前 `dto.NewMCPServiceResponse` 对 builtin 行会剥离整个 `auth_config`。在保留 builtin 行非敏感 OAuth 字段的改动（PR #5688）合入之前，builtin OAuth 卡片不会显示授权按钮，用户可以通过对话中的授权卡片完成授权，该流程不受影响。

**挂载到 Agent**：builtin 服务不会自动挂载。Agent 把 `mcp_selection_mode` 设为 `selected` 并在 `mcp_services` 中列出 builtin 服务的 `id`，或使用 `all`。`id` 由运营方在配置中固定，因此 Agent 定义可在不同部署之间迁移。

**示例**（只使用环境变量名，不要在文件中写入真实地址或密钥）：

```yaml
builtin_mcp_services:
  # OAuth，预注册客户端（上游不支持动态注册，或只允许管理员预先注册的客户端）
  - id: team-chat
    name: Team Chat
    url: ${TEAM_CHAT_MCP_URL}
    auth:
      type: oauth
      client_id: ${TEAM_CHAT_CLIENT_ID}
      client_secret: ${TEAM_CHAT_CLIENT_SECRET}
      auth_server_metadata_url: ${TEAM_CHAT_METADATA_URL}
      scopes: ${TEAM_CHAT_SCOPES}          # 以空格分隔的用户级 scope

  # OAuth，动态客户端注册（DCR）+ 自动发现：不填任何客户端字段
  - id: docs-search
    name: Docs Search
    url: ${DOCS_SEARCH_MCP_URL}
    auth:
      type: oauth
      scopes: ${DOCS_SEARCH_MCP_SCOPES}    # 可选

  # 静态 Bearer 令牌（例如代码托管平台的个人访问令牌）：所有用户共用这一个令牌
  - id: code-host
    name: Code Host
    url: ${CODE_HOST_MCP_URL}
    auth:
      type: bearer
      token: ${CODE_HOST_MCP_TOKEN}

  # 请求头 API Key
  - id: metrics
    name: Metrics
    transport: sse
    url: ${METRICS_MCP_URL}
    auth:
      type: api_key
      api_key: ${METRICS_MCP_KEY}
      api_key_header: X-API-Key
```

---

### 内置 MCP Server 参考 {#第二部分-weknora-作为-mcp-server}

#### 协议兼容

内置 `/mcp/:endpoint_id` 同时支持 `2026-07-28` 与 `2025-11-25` 客户端，沿用同一个 URL、Bearer 令牌、工具白名单和知识库作用域。新版客户端通过 `server/discover` 发现能力，每个请求携带协议元数据与对应 HTTP 头；旧版客户端继续使用 `initialize`。浏览器预检允许 `Mcp-Method`、`Mcp-Name` 等协议请求头。新版发现及清单响应默认使用 `cacheScope=private`、`ttlMs=0`，不共享缓存受权限限制的目录。

调用白名单以外的工具返回 JSON-RPC `-32602`，工具不会执行；这与旧 SDK 返回工具结果 `isError=true` 的错误形状不同。知识库越权仍由原有作用域检查拒绝。

WeKnora 调用外部 MCP 服务时，由 `mcp-go v1.1.1` 按每个对端独立自动协商：先尝试新版发现，失败后尝试 legacy 初始化。忽略发现请求的旧服务最多增加约 5 秒探测等待；401/503 等探测失败也会尝试 legacy 初始化，两次失败则返回初始化错误。父请求取消或超时不会被标记为初始化成功。该协商不取决于调用 WeKnora 的客户端所用版本。

外部工具目录保留完整 JSON Schema；新版工具调用会按 schema 的 `x-mcp-header` 标注生成 `Mcp-Param-*` 请求头。目录刷新失败时不会用部分结果替换上一次完整目录的参数头定义，断开连接时清除这些定义。

#### 数据模型与管理 API

`mcp_endpoints` 表（PostgreSQL 迁移 `000102_mcp_endpoints`，SQLite `000022_mcp_endpoints`）每行一个端点：`tenant_id`、`name`、`description`、`enabled`、`token_hash`（SHA-256）、`token_hint`（前缀展示用）、`knowledge_base_ids`（空数组表示空间内全部）、`tools`（白名单）、`default_agent_id`（空为内置快速问答）、`rate_limit_per_minute`（默认 60，上限 6000）、`last_used_at`。类型定义在 `internal/types/mcp_endpoint.go`，工具目录在 `internal/types/mcp_endpoint_tools.go`。

管理接口挂在 `/api/v1/mcp-endpoints`，读取需 Viewer，变更需 Admin，API Key 需要 `manage_channels` 能力（字段与示例见[MCP API](../04-api/02-api-agent-mcp.md#mcp-server-端点)）：

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/mcp-endpoints` | 列表 |
| GET | `/mcp-endpoints/tools` | 工具目录（分组、默认勾选） |
| POST | `/mcp-endpoints` | 创建，响应含一次性 `token` |
| GET / PUT / DELETE | `/mcp-endpoints/:endpoint_id` | 详情 / 更新 / 删除 |
| POST | `/mcp-endpoints/:endpoint_id/rotate-token` | 轮换令牌，响应含新 `token` |

端点令牌是一个新的凭证，因此受限 API Key 只能创建、修改或轮换不超出自身权限的端点：端点的知识库必须在 Key 的知识库白名单之内（Key 有白名单时，端点不能留空，留空表示空间内全部），端点工具所需的能力（retrieve / chat / ingest 等）也必须是 Key 已有的，否则返回 403。

#### 请求链路

```mermaid
flowchart LR
    C["MCP 客户端"] -->|"POST /mcp/:endpoint_id<br/>Authorization: Bearer mcp_…"| A["MCPEndpointAuth<br/>（internal/middleware）"]
    A -->|"注入 tenant / principal /<br/>TenantAPIKeyScope / *MCPEndpoint"| S["mcp-go StreamableHTTPServer<br/>（internal/mcpserver）"]
    S -->|"tools/list"| F["ToolFilter：按端点白名单过滤"]
    S -->|"tools/call"| G["Guard：白名单 + 限流 + last_used"]
    G --> T["工具处理器：复用 internal/agent/tools<br/>SearchKnowledge / ReadDocument / ListDocuments / Wiki…"]
    G --> Q["ask：SessionService.AgentQA / KnowledgeQA<br/>同步收集 final_answer + references"]
```

- 公开路由 `/mcp/:endpoint_id` 注册在全局 Auth 中间件之前，与 embed 公开路由同级；`MCPEndpointAuth` 解析令牌后通过 `applyAuthSession` 写入租户、合成用户、`mcp_endpoint` principal，以及由端点换算出的 `TenantAPIKeyScope`（`types.MCPEndpointScope`），下游服务据此做知识库范围和能力检查。
- 全局只有一个 `MCPServer` 实例注册完整工具目录；`WithToolFilter` 按请求上下文里的端点过滤 `tools/list`，`WithToolHandlerMiddleware` 在 `tools/call` 再校验一次白名单并做每端点滑动窗口限流（Redis 优先，本地回退）。
- 传输使用 `WithStateLess(true)`，任意副本都能处理任意请求，客户端无需保持 `Mcp-Session-Id`。
- `ask` 工具的会话归属为 `mcp_endpoint:<tenant>:<endpoint>`，续聊时校验 `session_id` 属于同一端点；单次回答上限 4 分钟。
- 文档级工具（列表、阅读、写入）先用 `access.ResolveKB` 解析权限，再在知识库所属空间下执行，因此组织分享过来的知识库也能读写，且新建文档落在所有者空间。

#### 客户端配置示例

```json
{
  "mcpServers": {
    "weknora-docs": {
      "url": "https://your-weknora.example.com/mcp/<endpoint_id>",
      "headers": { "Authorization": "Bearer mcp_xxxxxxxx" }
    }
  }
}
```

Claude Code：

```bash
claude mcp add --transport http weknora-docs https://your-weknora.example.com/mcp/<endpoint_id> --header "Authorization: Bearer mcp_xxxxxxxx"
```

仅支持 stdio 的客户端：

```json
{
  "mcpServers": {
    "weknora-docs": {
      "command": "npx",
      "args": ["-y", "mcp-remote", "https://your-weknora.example.com/mcp/<endpoint_id>", "--header", "Authorization: Bearer mcp_xxxxxxxx"]
    }
  }
}
```

### Python MCP Server 参考（旧版，已弃用） {#第二部分-weknora-作为-mcp-server-mcp-server}

::: warning 已弃用
`mcp-server/` 下的 Python 服务是内置 MCP Server 之前的方案：每个进程绑定一把 API Key，只能访问一个空间，工具与 REST 接口一一对应。新部署请使用上面的内置 MCP Server；本节仅供仍在使用旧方案的用户参考，后续版本会移除该目录。
:::


`mcp-server/` 是一个独立的 Python 包，PyPI 名 **`tencent-weknora-mcp`**（当前 1.1.1，Python ≥ 3.10，依赖 `mcp>=2,<3`、`requests>=2.31.0`、`starlette`、`uvicorn`），核心实现在 `mcp-server/weknora_mcp_server.py`：`WeKnoraClient` 用 `requests.Session` 携带 `X-API-Key` 调 WeKnora REST API，`MCPServer("weknora-server", version="1.1.1")` 注册工具并通过所选传输对外服务。

::: warning 包名与 API 变更（v1.1.x）
- 官方包名是 `tencent-weknora-mcp`（由 Tencent/WeKnora 通过 Trusted Publishing 发布）；社区早期的 `weknora-mcp` 已不再使用。命令行入口仍是 `weknora-mcp-server` / `weknora-server`。
- 实现已迁移到 mcp 2.x 的高层 API：工具是加了 `@mcp.tool()` 装饰器的普通函数，入参 JSON Schema 由类型标注自动推导，描述取自 docstring，返回值自动序列化。旧的 `handle_list_tools()` / `handle_call_tool()` 分发写法已移除——扩展工具时只需新增一个带装饰器的函数。
- 阻塞式网络 I/O（`chat` / `agent_chat`）被投递到线程池执行，不阻塞 asyncio 事件循环。
:::

#### 安装方式 {#_2-1-安装方式}

以下命令与 `mcp-server/setup.py`、`pyproject.toml`、`Dockerfile`、`INSTALL.md` 一致：

**源码运行**：

```bash
cd mcp-server
pip install -r requirements.txt
python main.py            # 或 python run.py / python run_server.py
```

**从 PyPI 安装**（提供两个 console 入口 `weknora-mcp-server` 与 `weknora-server`）：

```bash
pip install tencent-weknora-mcp
weknora-mcp-server

# 或者不预装，直接用 uvx 运行
uvx --from tencent-weknora-mcp weknora-mcp-server
```

**本地开发安装**：

```bash
cd mcp-server
pip install -e .          # 开发模式；或 pip install .
weknora-mcp-server
```

**Docker**（`mcp-server/Dockerfile`，基于 `python:3.11-slim`，默认以 Streamable HTTP 传输启动并暴露 8000 端口）：

```dockerfile
ENV MCP_HOST=0.0.0.0
ENV MCP_PORT=8000
ENV WEKNORA_BASE_URL=http://app:8080/api/v1
EXPOSE 8000
CMD ["weknora-mcp-server", "--transport", "http", "--host", "0.0.0.0", "--port", "8000"]
```

运行容器时必须注入 `MCP_SERVER_AUTH_TOKEN`（HTTP 传输没有它会拒绝启动，见 2.3）。

三个入口脚本的分工：`main.py` 是功能最全的主入口（`--check-only` 环境检查、`--verbose`、`--transport/--host/--port`）；`run.py` 是转调 `main.sync_main` 的简化脚本；`run_server.py` 走 `weknora_mcp_server.run`（stdio 别名）。

::: tip stdio 传输下的诊断输出
stdio 传输把 stdout 当作协议通道，任何多余的 `print` 都会污染协议流，客户端会直接判定「启动失败」。因此入口脚本的所有诊断信息一律写 stderr（#2371）。自行封装启动脚本时务必遵守同样的约定。
:::

#### 环境变量 {#_2-2-环境变量}

均以 `weknora_mcp_server.py` / `upload_paths.py` 实际读取为准：

| 环境变量 | 默认值 | 说明 |
|---|---|---|
| `WEKNORA_BASE_URL` | `http://localhost:8080/api/v1` | WeKnora API 基础 URL |
| `WEKNORA_API_KEY` | 空 | 租户 API Key，以 `X-API-Key` header 发送 |
| `WEKNORA_CHAT_TIMEOUT` | `300` | chat / agent_chat 的 SSE 读超时（秒），非法值回退 300 |
| `WEKNORA_VERIFY_SSL` | `true` | 设为 `false` 关闭 SSL 证书校验（仅限自签名证书的开发环境） |
| `MCP_TRANSPORT` | `stdio` | 传输方式：`stdio` / `sse` / `http`（CLI `--transport` 优先） |
| `MCP_HOST` | `127.0.0.1` | 网络传输绑定地址 |
| `MCP_PORT` | `8000` | 网络传输绑定端口 |
| `MCP_SERVER_AUTH_TOKEN` | 空 | **SSE/HTTP 传输必填**的共享密钥；未配置时进程直接 `sys.exit(1)` |
| `MCP_ALLOWED_UPLOAD_DIRS` | 空 | 逗号分隔的目录白名单，限制 `create_knowledge_from_file` 可读取的本地路径 |

#### 传输方式与网络鉴权 {#_2-3-传输方式与网络鉴权}

`main()` 支持三种传输（优先级：`--transport` CLI 参数 > `MCP_TRANSPORT` 环境变量 > 默认 stdio）：

| 传输 | 端点 | 适用场景 |
|---|---|---|
| `stdio` | stdin/stdout 管道 | Claude Desktop、VS Code Copilot 等本地客户端（默认） |
| `sse` | `http://host:port/sse`（消息回传 `/sse/messages/`） | 旧版远程 MCP 客户端 |
| `http` | `http://host:port/mcp` | Streamable HTTP（MCP 2025-03-26 规范），默认以 `stateless_http` 运行 |

SSE 的消息回传路径由 `SSE_MESSAGE_PATH = "/sse/messages/"` 显式指定：迁移到 mcp 2.x 后默认路径与实际挂载点不一致，会让客户端初始化超时。

SSE 与 HTTP 传输由 `MCPAuthMiddleware`（ASGI 中间件）统一鉴权：客户端必须携带 `Authorization: Bearer <MCP_SERVER_AUTH_TOKEN>` 或 `X-MCP-Auth-Token` header，比较使用 `secrets.compare_digest` 防时序攻击，失败返回 401；`require_network_transport_auth` 确保网络传输在无 token 时根本起不来。

#### 暴露的 MCP 工具清单 {#_2-4-暴露的-mcp-工具清单}

共 31 个工具，对应 `weknora_mcp_server.py` 中带 `@mcp.tool()` 装饰器的函数（参数列 `*` 表示 required；`WeKnoraClient.update_knowledge_base` 方法存在但**未注册**为工具）：

**租户管理**

| 工具名 | 参数 | 说明 |
|---|---|---|
| `create_tenant` | `name`\*, `description`\*, `business`\*, `retriever_engines` | 创建租户；未指定检索引擎时默认 postgres 的 keywords + vector 双引擎 |
| `list_tenants` | 无 | 列出所有租户 |

**知识库管理**

| 工具名 | 参数 | 说明 |
|---|---|---|
| `create_knowledge_base` | `name`\*, `description`\*, `embedding_model_id`, `summary_model_id` | 创建知识库；默认 chunking：`chunk_size` 1000、`chunk_overlap` 200、分隔符 `["."]`、开启 multimodal |
| `list_knowledge_bases` | 无 | 列出当前租户自己的知识库 |
| `list_shared_knowledge_bases` | 无 | 列出通过组织/共享空间授权给当前租户的知识库 |
| `get_knowledge_base` | `kb_id`\* | 知识库详情 |
| `delete_knowledge_base` | `kb_id`\* | 删除知识库 |
| `hybrid_search` | `kb_id`\*, `query`\*, `vector_threshold`(0.5), `keyword_threshold`(0.3), `match_count`(5) | 向量 + 关键词混合检索；`kb_id` 支持 UUID **或名称**（`resolve_kb_id` 自动解析） |

**知识管理**

| 工具名 | 参数 | 说明 |
|---|---|---|
| `create_knowledge_from_file` | `kb_id`\*, `file_path`\*, `enable_multimodel`(true), `file_name` | 从服务器本地文件导入知识；`file_name` 可写成 `docs/spec/design.pdf` 这类带目录的名称，放入知识库对应文件夹；路径经 `upload_paths.resolve_upload_file_path` 校验（见 2.6） |
| `create_knowledge_from_url` | `kb_id`\*, `url`\*, `enable_multimodel`(true) | 从网页 URL 导入知识 |
| `create_knowledge_from_text` | kb_id、title、content 必填；tag_ids、status | 从 Markdown 建手工知识；status 默认 publish，draft 只保存 |
| `update_knowledge_from_text` | knowledge_id、content 必填；title、status | 更新手工 Markdown；title 空保留原标题，publish 重新索引，draft 保存草稿 |
| `list_knowledge` | `kb_id`\*, `page`(1), `page_size`(20), `folder_path`, `folder_scope` | 分页列出知识条目；`folder_path` 按文件夹过滤（`""` 为根目录） |
| `get_knowledge` | `knowledge_id`\* | 知识详情 |
| `delete_knowledge` | `knowledge_id`\* | 删除知识 |

**模型管理**

| 工具名 | 参数 | 说明 |
|---|---|---|
| `create_model` | `name`\*, `type`\*, `description`\*, `source`("local"), `base_url`, `api_key`, `is_default`(false) | 创建模型配置；`type` 为 KnowledgeQA / Embedding / Rerank |
| `list_models` | 无 | 列出所有模型 |
| `get_model` | `model_id`\* | 模型详情 |

**会话管理**

| 工具名 | 参数 | 说明 |
|---|---|---|
| `create_session` | `kb_id`\*, `max_rounds`(5), `enable_rewrite`(true), `fallback_response`, `summary_model_id`, `title`, `description` | 创建绑定知识库的聊天会话（内置 `embedding_top_k` 10、`keyword_threshold` 0.5、`vector_threshold` 0.7 等策略） |
| `get_session` | `session_id`\* | 会话详情 |
| `list_sessions` | `page`(1), `page_size`(20) | 列出会话 |
| `delete_session` | `session_id`\* | 删除会话 |

**对话**

| 工具名 | 参数 | 说明 |
|---|---|---|
| `chat` | `session_id`\*, `query`\*, `knowledge_base_ids`, `web_search_enabled`(false) | RAG 流水线（`/knowledge-chat/{session_id}`）：检索相关分块后由 LLM 总结；消费 SSE 流并拼装为 `{answer, references}`；强烈建议传 `knowledge_base_ids`（名称或 UUID） |
| `agent_chat` | `session_id`\*, `query`\*, `agent_id`\*, `knowledge_base_ids`, `web_search_enabled`(false) | Agent 流水线（`/agent-chat/{session_id}`）：Agent 自主调用工具；带预检——当 Agent 的 `kb_selection_mode` 为 `none` 或 `selected` 且无内置知识库、又未传 `knowledge_base_ids` 时，直接报出可用知识库清单而非后端的晦涩错误 |
| `list_agents` | `page`(1), `page_size`(50) | 列出当前租户可用的自定义 Agent |
| `get_agent` | `agent_id`\* | 按 UUID 或名称查看 Agent 完整配置（用于检查 `kb_selection_mode`） |

**分块管理**

| 工具名 | 参数 | 说明 |
|---|---|---|
| `list_chunks` | `knowledge_id`\*, `page`(1), `page_size`(20) | 列出知识条目的文本分块 |
| `delete_chunk` | `knowledge_id`\*, `chunk_id`\* | 删除分块 |

**Wiki（只读）**

| 工具名 | 参数 | 说明 |
|---|---|---|
| `wiki_search` | `kb_id`\*, `query`\*, `limit`(10) | 全文搜索 Wiki 页面（标题、slug、摘要、片段） |
| `wiki_read_page` | `kb_id`\*, `slug`\* | 按 slug 读取整页 Markdown、元数据与出入链 |
| `wiki_index_view` | `kb_id`\*, `limit`(50) | 按类型（entity / concept / summary 等）分组的结构化 Wiki 索引 |

便利特性：`resolve_kb_id` / `resolve_agent_id` 会把人类可读的名称（大小写不敏感）解析为 UUID，因此 `hybrid_search` / `chat` / `agent_chat` / `create_session` / `get_agent` 都同时接受名称与 UUID。名称解析会同时查自有知识库与共享知识库，共享库也能直接按名字引用；`resolve_agent_id` 允许非 UUID 形式的 Agent 标识。所有工具结果统一以格式化 JSON 的 `TextContent` 返回；异常被捕获并返回 `Error executing <name>: ...` 文本。

#### 在 Claude Desktop 等客户端中配置 {#_2-5-在-claude-desktop-等客户端中配置}

stdio 传输（Claude Desktop 的 `claude_desktop_config.json`）：

```json
{
  "mcpServers": {
    "weknora": {
      "command": "python",
      "args": ["/path/to/WeKnora/mcp-server/main.py"],
      "env": {
        "WEKNORA_BASE_URL": "http://localhost:8080/api/v1",
        "WEKNORA_API_KEY": "your-weknora-api-key"
      }
    }
  }
}
```

已从 PyPI 安装时，`command` 可直接写 `weknora-mcp-server`，或者用 `uvx` 免安装运行：

```json
{
  "mcpServers": {
    "weknora": {
      "command": "uvx",
      "args": ["--from", "tencent-weknora-mcp", "weknora-mcp-server"],
      "env": {
        "WEKNORA_BASE_URL": "http://localhost:8080/api/v1",
        "WEKNORA_API_KEY": "your-weknora-api-key"
      }
    }
  }
}
```

远程部署（Docker / `--transport http`）时，客户端连接 `http://<host>:8000/mcp` 并携带 `Authorization: Bearer <MCP_SERVER_AUTH_TOKEN>`。

顺带一提：WeKnora 主程序（第一部分）也可以作为 MCP 客户端接入这个 mcp-server——在「工具箱 → MCP服务」中新建 Streamable HTTP 服务指向 `/mcp` 端点，认证方式选「API Key / Token」，请求头名称填 `Authorization`，密钥值填 `Bearer <MCP_SERVER_AUTH_TOKEN>` 即可，从而让 WeKnora Agent 操作另一套 WeKnora 实例。

#### 文件上传路径安全（upload_paths.py） {#_2-6-文件上传路径安全-upload-paths-py}

`create_knowledge_from_file` 读取的是 **MCP server 进程所在机器**的本地文件，`mcp-server/upload_paths.py` 对路径做了防护：

- 拒绝空路径与含 `\x00` 的路径；`os.path.realpath` 规范化后必须是存在的普通文件；
- 白名单目录：`MCP_ALLOWED_UPLOAD_DIRS`（逗号分隔）显式配置时以其为准；未配置时，**网络传输（sse/http）默认只允许当前工作目录**（防远程调用者任意读盘），stdio 传输默认不限制（本地客户端本就拥有该机器权限）；
- `_path_within_root` 用 `os.path.commonpath` 做包含判断，防 `..` 与符号链接逃逸。

---
