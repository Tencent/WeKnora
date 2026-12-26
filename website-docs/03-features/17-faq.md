# FAQ 能力

FAQ 知识库用于维护退货政策、报销流程和常见故障处理等标准问答。每个条目包含标准问、相似问、反例问和答案，检索时匹配问题，并按命中策略返回答案。

创建 FAQ 类型知识库后，可用 Excel 或 CSV 批量导入问答，再补充相似问与反例问。FAQ 库可与文档库一起供智能体检索；启用 FAQ 优先并满足直接回答阈值时，可直接返回标准答案。

<Screenshot
  src="/screenshots/faq-management.png"
  caption="FAQ 管理：条目列表、筛选与批量导入"
  hint="展示 FAQ 条目列表（标准问、相似问数量、标签、状态）与导入入口/导入结果提示。" />

条目管理、导入及检索配置如下，去重与同步机制放在参考部分。

## 创建和维护问答

创建 FAQ 知识库后，为每个条目填写标准问和答案。相似问用于覆盖不同表达，反例问用于排除容易误匹配的问题。一个条目可有多个答案，并选择全部返回或随机返回一个。

可按分类管理条目，单独停用暂不使用的问答，或禁止条目出现在推荐中。FAQ 分类为单标签，与文档知识库的多标签机制分别管理。

### 批量管理条目

具有编辑或管理权限的用户可点击工具栏中的“批量管理”，再点击底部操作条的“全选已加载”，选择当前搜索和标签筛选下已经加载的条目。继续向下滚动加载更多条目后，可再次点击“全选已加载”扩充选择；尚未加载的条目不会被选中。卡片和列表视图共用选择状态，也可逐条勾选或取消。

选中后可批量设置标签、启用或禁用条目；具有管理权限时还可批量删除，删除前需要确认。点击“取消选择”或工具栏的“取消”可清空选择并退出批量模式。更改搜索或标签筛选时会清空原选择。

### 切换列表展开方式

在 FAQ 列表中切换展开或收起方式：集中浏览问题时收起答案，逐项检查时展开内容。此选项只改变列表展示，不改变问答条目、启用状态或检索策略。

## 导入与导出

网页导出和 CSV 示例默认使用 **CSV v2**。每个标准问占一条记录，回答、相似问、反例问三列分别填 JSON 字符串数组。单条回答也要用数组，没有相似问或反例问时填 `[]`。例如在表格软件中输入 `["货号##规格"]` 表示一条，`["货号","规格"]` 表示两条。旧客户端无法读取 v2，跨版本备份可选 JSON。

下面两条记录可保存为 UTF-8 CSV。直接编辑文件时，单元格内的双引号需按 CSV 规则写两次。第一条回答的 `\n` 读回后是换行，`## 开票` 会保留为标题。

```csv
分类,问题,weknora_faq_v2_similar_questions_json(相似问题),weknora_faq_v2_negative_questions_json(反例问题),weknora_faq_v2_answers_json(机器人回答),是否全部回复,是否停用,是否禁止被推荐
财务,如何开票？,[],[],"[""请按步骤操作\n## 开票\n进入订单页""]",TRUE,FALSE,FALSE
商品,提供哪些信息？,[],[],"[""货号"",""规格""]",FALSE,FALSE,FALSE
```

- **旧 CSV 和失败报告**仍按旧表头读取，包括制表符分列的示例。三列中每处含 `##` 的单元格都要核对原文。选“整格保留”可保留标题，选“按旧模板拆分”会移除 `##`、去掉各段首尾空白并丢弃空段。可以批量拆分全部未选格。两种结果都不符时，请取消并改用 v2 或 JSON。旧文件无法唯一还原原始数组。
- **Excel** 仍在首张工作表按 `##` 自动拆分。正文含 `##` 时请用 v2 或 JSON。
- **提交前**核对目标库、模式和逐项预览。追加可能覆盖同一标准问的答案与回复策略，并合并相似问和反例问。替换需另行确认，部分记录校验失败时也可能删除其余有效记录未覆盖的条目。请先导出 JSON 副本，提交后无法一键撤销。
- **提交后**查看成功、失败、部分失败、合并和跳过的统计，必要时下载失败报告。任务完成时仍可能有失败记录。网页预览在本地完成，API 另支持 `dry_run` 异步验证。

## 检查命中结果

FAQ 检索同时考虑向量、关键词和标签优先级，完全匹配反例问的条目会被排除。结果附带匹配问题、得分和命中类型，可用于调整相似问、反例问与阈值。

## 导入与检索参考

### 批量导入 {#_4-批量导入}

`internal/application/service/knowledge_faq_import.go`。入口 `POST /knowledge-bases/:id/faq/entries`：

```go
type FAQBatchUpsertPayload struct {
    Entries     []FAQEntryPayload `json:"entries" binding:"required"` // 也可经 EntriesURL 从对象存储拉取
    Mode        string            `json:"mode" binding:"oneof=append replace"`
    KnowledgeID string            `json:"knowledge_id"`
    TaskID      string            `json:"task_id"` // 可选，不传自动生成；自定义值仅允许 [A-Za-z0-9_-]，≤128 字符
    DryRun      bool              `json:"dry_run"` // 仅验证不落库
}
```

CSV 的“是否全部回复”填 TRUE 表示全部，FALSE 表示随机。“是否停用”和“是否禁止被推荐”填 TRUE 分别表示停用和不推荐。留空时请求省略对应字段。请保留 v2 完整表头，勿混用旧列名。

```mermaid
flowchart TB
    A["POST /faq/entries (mode=append|replace, dry_run?)"] --> B["校验 KB 类型 = faq, 创建 Asynq 任务, 返回 task_id"]
    B --> C["ProcessFAQImport (幂等: 已完成则跳过)"]
    C --> D["第一步: executeFAQDryRunValidation (格式校验 + 批内去重 + DB 查重 + 内容安全)"]
    D --> E{"dry_run?"}
    E -- "是" --> F["直接返回验证结果"]
    E -- "否" --> G{"mode"}
    G -- "append" --> H["calculateAppendOperations: 同一标准问合并或跳过，其余新增"]
    G -- "replace" --> I["calculateReplaceOperations: 按有效记录计算保留、新增和删除范围"]
    H --> J["按批 (100 条) build -> create -> index chunks"]
    I --> J
    J --> K["finalizeFAQValidation: 统计 + 失败条目 CSV (量大时生成下载 URL)"]
    K --> L["GET /faq/import/progress/:task_id 轮询 FAQImportProgress"]
```

进度对象 `FAQImportProgress` 的统计字段：`success_count` / `failed_count` / `partial_failed_count`（相似问或反例被剔除但条目仍导入）/ `skipped_count`（重复跳过）/ `merged_count` / `added_count`、`failed_entries[]`（含失败原因与原始内容）与 `failed_entries_url`、`import_mode`、`processing_time`；任务状态 `pending → processing → completed / failed`。

网页通过 `GET /api/v1/knowledge-bases/:id/faq/entries/export?format=json` 获取已索引的 FAQ，在浏览器生成 CSV v2。服务端直接下载不传格式或指定 `format=csv` 时保持旧版八列 CSV（UTF-8 BOM，逗号分列，多值用 `##` 连接）。旧脚本和 Go 客户端可继续使用。

### 检索命中策略 {#_6-检索命中策略}

`internal/handler/faq.go` 的 `SearchFAQ` + `internal/application/service/knowledgebase_search_faq.go`：

```go
type FAQSearchRequest struct {
    QueryText            string  `binding:"required"`
    VectorThreshold      float64 // 向量相似度阈值（默认 0.7）
    MatchCount           int     // 返回数量（默认 10，上限 50）
    FirstPriorityTagIDs  []int64 // 一级优先标签（结果排前）
    SecondPriorityTagIDs []int64 // 二级优先标签
    OnlyRecommended      bool    // 仅返回可推荐条目
}
```

命中流程：

1. **混合召回**：查询文本归一化后做向量检索 + BM25 关键词检索，融合去重；
2. **两级标签优先**：`FirstPriorityTagIDs` 命中的条目排最前，其次 `SecondPriorityTagIDs`；
3. **负例过滤**（`filterByNegativeQuestions`）：查询文本与某条目的任一反例问完全匹配（小写比较）→ 该条目从结果中剔除。典型场景：用户问"不支持 X 吗"，避免返回"支持 X"的条目；
4. **迭代召回**（`applyFAQPostProcessing`）：当过滤后的唯一条目数不足 `match_count` 且某个向量结果列表打满时触发 `iterativeRetrieveWithDeduplication`——最多迭代 5 次、每次 TopK 翻倍（从首轮深度的 2 倍起，封顶 500，触顶即停），每轮与首轮同样融合打分，带负例过滤缓存，所有列表都未打满时提前终止；
5. 结果附带 `score`、`match_type`、`matched_question`（实际命中的是标准问还是哪个相似问），答案按 `answer_strategy`（all / random）返回。

检索范围内没有 FAQ 库时直接跳过该后处理，普通混合检索不受影响。只要范围内有 FAQ 库（即使主 KB 是文档库，或 FAQ 库来自组织共享），负例过滤都会生效；迭代召回只在主 KB 为 FAQ 库时触发。agent 检索链在 FAQ 库上同样经过这条后处理路径。

## 条目与接口参考

### 数据模型 {#_1-数据模型}

#### 存储形态：FAQ 条目 = 一个 Chunk {#_1-1-存储形态-faq-条目-一个-chunk}

每个 FAQ 条目对应一条 `Chunk` 记录（`chunk_type = "faq"`），归属知识库中类型为 `faq` 的 `Knowledge`（首次创建条目时自动创建该 Knowledge）。条目的结构化内容存在 `Chunk.Metadata`（JSON）：

```go
// internal/types/faq.go
type FAQChunkMetadata struct {
    StandardQuestion  string         `json:"standard_question"`
    SimilarQuestions  []string       `json:"similar_questions,omitempty"`
    NegativeQuestions []string       `json:"negative_questions,omitempty"` // 反例问：命中即过滤
    Answers           []string       `json:"answers,omitempty"`
    AnswerStrategy    AnswerStrategy `json:"answer_strategy,omitempty"`    // all | random
    Version           int            `json:"version,omitempty"`            // 每次更新自增
    Source            string         `json:"source,omitempty"`
}

const (
    AnswerStrategyAll    AnswerStrategy = "all"    // 返回全部答案
    AnswerStrategyRandom AnswerStrategy = "random" // 随机返回一个
)
```

Chunk 上复用的通用字段：`SeqID`（自增整数，对外 API 的条目 ID）、`TagID`（分类标签，默认标签名常量 `UntaggedTagName = "未分类"`）、`IsEnabled`（停用开关）、`Flags`（bit0 `ChunkFlagRecommended` 是否可被推荐）、`ContentHash`（去重哈希，见 [归一化与内容哈希（去重核心）](#_3-归一化与内容哈希-去重核心)）。

#### API 投影：FAQEntry {#_1-2-api-投影-faqentry}

```go
type FAQEntry struct {
    ID                int64          `json:"id"`        // chunk.SeqID
    ChunkID           string         `json:"chunk_id"`
    KnowledgeID       string         `json:"knowledge_id"`
    KnowledgeBaseID   string         `json:"knowledge_base_id"`
    TagID             int64          `json:"tag_id"`
    TagName           string         `json:"tag_name"`
    IsEnabled         bool           `json:"is_enabled"`
    IsRecommended     bool           `json:"is_recommended"`
    StandardQuestion  string         `json:"standard_question"`
    SimilarQuestions  []string       `json:"similar_questions"`
    NegativeQuestions []string       `json:"negative_questions"`
    Answers           []string       `json:"answers"`
    AnswerStrategy    AnswerStrategy `json:"answer_strategy"`
    IndexMode         FAQIndexMode   `json:"index_mode"`
    Score             float64        `json:"score,omitempty"`            // 检索得分
    MatchType         MatchType      `json:"match_type,omitempty"`
    MatchedQuestion   string         `json:"matched_question,omitempty"` // 实际命中的问题文本
}
```

#### KB 级 FAQ 配置（FAQConfig） {#_1-3-kb-级-faq-配置-faqconfig}

| 配置 | 取值 | 默认 | 说明 |
| --- | --- | --- | --- |
| `index_mode` | `question_only` / `question_answer` | `question_answer` | 索引内容是否包含答案 |
| `question_index_mode` | `combined` / `separate` | `combined` | 标准问 + 相似问合成一个索引项，或每个问题独立索引项 |

`separate` 模式下每个相似问单独生成索引项，`SourceID = fmt.Sprintf("%s-%s", chunk.ID, hashQuestion(similarQ))`，支持相似问级别的精细增删。

### API 端点 {#_2-api-端点}

`internal/handler/faq.go`（路由注册于 `internal/router/routes_knowledge.go`，KB 门禁与知识库一致：读走 KBAccessRead，写走 KBAccessWrite；API Key 需 `ingest` / `retrieve` 能力）：

| 方法 | 路径 | 功能 |
| --- | --- | --- |
| GET | `/knowledge-bases/:id/faq/entries` | 条目列表（分页 / 标签 / 关键词 / 启用状态） |
| GET | `/knowledge-bases/:id/faq/entries/:entry_id` | 单条详情 |
| POST | `/knowledge-bases/:id/faq/entry` | 同步创建单条 |
| PUT | `/knowledge-bases/:id/faq/entries/:entry_id` | 更新单条（增量索引） |
| POST | `/knowledge-bases/:id/faq/entries` | 批量导入 / 更新（异步，append/replace） |
| POST | `/knowledge-bases/:id/faq/entries/:entry_id/similar-questions` | 追加相似问 |
| PUT | `/knowledge-bases/:id/faq/entries/fields` | 批量更新字段（启用 / 推荐 / 策略） |
| PUT | `/knowledge-bases/:id/faq/entries/tags` | 批量更新标签 |
| DELETE | `/knowledge-bases/:id/faq/entries` | 批量删除 |
| POST | `/knowledge-bases/:id/faq/search` | FAQ 检索（混合搜索） |
| GET | `/knowledge-bases/:id/faq/entries/export` | 导出（CSV / JSON） |
| GET | `/faq/import/progress/:task_id` | 导入任务进度 |
| PUT | `/knowledge-bases/:id/faq/import/last-result/display` | 导入结果面板显示状态（open/close） |

列表查询参数：`page` / `page_size`、`tag_id`（标签 seq_id，兼容旧版单标签）或 `tag_ids`（标签 UUID，逗号分隔，OR 语义）、`keyword` + `search_field`（`standard_question` / `similar_questions` / `answers`，缺省搜全部）、`sort_order`（`asc`，默认按更新时间倒序）、`is_enabled`（`true` / `false` 按启用状态筛选，不传返回全部）。

**写入校验**（`sanitizeFAQEntryPayload` + `checkFAQQuestionDuplicate`）：标准问必填；答案至少一个；`answer_strategy` 只能是 `all` / `random`（默认 `all`）；相似问 / 反例 / 答案去空白去重；并做四级重复检查——相似问 vs 标准问、相似问互查、反例 vs 标准问及相似问、DB 内跨条目冲突（返回详细冲突信息）。

### 归一化与内容哈希（去重核心） {#_3-归一化与内容哈希-去重核心}

FAQ 采用"**存储原始文本、按归一化文本判等**"的分层设计：

```go
// 写入：DB 保留原始数据，ContentHash 基于归一化副本
func (c *Chunk) SetFAQMetadata(meta *FAQChunkMetadata) error {
    meta.Sanitize()                          // 仅基础清理
    c.Metadata, _ = json.Marshal(meta)
    normalized := meta.Normalize()           // 归一化副本
    c.ContentHash = CalculateFAQContentHash(normalized)
    return nil
}
```

`NormalizeQuestion` 的处理链（顺序敏感）：去首尾空白 → 移除 URL → 转小写 → 去首尾标点（`？。，；、：！?.,;!:'"` 等）→ **繁体转简体** → **全角转半角** → 智能空格（中文之间去空格，英文 / 数字间保留）。

`CalculateFAQContentHash` = SHA256(归一化标准问 + 排序后相似问 + 排序后反例 + 排序后答案)。`internal/types/faq_test.go` 固化了哈希的关键不变式：大小写 / 标点不敏感、繁简不敏感、全半角不敏感、数组顺序不敏感、写入与读取路径一致。该哈希用于导入去重与克隆同步的条目配对。

### 与普通知识（Document）的区别 {#_5-与普通知识-document-的区别}

| 维度 | FAQ | Document |
| --- | --- | --- |
| KB 类型 | `faq` | `document` |
| Knowledge.Type | `faq`（每库通常一条聚合 Knowledge） | 文件 / `manual` / URL |
| Chunk 来源 | 用户直接录入结构化条目 | 解析器自动分块 |
| Chunk.ChunkType | `faq` | `text` / `image_ocr` / `summary` 等 |
| Metadata | `FAQChunkMetadata`（问 / 答 / 反例 / 策略） | 文档元数据（AI 生成问题等） |
| Chunk.Content | 由 `buildFAQChunkContent` 合成：`"Q: 标准问\nSimilar Questions:\n- ..."`；`question_answer` 模式追加 `Answers`；**反例问永不写入 Content（不参与索引）** | 原文片段 |
| ContentHash | 归一化去重哈希（核心机制） | 一般不使用 |
| 索引粒度 | 按 `question_index_mode` 一条或多条索引项 | 一 chunk 一索引项（父子分块另计） |
| 处理管线 | 同步创建 / 异步批量导入，即时索引生效 | 异步 DocReader 解析管线 |
| 检索后处理 | 负例过滤 + 迭代召回（见 [检索命中策略](#_6-检索命中策略)） | 常规融合重排 |
| 状态开关 | `is_enabled` + `is_recommended`（Flags）+ `answer_strategy` | `enable_status` |

条目更新走**增量索引**（`incrementalIndexFAQEntry`）：只对变化部分重新 embedding——标准问变化重索引；相似问逐个 diff 增删；答案变化仅在 `question_answer` 模式触发重索引；借助 `SourceID` 精确删除失效索引项。

### 克隆 / 共享同步机制 {#_7-克隆-共享同步机制}

`internal/application/service/faq_clone_sync.go`。触发场景：**知识库克隆（copy）** 与 **共享知识库内容同步**——克隆产生的目标库 FAQ chunk 是新记录，运营状态（启停 / 推荐 / 标签 / 答案策略）需要与源库对齐：

- **配对**：按 `ContentHash` 匹配源 / 目标条目，得到 `FAQChunkSyncPair{SrcChunkID, DstChunkID}`（归一化哈希保证繁简 / 全半角 / 顺序差异不破坏配对，`internal/types/faq_sync_test.go` 佐证）；
- **同步内容**：`IsEnabled` 启停状态、`Flags` 的 `ChunkFlagRecommended` 推荐位、`TagID` 标签归属、`AnswerStrategy` 答案策略；
- **索引侧生效**：DB 更新后批量刷新向量存储中对应索引项的 `enabled` / `tag` / `recommended` 标志，检索过滤立即生效（差异计算见 `internal/application/repository/chunk_faq_diff_test.go`）。

```mermaid
sequenceDiagram
    participant Src as "源 KB (FAQ)"
    participant Clone as "KB 克隆任务"
    participant Dst as "目标 KB (FAQ)"
    participant VS as "向量存储"
    Clone->>Src: 读取全部 FAQ chunk (含 ContentHash)
    Clone->>Dst: 复制 chunk (新 ID, 保留 metadata 与 hash)
    Clone->>Clone: 按 ContentHash 配对 (FAQChunkSyncPair)
    Clone->>Dst: 同步 IsEnabled / Recommended / TagID / AnswerStrategy
    Clone->>VS: 批量更新索引项标志 (enabled, tag, recommended)
    Note over Dst,VS: 目标库检索行为与源库运营状态一致
```

## 实现参考

以下路径均相对仓库根目录：

| 层 | 文件 |
| --- | --- |
| FAQ 类型与归一化 / 哈希 | `internal/types/faq.go`（及 `faq_test.go`、`faq_sync_test.go`） |
| FAQ Handler | `internal/handler/faq.go` |
| 条目 CRUD / 导出服务 | `internal/application/service/knowledge_faq.go` |
| 异步导入服务 | `internal/application/service/knowledge_faq_import.go` |
| 克隆 / 同步 | `internal/application/service/faq_clone_sync.go` |
| FAQ 检索后处理 | `internal/application/service/knowledgebase_search_faq.go` |
| KB 级 FAQ 配置 | `internal/types/knowledgebase.go`（`FAQConfig`） |
