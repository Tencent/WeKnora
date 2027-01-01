# 知识图谱

知识图谱在文档入库时提取实体与关系，并在问答时沿关联关系检索更多相关片段。它可与向量和关键词检索共同使用，为回答补充关系上下文。

该功能适用于人物、组织、产品或条款之间关系较多的资料。启用后会增加入库阶段的模型调用，并需要部署图数据库（Neo4j 或 FalkorDB，二选一）。

图谱存储默认使用 Neo4j（依赖 APOC 插件）；也可以改用 FalkorDB（openCypher 兼容、Redis 协议，无需插件），通过环境变量在两者之间切换。

## 开启配置

图谱功能需要**两级开关**同时满足：

### 全局开关：Neo4j 环境变量 {#_1-全局开关-neo4j-环境变量}

`NEO4J_ENABLE` 是知识图谱的唯一全局开关（`docker-compose.yml` 注释明确：`ENABLE_GRAPH_RAG` 自 v0.1.6 起已被 `NEO4J_ENABLE` 取代，Go 主应用不再读取）。

| 名称 | 类型 | 默认值 | 说明 |
|------|------|--------|------|
| `NEO4J_ENABLE` | string | 空（关闭） | 置为 `true` 启用图谱；`internal/container/container.go` 的 `initNeo4jClient` 与任务入队 / 检索管线都会检查它 |
| `NEO4J_URI` | string | `bolt://neo4j:7687` | Neo4j 连接地址 |
| `NEO4J_USERNAME` | string | `neo4j` | 用户名 |
| `NEO4J_PASSWORD` | string | `password` | 密码 |

`initNeo4jClient` 启动时最多重试 30 次（间隔 2s）建立并验证连接；未启用时返回 `nil` driver，此时原有构建、删除及内部 `SearchNode` 路径降级为 no-op（日志 `NOT SUPPORT RETRIEVE GRAPH`）。独立公共查询接口则明确返回 503，不把未配置后端伪装成“没有匹配”。`GET /system` 信息接口通过 `getGraphDatabaseEngine()` 报告 `"Neo4j"`、`"FalkorDB"` 或 `"Not Enabled"`（`internal/handler/system.go`）。

docker-compose 的 `neo4j` 服务预装 APOC：`NEO4JLABS_PLUGINS=["apoc"]`（图谱写入依赖 `apoc.merge.node` / `apoc.merge.relationship`，删除依赖 `apoc.periodic.iterate`）。

### 图谱后端二选一：FalkorDB 环境变量 {#_1b-图谱后端二选一-falkordb-环境变量}

`FALKORDB_ENABLE` 启用 FalkorDB 后端，与 `NEO4J_ENABLE` **互斥**（同时为 `true` 时启动报错）。功能与 Neo4j 后端等价：写入、删除、检索与公共 graph-search 接口走同一套 `interfaces.RetrieveGraphRepository` / `GraphSearchRepository` 契约。

| 名称 | 类型 | 默认值 | 说明 |
|------|------|--------|------|
| `FALKORDB_ENABLE` | string | 空（关闭） | 置为 `true` 启用 FalkorDB 图谱后端；与 `NEO4J_ENABLE` 互斥 |
| `FALKORDB_HOST` | string | `falkordb` | FalkorDB 地址（Redis 协议） |
| `FALKORDB_PORT` | string | `6379` | 端口 |
| `FALKORDB_USERNAME` | string | 空 | ACL 用户名（服务端未启用认证时留空） |
| `FALKORDB_PASSWORD` | string | 空 | ACL 密码 |

docker-compose 侧用 `--profile falkordb` 拉起 `falkordb` 服务（`falkordb/falkordb` 镜像，开启 AOF 持久化，数据卷挂在 `/var/lib/falkordb/data`；它自带独立服务端，与队列使用的 Redis 互不相关），并在 `.env` 中设置 `FALKORDB_ENABLE=true` 即可。生产 compose 不向宿主机映射端口（app 经容器网络 `falkordb:6379` 访问）；本机开发（`dev.sh --falkordb`，app 跑在宿主机）因宿主 6379 已被 redis 占用，FalkorDB 映射并使用 6380。Helm 则设置 `falkordb.enabled=true`（与 `neo4j.enabled` 互斥，chart 会直接报错防止误配）。

### 知识库级开关：IndexingStrategy + ExtractConfig {#_2-知识库级开关-indexingstrategy-extractconfig}

`internal/types/knowledgebase.go`：

```go
// IsGraphEnabled checks if knowledge graph extraction is enabled.
// Requires both the IndexingStrategy flag and a valid ExtractConfig.
func (kb *KnowledgeBase) IsGraphEnabled() bool {
    return kb != nil && kb.IndexingStrategy.GraphEnabled &&
        kb.ExtractConfig != nil && kb.ExtractConfig.Enabled
}
```

- `IndexingStrategy.GraphEnabled`（`internal/types/indexing_strategy.go`）：知识库索引策略里的图谱开关，默认 `false`；旧字段 `ExtractConfig.Enabled` 会在读取时向 `IndexingStrategy.GraphEnabled` 单向同步（`knowledgebase.go` 中的 legacy sync）。
- `ExtractConfig`（`internal/types/knowledgebase.go`）承载抽取的 few-shot 配置：

| 名称 | 类型 | 默认值 | 说明 |
|------|------|--------|------|
| `enabled` | bool | false | 是否启用抽取 |
| `text` | string | 空 | few-shot 示例原文 |
| `tags` | []string | nil | 关系类型标签集合 |
| `nodes` | []*GraphNode | nil | 示例实体节点（name / attributes） |
| `relations` | []*GraphRelation | nil | 示例关系（node1 / node2 / type） |
| `custom_instructions` | string | 空 | 领域自定义抽取指令（追加进系统提示，结构化输出协议仍由系统控制） |

配置向导辅助 API（`internal/handler/initialization.go`，路由注册于 `internal/router/routes_infra.go`，需 Admin；API Key 需 `manage_models` 能力）：

- `POST /initialization/extract/text-relation`（`ExtractTextRelations`）：对一段文本（≤5000 字符）按选定标签试跑关系抽取，用于预览效果；
- `POST /initialization/extract/fabri-text` / `fabri-tag`（`FabriText` / `FabriTag`）：让 LLM 生成示例文本 / 推荐标签，帮助用户快速搭建 `ExtractConfig`。

## 实体关系抽取流程（构建）

### 触发与任务编排

文档解析完成后，`internal/application/service/knowledge_post_process.go` 在增强扇出阶段用 `selectGraphChunks` 选出抽取输入（`eff.GraphEnabled` 时 `graphChunkCount = len(graphChunks)`），并调用 `internal/application/service/extract.go` 的 `NewChunkExtractTask` 逐 chunk 入队。选取规则：

- 有正文的文本 chunk 参与抽取；只含图片链接的文本 chunk 跳过；
- 父文本 chunk 没有正文时（典型如扫描件 PDF 的页面图），改用它的 `image_ocr` 子 chunk，让 OCR 出的文字也能进入图谱；
- `image_caption` 子 chunk 不参与，避免与 OCR 内容重复。

```go
func NewChunkExtractTask(...) (bool, error) {
    if strings.ToLower(os.Getenv("NEO4J_ENABLE")) != "true" {
        logger.Warn(ctx, "NEO4J is not enabled, skip chunk extract task")
        return false, nil
    }
    ...
    task := asynq.NewTask(types.TypeChunkExtract, payload,
        asynq.Queue(types.QueueGraph), asynq.MaxRetry(3), asynq.Timeout(30*time.Minute))
    ...
}
```

任务走独立的 asynq `QueueGraph` 队列，每个 chunk 一次 LLM 调用（源码注释称其为"管线中最昂贵的增强扇出"），受模型级后台并发限流（limiter）约束；被取消 / 删除 / 被新解析尝试取代（`attemptSuperseded`）的任务会跳过执行并释放父任务的 `pending_subtasks_count` 计数。

### 抽取执行（ChunkExtractService.Handle）

`internal/application/service/extract.go`：

1. 加载 chunk、知识库与文件级 `ProcessOverrides`，用 `ResolveProcessConfig` 求出生效的 `ExtractConfig`（未启用则跳过）。
2. 组装结构化提示模板：系统协议部分来自 `config.ExtractManager.ExtractGraph`（`config/config.yaml` 的 `extract.extract_graph`，一个包含实体抽取 + 属性丰富 + 关系抽取步骤的多步指令），叠加知识库的 `custom_instructions`、`tags` 与 `ExtractConfig` 的 few-shot 示例（`Text/Nodes/Relations`）。
3. `chatpipeline.NewExtractor(chatModel, template).Extract(ctx, chunk.Content)` 调用 Chat 模型（`temperature 0.3`、`max_tokens 8192`、关闭 thinking；输出上限足以容纳较多节点与关系，避免 JSON 被截断），由 `Formater.ParseGraph` 解析为 `types.GraphData`（`internal/types/extract_graph.go`）：

```go
type GraphNode struct {
    Name       string   `json:"name,omitempty"`
    Chunks     []string `json:"chunks,omitempty"`
    Attributes []string `json:"attributes,omitempty"`
}
type GraphRelation struct {
    Node1 string `json:"node1,omitempty"`
    Node2 string `json:"node2,omitempty"`
    Type  string `json:"type,omitempty"`
}
```

4. 为每个节点回填 `node.Chunks = []string{chunk.ID}`，然后 `graphEngine.AddGraph(ctx, NameSpace{KnowledgeBase, Knowledge}, ...)` 写入图数据库。
5. 全程有 SpanTracker 追踪（`postprocess.graph.chunk[i]` 子 span，记录 nodes/relations 数量与样例）。

### 存储后端：Neo4j

`internal/application/repository/retriever/neo4j/repository.go` 实现 `interfaces.RetrieveGraphRepository`（`AddGraph` / `DelGraph` / `SearchNode`）：

- **命名空间即标签**：`NameSpace{KnowledgeBase, Knowledge}` 映射为节点标签 `ENTITY<kb_id>`、`ENTITY<knowledge_id>`（连字符替换为下划线），节点属性含 `name`、`kg`（knowledge_id）、`attributes`、`chunks`。
- 写入用 APOC 幂等合并，同名实体的 `chunks` 做并集：

```cypher
UNWIND $data AS row
CALL apoc.merge.node(row.labels, {name: row.name, kg: row.knowledge_id}, row.props, {}) YIELD node
SET node.chunks = apoc.coll.union(node.chunks, row.chunks)
```

- 删除知识 / 知识库时（`knowledge_delete.go`、`knowledgebase.go`）调用 `DelGraph`，用 `apoc.periodic.iterate` 按 1000 批并行删边删点。
- `SearchNode` 的查询有两道上限，防止一个很短或很常见的实体名拉回整张图：
  - 只有至少有一条关系的实体才能作为展开起点，最多 200 个种子实体；排序为名称完全匹配优先，其次名称较短者，再按字母序；
  - 返回的（实体, 关系）行最多 2000 条，并沿用同样的排序，截断时保留排名靠前的种子的邻域。触达行数上限时记录 Warn 日志，提示结果已被截断。

### 存储后端：FalkorDB {#存储后端-falkordb}

`internal/application/repository/retriever/falkordb/repository.go` 是与 Neo4j 完全对等的实现（同一套接口契约、同样的命名空间→标签映射与两道检索上限），针对 FalkorDB 的差异做了等价改写：

- **无存储过程**：APOC 的 `apoc.merge.node` / `apoc.coll.union` 改写为原生 openCypher 的 `MERGE ... ON CREATE SET / ON MATCH SET` 与带过滤的列表拼接；`apoc.periodic.iterate` 批量删除由一条 `DETACH DELETE` 取代（FalkorDB 的 DELETE 本身就是 DETACH 语义）。
- **无托管事务**：FalkorDB 每条查询原子执行且按图串行，Neo4j 实现中的锁序排序与重试语义随之简化；写入语句全部幂等（MERGE），部分应用的批次可通过重跑抽取修复。
- **关系类型内联**：Cypher 关系类型不能做参数，关系行按类型分组、每类型一条语句，类型名反引号转义后内联（标签同理），杜绝注入。
- **种子展开**：`elementId()` 换成 `id()`；无 `EXISTS {}` 子查询，改由带关系的 MATCH 模式保证“只有有关系的实体才能做种子”，并按种子逐条限流展开，行数上限的截断语义与 Neo4j 版一致。
- **公共 graph-search 的字段截断**从 Cypher 投影移到 Go 解码层（按字符截断），上限值与 Neo4j 版一致（名称 513、chunks 513×129、attributes 21×1001 等）。

部署侧：docker-compose 用 `--profile falkordb`，Helm 用 `falkordb.enabled=true`；客户端为官方 [`falkordb-go`](https://github.com/FalkorDB/FalkorDB-go) v2（复用 go-redis 连接，读写超时放宽到 30s 以容纳有界的邻域展开）。

## 检索时的图谱增强（GraphRAG）

传统聊天管线（`internal/application/service/chat_pipeline`）中有两个插件：

1. **PluginExtractEntity**（`extract_entity.go`，挂在 `QUERY_UNDERSTAND` 事件）：`NEO4J_ENABLE=true` 时，先筛出 `ExtractConfig.Enabled` 的知识库（存入 `chatManage.EntityKBIDs` / `EntityKnowledge`），再用 `ExtractManager.ExtractEntity` 模板 + Chat 模型从**用户查询**里抽取实体名，存入 `chatManage.Entity`。
2. **PluginSearchEntity**（`search_entity.go`，挂在 `ENTITY_SEARCH` 事件）：对每个启用图谱的知识库 / 文件并行调用 `graphRepo.SearchNode`——Cypher 用 `n.name CONTAINS nodeText` 模糊匹配实体并返回一跳邻居与关系，合并为 `chatManage.GraphResult`（查询上限见下文）；随后 `filterSeenChunk` 取出图谱节点携带的 `chunks`（去掉向量检索已命中的），从 `chunkRepo` 拉取原文并转换为 `SearchResult` 并入候选集，实现"实体 → 关联 chunk"的图谱补充召回。

Agent 模式则提供 `query_knowledge_graph` 工具（`internal/agent/tools/query_knowledge_graph.go`）：校验各知识库是否配置了图谱（`ExtractConfig.Nodes/Relations` 非空），并发对多库执行检索、按 chunk 去重排序，输出中附带各库的图谱配置状态（实体类型 / 关系类型清单）；未配置图谱的库回落为普通混合检索结果。该工具的能力要求是 `all_of: [graph]`，并且只有当 Agent 作用域内存在启用图谱的知识库时才会提供给模型——`agent_service.go` 装配工具白名单时会把它从没有图谱库的作用域中移除，避免模型反复调用一个只能返回退化结果的工具。

## 独立 JSON 查询

外部应用可使用 `POST /api/v1/knowledge-bases/{id}/graph-search`，按区分大小写的实体名子串读取实体、定向关系及有效来源分块。它是单 KB 的只读接口，不调用模型、不修改默认问答/检索管线，亦不是可执行任意 Cypher 的入口。

该接口使用独立的有界读取契约：保留无关系实体，返回结果/候选/字段截断标记，并在输出属性与关系前验证完整来源。删除或禁用任一引用分块会使相关实体与关系被保守省略。权限、请求参数、响应字段和上限见 [graph-search API](../04-api/02-api-knowledge.md#graph-search)。

## 流程图

### 构建流程

```mermaid
flowchart TD
    A["文档解析完成<br/>(knowledge_post_process)"] --> B{"kb.IsGraphEnabled() 且<br/>NEO4J_ENABLE=true?"}
    B -->|"否"| Z["跳过图谱抽取"]
    B -->|"是"| C["selectGraphChunks 选输入<br/>逐 chunk 入队<br/>asynq QueueGraph / TypeChunkExtract<br/>(MaxRetry=3, Timeout=30m)"]
    C --> D["ChunkExtractService.Handle"]
    D --> E["组装结构化提示:<br/>ExtractManager.ExtractGraph 协议<br/>+ ExtractConfig few-shot (text/nodes/relations)<br/>+ tags + custom_instructions"]
    E --> F["Chat 模型抽取<br/>(temp 0.3, 关闭 thinking)"]
    F --> G["ParseGraph 解析为 GraphData<br/>(nodes: name/attributes, relations: node1/type/node2)"]
    G --> H["节点回填 chunks=[chunk.ID]"]
    H --> I["Neo4jRepository.AddGraph<br/>apoc.merge.node / apoc.merge.relationship<br/>标签 = ENTITY+kb_id : ENTITY+knowledge_id"]
    I --> J["FinalizeSubtask 释放<br/>pending_subtasks_count"]
```

### 查询流程

```mermaid
flowchart TD
    Q["用户查询"] --> U["QUERY_UNDERSTAND:<br/>PluginExtractEntity"]
    U --> U1{"NEO4J_ENABLE 且存在<br/>ExtractConfig.Enabled 的知识库?"}
    U1 -->|"否"| SKIP["跳过, 走常规检索"]
    U1 -->|"是"| U2["LLM 从查询抽取实体名<br/>(ExtractManager.ExtractEntity 模板)"]
    U2 --> S["ENTITY_SEARCH:<br/>PluginSearchEntity"]
    S --> S1["按知识库/文件并行<br/>Neo4j SearchNode<br/>(name CONTAINS entity, 返回一跳邻居,<br/>种子 ≤200, 行 ≤2000)"]
    S1 --> S2["合并 GraphResult<br/>(nodes + relations)"]
    S2 --> S3["filterSeenChunk:<br/>取节点 chunks, 去掉已命中的"]
    S3 --> S4["chunkRepo 拉取原文<br/>转为 SearchResult 并入候选集"]
    S4 --> R["与向量/关键词结果一起<br/>进入重排与生成"]
```

## 可视化

- **Mermaid 图生成**：`internal/application/service/graph.go` 的 `graphBuilder` 是 `types.GraphBuilder` 接口的内存版实现（LLM 抽实体 → 抽关系 → PMI×0.6 + Strength×0.4 计算关系权重并归一到 1-10 → 计算实体度数 → 构建 chunk 关联图），其 `generateKnowledgeGraphDiagram` 用 DFS 找连通分量并输出 Mermaid `graph TD` 子图（高频实体高亮、强度 >7 的关系用粗箭头）。注意：`NewGraphBuilder` 目前没有被容器装配调用（仓库内无其他引用），属于独立/遗留的图构建与可视化实现；生成的 Mermaid 图输出到日志。
- **对外 API**：`POST /knowledge-bases/{id}/graph-search` 提供独立 JSON 数据，可用于外部可视化，不包含新的内置可视化页面；`query_knowledge_graph` 仍是 Agent 自己的工具输出。`GET /wiki/graph`（`wikiHandler.GetGraph`）是 Wiki 功能自己的图接口，与本文的实体关系图谱无关。
- **prompt 模板**：`config/prompt_templates/graph_extraction.yaml` 提供 `default_extract_entities` 等模板（实体类型枚举 Person/Organization/Location/... 与 JSON 输出协议），经 `internal/config/config.go` 的 `extract_entities_prompt_id` / `extract_relationships_prompt_id` 解析进 `Conversation.ExtractEntitiesPrompt` / `ExtractRelationshipsPrompt`，供上述内存版 `graphBuilder` 使用；生产异步抽取路径使用的是 `config.yaml` 中 `extract.extract_graph` / `extract.extract_entity` 模板（`ExtractManagerConfig`）。
