# 网络搜索与网页抓取

网络搜索用于补充知识库之外的信息。智能体通过 `web_search` 查找结果，再通过 `web_fetch` 读取网页正文。可接入搜索服务，也可部署 SearXNG。

在「设置 → 网络搜索」选择提供商、填写凭据并测试连接，然后在智能体中选择该搜索配置。搜索结果数受智能体的最大结果数设置约束。

## 支持的搜索引擎

引擎在 `internal/container/container.go` 的 `registerWebSearchProviders` 中注册：

```go
registry.Add(infra_web_search.Spec{Type: "duckduckgo", Search: infra_web_search.NewDuckDuckGoProvider})
// ... google、bing、tavily、ollama、baidu、searxng、keenable、zhipu、exa、metaso、bocha 同上
registry.Add(infra_web_search.Spec{Type: "brave", Filters: true, Search: infra_web_search.NewBraveProvider})
registry.Add(infra_web_search.Spec{Type: "serply", Filters: true, Search: infra_web_search.NewSerplyProvider})
registry.Add(infra_web_search.Spec{
	Type: "deepseek", Search: infra_web_search.NewDeepSeekProvider, Fetch: infra_web_search.NewDeepSeekFetch,
})
registry.Add(infra_web_search.Spec{Type: "searchapi", Filters: true, Search: infra_web_search.NewSearchAPIProvider})
registry.Add(infra_web_search.Spec{Type: "webz", Filters: true, Search: infra_web_search.NewWebzProvider})
```

提供商类型决定调用流程：`Filters: true` 注册的引擎让 `web_search` 带上 `country` / `freshness` 参数；注册了 `Fetch` 的引擎由自身 API 读页，其余引擎使用本地读页。

| 引擎 | 源码文件 | 是否需要 API Key | 端点 | 备注 |
|------|---------|-----------------|------|------|
| DuckDuckGo | `duckduckgo.go` | 否 | HTML 抓取优先，API 兜底 | 免费；可配 `proxy_url` |
| Google | `google.go` | 是（还需 `engine_id`） | Google Custom Search API（官方 SDK `customsearch/v1`） | |
| Bing | `bing.go` | 是 | `https://api.bing.microsoft.com/v7.0/search`（硬编码） | |
| Tavily | `tavily.go` | 是 | `https://api.tavily.com/search`（硬编码） | |
| Ollama Web Search | `ollama.go` | 是 | `https://ollama.com/api/web_search`（硬编码） | 最多 10 条结果 |
| 百度千帆 AI 搜索 | `baidu.go` | 是 | `https://qianfan.baidubce.com/v2/ai_search/web_search`（硬编码） | |
| SearXNG | `searxng.go` | 否 | 租户自填 `base_url`（自托管实例） | 唯一允许自定义地址的引擎，需过 SSRF 校验 |
| Keenable | `keenable.go` | 可选 | `https://api.keenable.ai`（硬编码） | 无 Key 走公共限速端点，有 Key 解除限制 |
| 智谱搜索 | `zhipu.go` | 是 | `https://open.bigmodel.cn/api/paas/v4/web_search`（硬编码），默认引擎 `search_std` | |
| 秘塔 Metaso | `metaso.go` | 是 | `https://metaso.cn/api/v1/search` | extra_config.scope 选择资源范围，默认 webpage |
| Exa | `exa.go` | 是 | `https://api.exa.ai/search` | 默认 highlights，可用 extra_config.include_text 获取正文 |
| 博查 Bocha | `bocha.go` | 是 | `https://api.bochaai.com/v1/web-search` | extra_config.freshness、summary |
| Brave Search | `brave.go` | 是 | `https://api.search.brave.com/res/v1/web/search` | 支持按次传 country/freshness |
| Serply | `serply.go` | 是 | `https://api.serply.io/v1/search` | Google 结果；支持按次传 country/freshness（仅 pd/pw/pm/py） |
| DeepSeek | `deepseek.go` | 是 | `https://api.deepseek.com/v1/tools/search`、`/v1/tools/fetch` | 查询最多 128 字符；同时提供读页 API，`web_fetch` 与 `content=true` 改走 DeepSeek Fetch |
| SearchApi | `searchapi.go` | 是 | `https://www.searchapi.io/api/v1/search` | Google 结果（`engine=google`）；支持按次传 country/freshness（仅 pd/pw/pm/py） |
| Webz.io News Search | `webz.go` | 是（Webz API token） | `https://api.webz.io/api/news/context` | 新闻语义检索；返回命中片段与发布日期，支持来源国家和日期过滤 |

当前共注册 17 个引擎。

| 提供商附加配置 | 值 |
| --- | --- |
| Metaso scope | webpage（默认）、document、scholar、podcast、video、image |
| Exa include_text | 字符串布尔值，例如 `"true"`；默认不取正文 |
| Bocha freshness | noLimit（默认）、oneDay、oneWeek、oneMonth、oneYear |
| Bocha summary | 默认请求摘要；设为 `"false"` 时关闭 |
| Brave 按次过滤 | country/freshness 是 web_search 工具参数，见下文；与 Bocha 固定配置的字段取值不同 |
| Serply 按次过滤 | 同 Brave；country 映射为 Google 的 gl，freshness 只接受 pd/pw/pm/py，不支持日期区间 |
| SearchApi 按次过滤 | 同 Serply；country 映射为 Google 的 gl，freshness 映射为 time_period（last_day/last_week/last_month/last_year），不支持日期区间 |

### Webz.io 新闻搜索

在「设置 → 网络搜索」选择 **Webz.io News Search**，将 Webz 的 API token 填入 **API Key**。令牌按工作空间保存，通过 `Authorization: Bearer` 请求头发送；不放入 URL。账户需要 `api_news` 权限与可用额度。无需另外配置 MCP 服务。

原生提供商调用与 Webz 新闻 MCP 相同产品的 [REST 搜索 API](https://docs.webz.io/docs/webz/news-search-api)。查询最多 750 字符、100 个词；单次最多 100 条，智能体自身更小的结果上限仍然生效。搜索结果保留来源 URL，将匹配的 `chunk.text` 作为片段；`include_date` 开启时解析 `article.published_at`。片段不等于文章全文，`web_fetch` 继续使用本地网页读取器。

按次 `country` 过滤的是**新闻来源国家**（ISO-2，例如 `US`；省略或 `ALL` 不限制）。`freshness` 的相对区间和显式日期区间映射为 `filters.published_from` / `published_to`；Webz 的新闻索引仅覆盖滚动窗口，较长的区间不会扩展其历史覆盖。可用日期、索引范围、计费与其他筛选项以 [Webz 官方文档](https://docs.webz.io/docs/webz/news-search-api-filters) 为准。原生提供商暴露 WeKnora 通用的国家和时效筛选；需要语言、域名、情感等额外筛选时，可使用 Webz 的 MCP 服务。

除 SearXNG 外，所有引擎端点均硬编码、租户不可配置——这是防 SSRF 的第一道措施（源码注释：`Not configurable by tenants — prevents SSRF`）。

## 搜索引擎配置（Provider 实体）

每个工作空间可以创建多个搜索引擎配置实例（如 "Production Bing"、"Test Google"），存储为 `web_search_providers` 表的 `WebSearchProviderEntity`（`internal/types/web_search_provider.go`），Agent 按 ID 引用。参数结构 `WebSearchProviderParameters`：

| 名称 | 类型 | 默认值 | 说明 |
|------|------|--------|------|
| `api_key` | string | 空 | 搜索服务密钥，AES-GCM 加密落库；仅通过 `/credentials` 子资源修改，响应中从不返回 |
| `engine_id` | string | 空 | 仅 Google Custom Search 需要 |
| `base_url` | string | 空 | 仅 SearXNG：自托管实例地址；经 `utils.ValidateURLForSSRF` 校验，内网地址须加入 `SSRF_WHITELIST` |
| `proxy_url` | string | 空 | 可选出站 HTTP/HTTPS 代理（仅隧道流量，不替换 API 端点），同样过 SSRF 校验 |
| `extra_config` | map[string]string | nil | 提供商特定参数，如 Metaso scope、Exa include_text、Bocha freshness/summary |

CRUD 路由（`RegisterWebSearchProviderRoutes`，`internal/router/routes_infra.go`）：`/web-search-providers` 下的增删改查、`POST /test`（用未保存的参数试连）、`POST /:id/test`（测试已保存配置）、`PUT /:id/credentials` 与 `DELETE /:id/credentials/:field`，测试与写操作均需 Admin；另有 `GET /web-search/providers` 返回可用引擎类型目录。完整接口见[基础设施 API](../04-api/02-api-infra.md)。

## Agent 搜索与读页

`web_search` 负责发现来源，`web_fetch` 负责读取选中的页面。用户指定网页时可直接读页；用户要求外部或实时信息时可直接搜索。知识库是否需要检索取决于任务相关性与当前可用工具，不再强制先调用 `search_knowledge`。

```mermaid
flowchart TD
    A[Agent 需要外部信息] --> B[web_search query]
    B --> C[按当前租户与 providerID 调用搜索服务]
    C --> D[有效结果去重与数量限制]
    D --> E[标题、wN、域名、日期、搜索摘要]
    E --> F{证据是否充分}
    F -->|是| G[综合作答]
    F -->|否| H[web_fetch items]
    U[用户提供或页面发现的 URL] --> H
    H --> I[SSRF 安全 HTTP 请求]
    I --> J[HTML 提取 Markdown / 文本直接读取]
    I -->|需要动态渲染| K[Chromium 兜底]
    K --> J
    J --> L[分页面状态与字符范围]
    L -->|尚有相关内容| M[使用 next_offset 续读缓存快照]
    M --> L
    L --> G
```

### web_search

调用示例：

```json
{"query":"Python release notes","count":5}
{"query":"Rust release notes","country":"DE","freshness":"pw","content":true}
```

- `count` 指定结果数量，范围是 1 到当前 Agent 配置的最大结果数（最多 20）；省略时沿用现有 Agent 默认值。超出上限时截断到上限，并在模型可见的输出里附一句纠正提示，不会让整轮调用失败；小于 1 的取值返回参数错误。
- `country` / `freshness` 通过 Brave、Serply、SearchApi 与 Webz.io 提供商生效。地区接受两字母代码或 `ALL`，时效接受 `pd` / `pw` / `pm` / `py` 或 `YYYY-MM-DDtoYYYY-MM-DD`。省略 `country` 时不向 Brave 传该参数（Brave 自身默认 US）；显式 `ALL` 表示全球结果。Serply 与 SearchApi 的 `country` 映射为 Google 的 `gl`（省略或 `ALL` 时不传 `gl`，由 Google 决定地区），`freshness` 只接受 `pd` / `pw` / `pm` / `py`（SearchApi 映射为 `time_period`）。其它提供商的 `web_search` schema 不包含这两个参数，工具说明会提示模型把地点和时间范围写进查询词；搜索服务层若收到这些过滤仍返回错误，不会静默忽略。参数取值参见 [Brave 官方 API 文档](https://api-dashboard.search.brave.com/api-reference/web/search/get)。
- `content` 默认关闭。设为 `true` 时，并行抓取前 3 条结果的正文（整批 15 秒预算，每页最多 5,000 字符摘录）；其余结果保留搜索摘要，需用 `web_fetch` 继续读页。抓取失败仍保留摘要；完整正文地址通过 `full_output_path` 返回。搜索和独立 `web_fetch` 共用本轮快照，短超时不会取消正在进行的共享抓取。
- Brave 的相对 `age` 与 SearchApi 的 `date` 原样保留，避免把“2 days ago”伪造为精确发布日期。
- 去除空查询、无效 URL、重复结果；最大结果数来自 Agent 配置，上限 20。
- Agent 搜索不做 RAG 压缩（`WebResultCompressor`），不创建临时知识库，不依赖嵌入/重排模型或 Redis 临时状态。聊天快速回答管线的 RAG 压缩配置仍由原管线处理。
- 模型输出包含标题、域名、可用日期与 wN 页面 ID。摘要与 provider content 标为未经页面验证的搜索证据；每段最多 1,500 字符，整批证据预算 16,000 字符。

### web_fetch

调用示例：

```json
{"items":[{"url":"w1"},{"url":"https://example.com/guide","limit":4000}]}
```

- 接受已知的 wN 页面 ID，也接受用户提供或页面中发现的 HTTP(S) URL。短 ID 在模型上下文边界还原，UI 与持久化结果保留真实 URL。
- 已移除 `prompt` 参数，工具 schema 仅暴露 `url`、`offset`、`limit`。不再调用第二个模型进行摘要，主 Agent 直接分析网页正文。
- HTML 先用 Readability 提取正文；成功时直接转换完整提取结果，失败时才回退到 main/article/body，避免二次选择内部 `.content` 节点丢失相邻段落。转为 Markdown 后，保留标题、段落、链接、表格和代码。相对链接以最终 HTTP URL 解析；嵌入资源不会自动下载。
- 纯文本、Markdown、JSON/XML 直接读取，避免把 `<...>` 当 HTML 丢掉。二进制格式明确报告 `unsupported_content`。
- HTTP 优先，现有 Chromium 动态页面兜底保留。网络请求继续经过共享 SSRF 校验、安全客户端与 DNS pinning。
- 当前搜索引擎自带读页 API（目前为 DeepSeek）时，`web_fetch` 与 `web_search` 的 `content=true` 改由该 API 读取。URL 发出前同样经过 `utils.ValidateURLForSSRF`，内网地址不会转发给第三方；DeepSeek 拒绝 API Key 时返回 `provider_auth_failed`。引擎配置无法加载时退回本地读页。
- 每批最多 8 项；相同规范 URL、offset、limit 去重。各项独立返回 `success` / `failed` / `skipped`，部分失败保留成功正文。
- `offset` 是从 0 开始的 Unicode 字符偏移，`limit` 默认及上限均为 8,000。批次按输出预算分配正文空间，返回 `offset`、`returned_chars`、`content_length`、`truncated`；有剩余内容时返回 `next_offset`。
- 使用同一 URL 与 `offset=next_offset` 续读。内存缓存最多 8 个页面快照，仅用于本次运行的字符续读；快照被淘汰后可通过返回的 `full_output_path` 继续读取同一份完整正文，不必重新抓网页。旧式字符续读在缓存失效时返回可重试的 `snapshot_expired`（从 offset 0 重抓，或改用 `read_file`），避免拼接不同版本页面。同一批里的续读会等首次抓取完成。
- 抓取后将完整 Markdown 保存到会话所属租户的文件存储，返回 `web://...` 格式的 `full_output_path`。`read_file` 可跨轮读取这些文件，无需启用沙箱。正文与生成它的 assistant 消息绑定，读取检查租户、会话所有者、会话、消息和网页专用绑定；普通附件不能作为网页读出。删除消息或会话后不可访问，存储保留策略与现有软删除消息附件一致。
- 保存失败不会丢弃已经抓到的正文：结果包含 `storage_error`，此时续读仅限本轮内存缓存。单个保存的 Markdown 上限 8 MiB。
- `read_file` 的 `offset` 是从 1 开始的行号，`limit` 最多 2,000 行，网页读取最多 50 KiB，并继续受 Agent 输出预算约束。遇到超长单行时返回 `next_offset` 和 `next_line_offset`，使用 `offset` 加 `line_offset` 续读原行；这样无沙箱 Agent 也不需要执行 shell。
- Agent 单页下载上限 2 MiB，超限报告 `body_too_large`，不会把静默截断的 HTML 冒充完整页面。请求超时默认 3 分钟（`WEKNORA_WEB_FETCH_TIMEOUT`，HTTP 与 chromedp 共用这一预算），Agent 抓取接受 HTTP 2xx 响应。
- 失败继续返回稳定错误码与可重试标记。临时失败可合理重试；永久失败可选择其他相关来源，证据不足时说明缺口。一次整批失败不会强制终止研究，也不能视为验证成功。
- 关闭联网时，无论旧 `allowed_tools` 是否列出这两个工具，运行时均不注册。失败网页不再作为成功网页引用展示。

共享抓取器的快速回答路径继续使用 `NewPipelineFetcher`：15 秒超时、100 KiB 下载上限、HTTP-only 与原纯文本抽取。

## docker/searxng 的角色

SearXNG 是自托管的元搜索引擎（聚合上游多个引擎），WeKnora 把它作为**免 API Key 的默认可选搜索后端**打包在 `docker-compose.yml` 的 `searxng` / `full` profile 中：

- `docker/searxng/settings.yml`：关键定制包括 `search.formats` 开启 `json`（WeKnora 后端走 `/search?format=json`）、`server.limiter: false`（关闭 IP 限流，否则后端会被节流；若公开部署需重新开启并配置放行名单）、`secret_key` 由入口脚本以 `SEARXNG_SECRET` 环境变量替换。
- `searxng-init` 辅助容器先把模板复制进独立 volume，避免 SearXNG 入口脚本原地 sed 修改把解析后的密钥写回仓库工作区。
- 宿主机端口由 `SEARXNG_PORT`（默认 8888）和 `SEARXNG_BIND`（默认 `127.0.0.1`）控制。不要把 `SEARXNG_PORT` 设成与 `APP_PORT`（默认 8080）相同：Linux 上两者同时发布同一端口时，访问 `localhost:8080` 可能先命中 SearXNG，登录接口会返回 SearXNG 的 HTML 404。
- 应用容器默认把 `searxng` 主机名并入 SSRF 白名单：`SSRF_WHITELIST_EXTRA=searxng,qdrant,...`，因此租户配置 `base_url: http://searxng:8080` 开箱即用。
- 客户端超时 12s（`defaultSearxngTimeout`），略高于 SearXNG 的 `outgoing.max_request_timeout: 10.0`，让上游慢引擎表现为 SearXNG 侧错误而非客户端取消。`ValidateSearxngBaseURL` 在"保存"与"使用"两处共享，保证配置校验一致。

## 实现与扩展参考

### 出站请求的 SSRF 防护

`internal/infrastructure/web_search/proxy.go` 的 `NewSearchHTTPClient` 为所有引擎构造统一的安全 HTTP 客户端：

- `DialContext` 使用 `utils.SSRFSafeDialContext`（拨号时校验目标 IP，防 DNS rebinding）；
- 重定向逐跳经 `ssrfSafeRedirect` 复验 `ValidateURLForSSRF`，超过最大跳数直接失败；
- 显式 `proxy_url` 需通过 SSRF 校验，未配置时回落 `ProxyFromEnvironment`。

开启 `SSRF_DNS_WHITELIST_ONLY` 后，搜索服务域名、SearXNG 主机名，以及 `web_fetch` 要读取的网页域名都必须写入 `SSRF_WHITELIST`，否则在 DNS 查询前即被拒绝，详见[配置参考](../01-getting-started/04-configuration.md)。

### 接口抽象

搜索能力由两层接口定义（`internal/types/interfaces/web_search.go`）：

```go
// 引擎驱动实现的端口
type WebSearcher interface {
    Search(ctx context.Context, req types.WebSearchRequest) ([]*types.WebSearchResult, error)
}
type WebFetcher interface {
    Fetch(ctx context.Context, pageURL string) (*types.WebPage, error)
}

// 解析后的客户端：绑定一个已保存的 provider 和租户策略（超时、黑名单、代理）
type WebClient interface {
    WebSearcher
    WebFetcher
    Capabilities() types.WebSearchCapabilities
}

type WebSearchService interface {
    Resolve(ctx context.Context, providerID string) (WebClient, error)
}
```

RAG 压缩独立为 `WebResultCompressor`，不属于搜索服务。

`internal/infrastructure/web_search/registry.go` 维护 **provider 类型 -> Spec（工厂函数 + 能力声明）** 的注册表，实例按租户参数在调用时创建：

```go
type Spec struct {
    Type    string
    Filters bool          // 是否接受 country / freshness
    Search  SearchFactory
    Fetch   FetchFactory  // 可选；为空时使用本地读页
}

func (r *Registry) Add(spec Spec)
func (r *Registry) NewSearcher(providerType string, params types.WebSearchProviderParameters) (interfaces.WebSearcher, error)
```

### 如何新增一个搜索引擎

1. 在 `internal/infrastructure/web_search/` 新建 `<engine>.go`，实现 `interfaces.WebSearcher`，并提供工厂函数 `func New<Engine>Provider(params types.WebSearchProviderParameters) (interfaces.WebSearcher, error)`；官方端点应硬编码为常量，HTTP 客户端用 `NewSearchHTTPClient(timeout, params.ProxyURL)` 构造。
2. 在 `internal/types/web_search_provider.go` 增加 `WebSearchProviderType` 常量。
3. 在 `internal/container/container.go` 的 `registerWebSearchProviders()` 中追加 `infra_web_search.Spec{Type: "<engine>", Search: infra_web_search.New<Engine>Provider}`；支持过滤条件时设 `Filters: true`，有自带读页 API 时设 `Fetch`。
4. 如需密钥/额外参数校验，在 web search provider service 的参数校验分支中补充（参考 `ValidateSearxngBaseURL` 的共享校验模式），并为前端 `GET /web-search/providers` 目录补充展示信息。
5. 参考 `searxng_test.go` / `zhipu_test.go` 用 `httptest` 模拟上游编写单测。
