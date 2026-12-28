# 总体架构

WeKnora 由 Web 前端、Go 主服务和 Python 文档解析服务组成，使用数据库保存业务数据，通过 Redis 调度异步任务。向量存储、对象存储、知识图谱和模型服务可按部署需求配置。


## 助手与持续任务

内置 WeKnora 助手在现有 Agent 引擎之上使用管理操作目录和随应用打包的产品文档。页面上下文帮助理解任务，实际操作仍经过角色与资源授权。协作实例、审批及运行挂起状态会持久化；自动化调度器以任务所有者身份启动助手会话，并保存运行记录和站内通知。

用户入口见[助手](../03-features/26-weknora-assistant.md)、[自动化](../03-features/27-automations.md)和[执行权限](../03-features/28-agent-permissions.md)。

## 系统组成 {#_1-系统组成}

WeKnora 采用"主服务 + 前端 + 文档解析微服务"的三进程核心架构，外加 PostgreSQL 与 Redis 两个基础设施依赖；其余组件（向量库、知识图谱、联网搜索等）均为可选，通过 Docker Compose profile 按需启用。

### 核心服务（默认启动） {#_1-1-核心服务-默认启动}

| 服务 | 镜像 / 构建 | 端口 | 职责 |
| --- | --- | --- | --- |
| `app` | `wechatopenai/weknora-app`（`docker/Dockerfile.app`，Go） | `8080` | 主后端：REST API、RAG 检索、Agent 引擎、异步任务 worker、IM/Embed 渠道接入。健康检查 `GET /health` |
| `frontend` | `wechatopenai/weknora-ui`（`frontend/`，NGINX + Vue3 静态产物） | `80` | Web UI；NGINX 同时充当反向代理，将 `/api` 转发到 `app`（`APP_HOST`/`APP_BACKEND_PORT`/`APP_SCHEME` 可指向远端后端） |
| `docreader` | `wechatopenai/weknora-docreader`（`docker/Dockerfile.docreader`，Python） | `50051`（仅 compose 网络内 expose，不映射宿主机） | 文档解析微服务：gRPC 服务端，PDF/DOCX/Excel/EPUB/网页等 25+ 格式解析与页面渲染。健康检查 `grpc_health_probe` |
| `postgres` | `paradedb/paradedb:v0.25.11-pg17` | `5432`（网络内） | 主数据库。ParadeDB 发行版自带 BM25 全文检索与 pgvector 向量能力，因此**默认部署无需独立向量库**（`RETRIEVE_DRIVER=postgres`） |
| `redis` | `valkey/valkey:9.2.1-alpine`（`appendonly` + `requirepass`） | `6379`（网络内） | Asynq 任务队列、SSE 流管理（跨实例）、system_settings 发布订阅、限流与分布式模型并发闸门 |
| `sandbox` | `wechatopenai/weknora-sandbox`（`docker/Dockerfile.sandbox`） | — | WeKnora 标准运行镜像；可直接用于空间 Docker 后端，接入 CubeSandbox/E2B 时则通过模板 API 自动注册并用于 Agent Skills |

主 Compose 中，`docreader-auth-init` 初始化 `docreader-auth` 卷中的内部令牌，`app` 和 `docreader` 以只读方式挂载。DocReader 通过 RPC 直接返回图片字节，由应用负责持久化。应用的本地文件卷为 `data-files`（`/data/files`）。

### 可选组件（Compose profile） {#_1-2-可选组件-compose-profile}

| 服务 | profile | 用途 |
| --- | --- | --- |
| `searxng`（+ 一次性 `searxng-init`） | `searxng` / `full` | 自托管元搜索引擎，为 Agent 提供 Web Search（默认绑定 `127.0.0.1:8888`） |
| `neo4j` | `neo4j` / `full` | 知识图谱存储（GraphRAG），开关为 `NEO4J_ENABLE`，Bolt 协议 `7687` |
| `minio` | `minio` / `full` | 对象存储（`STORAGE_TYPE=minio`） |
| `qdrant` / `milvus` / `weaviate` | 各自同名 profile | 独立向量库（`RETRIEVE_DRIVER` 切换） |
| `doris-fe` + `doris-be` | `doris` | Apache Doris 4.1 检索引擎（FE MySQL 9030 / FE HTTP 8030 Stream Load / BE 8040） |
| `odl-hybrid` | `odl-hybrid` | OpenDataLoader PDF 混合解析后端（docreader 通过 HTTP `:5002` 调用） |
| `dex` | `dex` / `full` | OIDC 测试用 IdP（配合 `OIDC_AUTH_ENABLE`） |
| `langfuse-*`（web/worker/clickhouse/minio/db-init） | `langfuse` | 自建 LLM 可观测栈，复用 WeKnora 的 postgres（新建 `langfuse` 库）与 redis（DB 1） |

此外，Go 后端还可直连未在 compose 内的外部引擎：Elasticsearch v7/v8、OpenSearch、腾讯云 VectorDB，以及 8 种对象存储（local/MinIO/COS/TOS/S3/OSS/KS3/OBS）。

### 部署形态 {#_1-3-部署形态}

除标准 Docker Compose 部署外，仓库还支持：

- **Lite 模式**：`DB_DRIVER=sqlite`（内置 sqlite-vec 向量扩展）+ 不配置 `REDIS_ADDR`（Asynq 退化为进程内 `SyncTaskExecutor`），单二进制运行，前端静态资源内嵌（`handler.Edition == "lite"` 时由 Go 进程直接托管）；
- **桌面版**：`cmd/desktop` 基于 Wails v2 打包为桌面应用，会话可在本机操作系统沙箱中执行（目前仅 macOS，基于 Seatbelt）；
- **Kubernetes**：`helm/` Chart；**裸机**：`deploy/` systemd 单元。

## 技术栈清单 {#_2-技术栈清单}

| 层 | 技术 | 版本/说明 |
| --- | --- | --- |
| 后端语言 | Go | `go.mod` 声明 `go 1.26.0` |
| Web 框架 | `github.com/gin-gonic/gin` | v1.12.0 |
| ORM | `gorm.io/gorm` + postgres/sqlite driver | v1.31.1；SQLite 附带 `sqlite-vec` 向量扩展 |
| 依赖注入 | `go.uber.org/dig` | v1.19.0（构造函数注入，见后端设计篇） |
| 异步任务 | `github.com/hibiken/asynq` | v0.26.0（基于 Redis，6 个 worker 池） |
| 缓存/队列 | `github.com/redis/go-redis/v9` | v9.14.1 |
| 认证 | `github.com/golang-jwt/jwt/v5` + OIDC | JWT Bearer / X-API-Key / OIDC 三态 |
| 数据库迁移 | `github.com/golang-migrate/migrate/v4` | `migrations/versioned/*.up.sql`，启动时 `AUTO_MIGRATE` 自动执行 |
| 日志 | `github.com/sirupsen/logrus` + lumberjack 轮转 | 自研 formatter，request_id 贯穿 |
| 配置 | `github.com/spf13/viper` + `config/config.yaml` + 环境变量 | — |
| 可观测 | OpenTelemetry + Langfuse（`internal/tracing/langfuse`） | LLM 调用级 trace |
| gRPC | `google.golang.org/grpc` v1.81.0 | 调用 docreader |
| LLM 接入 | 自研协议层 `internal/models/api`（OpenAI / Anthropic / Gemini / DashScope 等线格式各一个包）、Ollama、腾讯云 LKE SDK 等 | 31 家厂商由 `internal/models/providers` 声明，见[模型管理](../03-features/06-models.md) |
| 向量/检索 | pgvector、ES v7/v8、OpenSearch、Qdrant、Milvus、Weaviate、Doris、腾讯 VectorDB、sqlite-vec | 由 `RETRIEVE_DRIVER` 与 `vector_stores` 表动态装配 |
| 知识图谱 | `neo4j-go-driver/v6` | 可选 |
| 数据分析 | 结构化表格查询、DuckDB（`duckdb-go/v2`） | Agent 和问答管道的表格分析 |
| 协程池 | `panjf2000/ants/v2` | 文档处理并发池（`CONCURRENCY_POOL_SIZE`） |
| MCP | `mark3labs/mcp-go` v1.1.1 | Agent 外接 MCP 工具（含 OAuth） |
| API 文档 | swaggo/gin-swagger | 非 release 模式暴露 `/swagger` |
| 前端框架 | Vue 3（^3.5）+ TypeScript + Vite 7 | `frontend/package.json` |
| 前端 UI/状态 | TDesign Vue Next、Pinia、Vue Router 4、vue-i18n | Marked/KaTeX/Mermaid/highlight.js 渲染富文本 |
| 文档解析服务 | Python + grpcio | `docreader/main.py`；解析器位于 `docreader/parser/`（pdf/docx/excel/epub/web/image/markitdown/opendataloader 等） |
| 桌面端 | Wails v2 | `cmd/desktop` |

## 进程间通信方式 {#_3-进程间通信方式}

| 链路 | 协议 | 说明 |
| --- | --- | --- |
| 浏览器 → `frontend`(NGINX) → `app` | HTTP/HTTPS（REST + SSE） | NGINX 反代 `/api`；聊天走 SSE 流式响应 |
| `app` → `docreader` | **gRPC**（默认 `docreader:50051`，`DOCREADER_TRANSPORT=grpc`，支持 TLS/mTLS 与 `GRPC_AUTH_TOKEN`） | proto 定义在 `docreader/proto/`；大文件走流式 `ReadStream` |
| `app` → `postgres` | PostgreSQL wire（GORM/pgx） | 业务数据 + BM25 + pgvector |
| `app` ↔ `redis` | RESP（支持 TLS） | ① Asynq 任务队列（文档解析/富化/Wiki/记忆等任务）；② SSE 流断线续传的 Stream Manager（`STREAM_MANAGER_TYPE`）；③ `system_settings` 变更 Pub/Sub；④ Embed 渠道限流；⑤ 分布式 per-model 并发信号量 |
| `app` → `neo4j` | Bolt（`bolt://neo4j:7687`） | GraphRAG 实体/关系存取 |
| `app` → `searxng` / Web 搜索 provider | HTTP | SSRF 白名单校验（`SSRF_WHITELIST_EXTRA` 默认放行 compose 内 `searxng,qdrant,milvus,weaviate,doris-fe,doris-be,minio`；开启 `SSRF_DNS_WHITELIST_ONLY` 后只允许白名单出站） |
| `app` → 向量库/对象存储/LLM 提供商 | 各自 SDK（HTTP/gRPC/MySQL 协议） | Doris 走 MySQL 协议 + Stream Load HTTP |
| `app` → 沙箱后端 | Docker Engine API / Cube/E2B 控制面与数据面 | 会话执行、技能安装与文件产物；按空间沙箱配置选择 |
| MCP 客户端 → `app` | Streamable HTTP（`/mcp/:endpoint_id`，每个端点独立 Bearer Token） | 内置 MCP Server，把空间的知识库检索等能力暴露给外部 MCP 客户端，见 [MCP 集成](../03-features/08-mcp.md) |
| Chrome 扩展 ↔ `app` | WebSocket（`/api/v1/local-browser/extension`，远程部署须 WSS） | 本机浏览器能力：app 进程托管 BrowserSkill 守护进程，扩展在用户浏览器中执行网页任务，见[本机浏览器](../05-clients/09-local-browser.md) |
| `app` ↔ IM 平台 | HTTP webhook / 长连接 SDK | 微信、企业微信、飞书、钉钉、Slack、Telegram、QQ、Mattermost、云之家（`internal/im/`） |

## 总体架构图 {#_4-总体架构图}

```mermaid
graph LR
    subgraph Clients["客户端"]
        Browser["浏览器 (Vue3 SPA)"]
        Mini["微信小程序 (miniprogram/)"]
        CLI["CLI / Go SDK (cli/, client/)"]
        MCPC["MCP 客户端 (内置端点 / mcp-server/)"]
        EXTN["Chrome 扩展 (本机浏览器)"]
        IM["IM 平台 (微信/飞书/钉钉/Slack...)"]
    end

    subgraph Compose["Docker Compose: WeKnora-network"]
        FE["frontend: NGINX + 静态资源 (:80)"]
        APP["app: Go 主服务 (:8080)<br/>Gin REST + SSE / Agent 引擎 / Asynq worker"]
        DR["docreader: Python gRPC (:50051)<br/>PDF / DOCX / Excel / Web 解析"]
        PG[("postgres: ParadeDB pg17<br/>业务数据 + BM25 + pgvector")]
        RD[("redis 7<br/>Asynq 队列 / 流管理 / PubSub / 限流")]
        SBX["Docker 会话沙箱 (默认关闭)"]
        subgraph Optional["可选 profile"]
            SX["searxng (联网搜索)"]
            NEO[("neo4j (知识图谱)")]
            VDB[("qdrant / milvus / weaviate / doris")]
            MINIO[("minio (对象存储)")]
            LF["langfuse 可观测栈"]
        end
    end

    REMOTE["Cube / E2B 会话沙箱"]
    EXT["外部服务: LLM API / Elasticsearch / OpenSearch / COS / S3 / OSS ..."]

    Browser -->|"HTTP / SSE"| FE
    Mini -->|"HTTP"| APP
    CLI -->|"HTTP"| APP
    MCPC -->|"Streamable HTTP / HTTP (X-API-Key)"| APP
    EXTN -->|"WebSocket"| APP
    IM -->|"webhook / SDK 长连接"| APP
    FE -->|"反向代理 /api"| APP
    APP -->|"gRPC ReadStream"| DR
    APP -->|"GORM (SQL)"| PG
    APP -->|"RESP"| RD
    APP -->|"Docker Engine API"| SBX
    APP -->|"控制面 / 数据面"| REMOTE
    APP -->|"HTTP"| SX
    APP -->|"Bolt"| NEO
    APP -->|"SDK"| VDB
    APP -->|"S3 API"| MINIO
    APP -->|"HTTPS"| EXT
    APP -.->|"trace 上报"| LF
    DR -.->|"RPC 返回图片字节"| APP
```

## 典型请求链路：文档上传与解析入库 {#_5-典型请求链路-文档上传与解析入库}

下图展示一篇文档从上传到可被检索的完整链路，覆盖了绝大多数组件间交互（同步 API、Asynq 异步任务、gRPC 解析、Embedding 与向量写入、富化子任务）：

```mermaid
sequenceDiagram
    autonumber
    participant U as 浏览器
    participant N as "frontend (NGINX)"
    participant A as "app (Gin Handler 层)"
    participant S as "KnowledgeService (Service 层)"
    participant R as "Redis (Asynq)"
    participant W as "Asynq Worker (app 进程内)"
    participant D as "docreader (gRPC)"
    participant E as "Embedding 模型 (LLM Provider)"
    participant V as "向量库 (pgvector / qdrant ...)"
    participant P as "PostgreSQL"

    U->>N: POST /api/v1/knowledge-bases/:id/knowledge/file
    N->>A: 反向代理
    A->>A: "中间件链: RequestID → Auth(JWT/APIKey) → APIKeyGate → RBAC(OwnedKBOrAdmin)"
    A->>S: KnowledgeHandler → CreateKnowledgeFromFile
    S->>P: "写入 knowledge 行 (parse_status=pending), 文件落盘/对象存储"
    S->>R: "Enqueue TypeDocumentProcess (queue=default)"
    A-->>U: "202 返回 knowledge_id (前端轮询/订阅进度)"
    R->>W: 派发任务 (Core worker pool)
    W->>D: "gRPC ReadStream(文件字节/URL)"
    D-->>W: "Markdown 文本 + 图片 (含 OCR / 页面渲染)"
    W->>W: "分块 Chunking (parent-child / heading 策略)"
    W->>E: "批量 Embedding (BatchEmbedder, 受 per-model 并发闸门约束)"
    E-->>W: 向量
    W->>V: 写入向量索引 + BM25 关键词索引
    W->>P: "写入 chunks, parse_status=finalizing"
    W->>R: "Enqueue 富化子任务: summary / question / graph (enrichment 队列)"
    R->>W: Enrichment worker 消费
    W->>P: "回写摘要/问题/实体, PendingSubtasksCount 归零 → parse_status=completed"
```

对话链路（`POST /api/v1/knowledge-chat/:session_id` 或 agent-chat）则为同步 SSE：Handler → `SessionService` → `chat_pipeline` 插件流水线（query 理解 → 并行检索 → rerank → 合并 → Prompt 组装 → LLM 流式补全）→ 通过 Stream Manager（Redis/内存）将 token 流推回客户端，详见后端设计篇。

## 代码仓库顶层目录导览 {#_6-代码仓库顶层目录导览}

| 目录 | 职责 |
| --- | --- |
| `cmd/` | 可执行入口。`cmd/server`：主服务（main/bootstrap/listen + 平台信号处理）；`cmd/desktop`：Wails 桌面版；`cmd/download`：模型/资源下载辅助工具 |
| `internal/` | Go 后端全部业务代码（分层结构见后端设计篇）：`handler`、`application/service`、`application/repository`、`container`（DI）、`router`、`middleware`、`types`、`agent`、`im`、`mcp`、`stream`、`sandbox` 等 |
| `frontend/` | Vue3 + Vite + TDesign 的 Web 前端，构建产物由 NGINX 或 Lite 模式内嵌托管 |
| `docreader/` | Python gRPC 文档解析微服务：`main.py` 服务端入口、`parser/` 25+ 解析器、`splitter/` 分割器、`proto/` 协议定义、独立 `Dockerfile.docreader` 构建 |
| `cli/` | `weknora` 命令行工具：知识库、文档、检索、会话、智能体、模型、MCP、技能等资源操作，以及 `doctor` 诊断，见 [CLI](../05-clients/02-cli.md) |
| `client/` | Go SDK：以 HTTP 客户端形式封装 WeKnora API，供二次开发集成 |
| `mcp-server/` | Python 实现的 MCP Server（`weknora_mcp_server.py`），把 WeKnora API 暴露为 MCP 工具给 Claude 等 MCP 客户端 |
| `miniprogram/` | 微信小程序客户端（WXML/WXSS/JS） |
| `migrations/` | golang-migrate 数据库迁移：`versioned/`（Postgres 主线 `NNNNNN_*.up/down.sql`）、`sqlite/`（Lite 模式）、`paradedb/`、`mysql/` |
| `config/` | 运行配置：`config.yaml` 主配置、`builtin_agents.yaml` 内置 Agent、`agent_type_presets.yaml` Agent 预设、`builtin_models.yaml.example` 声明式内置模型、`models.json.example` 模型厂商目录叠加、`prompt_templates/` 提示词模板 |
| `docker/` | 各镜像 Dockerfile（app/docreader/sandbox/odl-hybrid）与 searxng 配置 |
| `deploy/` | 裸机部署资源（systemd 服务单元等） |
| `helm/` | Kubernetes Helm Chart（Chart.yaml / values.yaml / templates/） |
| `examples/` | API 使用示例代码；`examples/skills/` 为 Agent Skill 包示例 |
| `dataset/` | 评估用 QA 数据集及生成脚本 |
| `scripts/` | 构建/启动/迁移辅助脚本（如 `start_all.sh`；`build_frontend_dist.sh` 供 Lite / 桌面打包，UI 镜像由 `frontend/Dockerfile` 多阶段构建） |
| `tests/`、`testdata/` | 集成测试与测试数据 |
| `misc/` | 杂项（如 `dex-config.yaml` OIDC 测试配置） |
| `packages/` | 独立发布的集成包，如 DeepSeek Harness 插件 `packages/dsh-weknora`，见 [DeepSeek Harness](../05-clients/08-deepseek-harness.md) |
| `docs/` | 停止维护的旧文档；暂存 Swagger 生成包、发布资源和历史图片 |

> 说明：Go 模块路径为 `github.com/Tencent/WeKnora`；根目录还包含 `docker-compose.yml`（生产编排）与 `docker-compose.dev.yml`（开发编排）、`Makefile`、`VERSION` 等。

下一篇《Go 后端设计》将深入 `internal/` 内部：分层架构、dig 依赖注入、启动流程、路由与 RBAC、中间件、领域模型与错误/日志规范。
