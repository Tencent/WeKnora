# 数据源导入（Data Source）

数据源将飞书、Notion、Confluence、语雀等平台的内容持续同步到知识库。连接建立后，可按计划获取新增与修改；来源删除的内容按同步配置处理。

数据源在知识库中配置。打开目标知识库的编辑设置，进入「数据源」页签，新建连接并填写凭据，然后选择同步范围与周期。首次同步获取完整内容，后续同步根据连接器能力增量更新。

<Screenshot
  src="/screenshots/datasource-sync.png"
  caption="数据源：连接列表与同步状态"
  hint="展示已配置的数据源（类型、目标知识库、上次同步时间、状态）与同步日志入口。" />

连接器读取外部内容，调度器触发同步，服务层完成变更比较和知识入库。

## 建立连接并同步

1. 以空间管理员身份打开目标知识库的「数据源」设置。
2. 选择连接器，填写凭据并测试连接，确认能够列出所需资源。
3. 选择同步范围与周期，保存后发起首次同步。
4. 查看同步状态与日志，确认新增、更新、跳过和失败内容符合预期。

凭据更新需要提交完整配置，系统会在线验证。暂停数据源可停止后续计划同步；恢复后重新注册调度。

`sync_schedule` 使用包含秒的六段 cron，例如 `0 0 */6 * * *` 表示每六小时触发；空字符串表示仅手动同步。创建、编辑及恢复数据源时会校验表达式，无效值返回 HTTP 400，不改变已保存配置或已有定时任务。历史数据源若保存了无效表达式，需先修改为合法表达式或清空，再恢复同步。

## 选择连接器

| 连接器 | 类型标识 | 同步对象 |
| --- | --- | --- |
| 飞书 / Lark 知识库 | `feishu` / `lark` | Wiki 空间与节点 |
| 飞书云盘 / Lark Drive | `feishu_drive` / `lark_drive` | 指定云盘文件夹，见[飞书云盘接入](24-feishu-drive.md) |
| Notion | `notion` | 页面与数据库 |
| Confluence | `confluence` | Server / Data Center 或 Cloud 空间中的页面 |
| 语雀 | `yuque` | 知识库文档 |
| 钉钉文档 | `dingtalk` | 知识库、文件夹与在线文档 |
| 企业微信微盘 | `wecom_drive` | 授权可见的微盘空间、文件夹、普通文件、在线文档、在线表格与智能表格 |
| 腾讯 IMA | `ima` | 知识库中的文件与笔记 |
| GitLab | `gitlab` | 仓库指定分支/标签下的目录 |
| Seafile | `seafile` | 资料库中的目录与文件 |
| Nextcloud | `nextcloud` | WebDAV 目录与文件，见 [Nextcloud data source](26-nextcloud.md) |
| RSS / Atom | `rss` | 订阅源文章 |

各连接器支持的格式、认证与删除检测见参考部分。

## 检查变更与失败

首次同步获取选定范围的内容，后续按连接器游标和修改信息更新。删除检测受连接器与同步配置约束；RSS 的自然淘汰不作为源文档删除。同步失败时先查看日志中的凭据、资源可见性或解析错误，再测试连接并重试。

## 连接器与接口参考

### 连接器实现详解

#### 连接器能力对比

| | Feishu / Lark | Notion | Yuque（语雀） | RSS / Atom |
| --- | --- | --- | --- | --- |
| 源码目录 | `internal/datasource/connector/feishu/wiki/`（共享 `feishu/core/`） | `connector/notion/` | `connector/yuque/` | `connector/rss/` |
| 类型标识 | `feishu` / `lark` | `notion` | `yuque` | `rss` |
| 认证方式 | 企业自建应用 `app_id` + `app_secret`（tenant_access_token） | Internal Integration Token（`api_key`） | 个人/团队 Token（`api_token`，`X-Auth-Token` 头） | 无认证或自定义请求头（`auth_headers`） |
| 凭据字段 | `app_id`、`app_secret`、`base_url`（可选覆盖） | `api_key`（`base_url` 走 Settings） | `api_token`、`base_url`（私有化部署可选） | `auth_headers`（可选，属凭据）；`feed_urls` 属 Settings |
| 资源模型 | Wiki 空间 → 节点树（懒加载，`spaceID:nodeToken` 复合 ID） | 页面/数据库全量树（一次返回带 parent 关系） | 知识库（book/repo）扁平列表 | 每个 feed URL 一个资源（扁平） |
| 内容格式 | 导出 API → `.docx`/`.xlsx` 文件；drive 文件原样下载 | Block → Markdown；数据库转 Markdown 表格；附件下载 | `body` Markdown 原文（`.md`） | Readability 全文抽取 → HTML→Markdown |
| 增量机制 | 按内容 `obj_edit_time` 比对（cursor: `SpaceNodeTimes`） | 按页面/记录 `last_edited_time` 比对（cursor: `PageEditTimes`） | 按文档 `content_updated_at` 比对（cursor: `BookDocTimes`） | feed 信号指纹 + 内容 SHA-256 指纹双层比对 |
| 删除检测 | 支持（游标中有、当前树没有 → `IsDeleted`；部分列举失败时跳过删除检测） | 支持（区分"源端已删"与"用户取消勾选"，后者不报删除） | 支持 | 不支持（feed 天然滚动淘汰旧条目） |
| 流式可恢复同步 | 是（`StreamingConnector`，每 50 节点或 30 秒 checkpoint） | 否 | 否 | 否 |
| 限流应对 | 429 读 `Retry-After` + 指数退避（2s/4s/8s，最多 3 次重试）；5xx 重试 | — | 每次 `GetDocDetail` 间隔 300ms（个人 token 约 100 req/5min） | — |
| 部分失败 | 单文档失败生成带错误 metadata 的占位条目，继续同步 | 单页失败记日志跳过 | 单文档失败生成占位条目 | 单 feed 失败 → `PartialFetchError`；全部失败才算 fail |

#### Feishu / Lark（`connector/feishu/wiki/`）

云盘应用权限、文件夹授权、资源选择和解析模式取舍见[飞书云盘接入](24-feishu-drive.md)。默认 `blocks` 与 `export` 模式的图片、附件语义见下文；开启同步删除时会删除当前数据源对应的知识条目。

飞书与 Lark（国际版 open.larksuite.com）是部署在两朵隔离云上的同一产品，Wiki/docx/drive API 完全一致，因此**共用同一份连接器代码**，由 `feishu/core/region.go` 中的 `Region` 结构选择云端（`RegionFeishu` / `RegionLark`，分别对应类型 `feishu` / `lark`、API 域名 `open.feishu.cn` / `open.larksuite.com`）。`base_url` 凭据字段可显式覆盖（兼容历史上把 feishu 连接器指向 larksuite 的存量数据源）。

> **从旧版本升级**：解析模式改为数据源级配置后，升级到本版本有三处行为变化。
> 1. 环境变量 `FEISHU_DOCX_PARSE_MODE` 已废弃：仅在数据源未配置解析模式时作为回退读取并打印弃用警告，后续版本移除；在 `.env` 中显式设为 `export` 的部署升级后行为不变。
> 2. 未设置任何解析模式的存量飞书/Lark 数据源，默认解析模式由 `export` 变为 `blocks`。
> 3. 迁移会给所有存量飞书/Lark 数据源打一次性全量重同步标记：升级后的下一次同步（含计划增量）自动按全量执行，全部文档重新入库并重新计算 embedding/VLM 摘要，产生相应耗时与模型调用开销，完成后标记自动清除。

**应用权限**（飞书/Lark 开放平台 → 企业自建应用 → 权限管理；均为只读权限，开通后需创建并发布新版本才生效）。飞书与 Lark 的权限标识相同，但应用互不通用。

#### 飞书知识库（feishu / lark）所需权限

必选权限：

| 权限 | blocks 模式（默认） | export 模式 | 缺失时的表现 |
| --- | --- | --- | --- |
| `wiki:wiki:readonly` | 必选：列举知识库空间与节点树 | 必选 | 加载资源树失败 |
| `docx:document:readonly` | 必选：blocks API 读取新版文档正文 | 不需要 | docx 文档无法解析 |
| `drive:drive:readonly` | 必选：下载 docx 内嵌图片/附件、file 类型节点原文件 | 按需：仅同步 file 类型节点时需要 | 内嵌图片/附件或 file 节点下载失败 |
| `drive:export:readonly` | 按需：sheet/bitable 节点导出 xlsx；blocks 失败或正文为空时的回退导出 | 必选：docx/doc/sheet/bitable 全部走异步导出 | sheet/bitable 节点失败；blocks 回退不可用 |

可选增强权限（仅 blocks 渲染路径使用，缺失时同步不失败、对应能力降级）：

| 权限 | 用途 | 缺失时 |
| --- | --- | --- |
| `sheets:spreadsheet:readonly` | docx 内嵌电子表格转为 Markdown 表格 | 该块显示「无法读取」占位 |
| `bitable:app:readonly` | docx 内嵌多维表格转为 Markdown 表格 | 该块显示「无法读取」占位 |
| `board:whiteboard:node:read` | 画板（含思维导图/流程图）导出为图片内嵌正文 | 占位标记 |
| `contact:user.base:readonly` | @成员 显示真实姓名 | 降级为「@成员」 |
| `drive:drive.metadata:readonly` | 正文中的云文档引用回填文档标题 | 保持 URL 形式 |

#### 飞书云盘（feishu_drive / lark_drive）所需权限

不需要 `wiki:wiki:readonly`，其余与知识库连接器同源：

| 权限 | blocks 模式（默认） | export 模式 | 缺失时的表现 |
| --- | --- | --- | --- |
| `drive:drive:readonly` | 必选：列举文件夹、下载普通文件、下载 docx 内嵌图片/附件 | 必选：列举文件夹、下载普通文件 | 加载文件夹或同步报 403 |
| `docx:document:readonly` | 必选：blocks API 读取新版文档正文 | 不需要 | 云文档 docx 无法解析 |
| `drive:export:readonly` | 按需：表格/多维表格文件导出 xlsx；blocks 回退导出 | 必选：docx/doc/sheet/bitable 全部走异步导出 | 表格类文件失败；blocks 回退不可用 |

可选增强权限与知识库连接器完全相同（见上表），仅 blocks 渲染路径使用。

除上表推荐的只读最小集外，部分接口也接受替代权限（文件夹清单/文件下载可用 `drive:drive`、`space:document:retrieve`、`drive:file:download` 等，素材下载可用 `docs:document.media:download`，导出可用 `docs:document:export`），按最小授权原则不建议开通读写权限。另外，API 权限之外还有一层资源授权：知识库需要知识库管理员授权应用（见下文「节点级授权」的替代方式），云盘需要把目标文件夹分享给应用（见[飞书云盘接入](24-feishu-drive.md)）。

**节点级授权（无需把应用加入知识空间）**：数据源编辑页的资源步骤会先让用户选择**接入方式**——「链接方式」或「空间方式」：链接方式不加载知识空间列表，直接粘贴文档链接；空间方式才列举应用已加入的知识空间（应用不在任何知识空间时给出加入空间的指引，而不是在首屏直接报无空间成员）。在飞书文档页面右上角「… → 更多 → 添加文档应用」中把应用加为某个知识库节点的协作者（或把包含应用的群组设为该节点的协作者），应用即获得该节点及其下所有云文档的协作权限。然后在「链接方式」下把文档链接粘贴到「文档链接」输入框、点击「解析并添加」，即可把该节点作为同步根并同步其可读子节点（只粘贴链接未点「解析并添加」时，点「下一步」也会自动解析；未选择接入方式或仍然没有任何选中节点时会被拦在这一步，避免创建出无法同步的空资源数据源）；编辑数据源时若应用未加入空间会默认落在链接方式，已选链接根作为树根回显，取消勾选即可移除。`get_node` 只需节点阅读权限，列子节点只需父节点阅读权限，都不要求空间成员身份。也可以粘贴 `/docx/`、`/sheets/`、`/base/`、`/file/` 等云文档链接，但只有文档已挂载在知识库中时才能解析；不在知识库中的独立云文档本期不支持（会提示「该文档不在知识库中」）。飞书没有「列出应用被授权的全部文档」的接口，所以入口由用户粘贴链接提供，不能自动发现。

- **认证**（`core/client.go`）：`POST /open-apis/auth/v3/tenant_access_token/internal` 换取 tenant_access_token，带互斥锁缓存与过期刷新。
- **资源列举**（`ListResources`）：三级懒加载——`parentID==""` 列 Wiki 空间；`parentID==spaceID` 列空间顶层节点；`parentID=="spaceID:nodeToken"` 列该节点子节点。早期版本会预先递归整棵树，大 Wiki 会超时（issue #1672），现在递归只发生在同步时。`ResolveResourceAncestors` 通过 `GetWikiNode` 的 `parent_node_token` 逐级上溯，O(depth) 回显深层勾选。对已选但所属空间不可列举的节点（应用只是该节点的文档协作者），`ListResources("")` 会用 `GetWikiNode` 把它作为**隐式根节点**返回，编辑页因此能回显并取消勾选，无需额外持久化配置。
- **链接解析入口**（`POST /datasource/:id/resolve-resources` → `ResourceResolver.ResolveResources`）：把用户粘贴的文档链接或 Token 经 `get_node`（`core/links.go` 解析 URL，`/docx/` 等云文档链接附带 `obj_type`）解析为 `spaceID:nodeToken` 资源；缺失权限（131006）与不存在（131005）、不在知识库（131005 且 msg 含 `document is not in wiki`）分档提示。单次请求上限 20 条，前端对更多链接分批提交；`get_node` 与节点列举一样纳入主动限速（默认 80 次/分钟）。
- **目录映射**：同步时按 Wiki 节点树 / Drive 文件夹树在知识库内重建同名目录（`knowledges.folder_path`，目录名中的 `/` 等非法字符替换为 `_`）。**选中的同步根本身也镜像为顶层文件夹**——Wiki 空间以其名称建目录（如同步知识库「飞书知识库同步测试」→ 顶层出现 `飞书知识库同步测试/`），Drive 文件夹同理（如同步「测试1」→ 顶层出现 `测试1/`），因此一个知识库同时链接多个飞书数据源时可以一眼区分来源；根名解析失败时退回根不落目录的旧行为，同步不失败；通过「文档链接」选中的链接根（应用只是节点协作者、无法列举空间）改用该节点标题作为顶层目录。Wiki 侧通过节点时间和目标路径指纹识别改名/移动，祖先目录变化也会触发后代文档重新归档；Drive 侧目录改名/文件移动不改变文件修改时间，增量同步不感知，需手动全量同步刷新目录结构；节点删除时文档跟随删除（彻底删除，不可恢复，可在数据源关闭"同步删除"）。Wiki 快捷方式仅在同一次完整列举中包含独立的原节点子树时去重；原节点不在同步范围内或列举不完整时保留快捷方式及其子节点。存量数据源升级后会在下一次同步（含增量）自动按全量执行一次完成目录收敛，无需手动操作。**Wiki 删除对账需二次确认**：子节点列表按权限过滤，子节点被单独收回权限或移出同步范围时也会从列表消失；删除前会对每个消失节点调用 `get_node`，只有确认不存在（131005）才删除，仍在、无权限（131006）或确认失败时保留该节点与游标、不删除知识条目（确认失败另记一条失败项）。因此权限被收回不会自动删除知识库里的条目，需要手动取消勾选该资源或删除知识。
- **docx 解析模式**（数据源编辑页 → 解析模式，配置存于数据源级 `settings.parse_mode`，新建默认 `blocks`）：旧数据源未显式设置时显示“使用服务器配置”，保存其他设置不会改变其解析方式；也可选择该选项恢复服务器回退配置。有效解析模式改变后，下一次同步（含增量）会重新抓取已有 docx，无需源文档再次修改。
  - `blocks`（默认）→ blocks API 逐块读取并转为 GFM Markdown（`core/blocks.go`/`markdown.go`），保留代码块语言、LaTeX 公式（`$...$`）、原生表格（**合并单元格拆分为独立单元格并填充左上值**，列对齐随源文档）、任务列表、分栏、高亮块等；文档内嵌的电子表格/多维表格块直接转为文档内 Markdown 表格（合并单元格同样以左上值填充）；文档小组件中的时间轴转为 Markdown 列表；覆盖不到的块类型（会话卡片、OKR、议程等无公开内容 API 的少数类型）降级为占位标记，不影响文档其余部分；
  - `export` → 异步导出 API（`POST /drive/v1/export_tasks`）导出 `.docx` 走通用文档解析。
  - `doc`（旧版文档）/`sheet`/`bitable` 不受此开关影响，仍走导出通道。
  - 取舍：**blocks** 快、保留 docx 内 file block 附件、需 `docx:document:readonly`；**export** 慢（异步导出 + docreader 解析）、丢失 docx 内附件、但解析表现与普通 docx 手工上传完全一致。只要正文与附件用默认 blocks 即可；需要与上传流程一致的解析表现时选 export。
- **内嵌对象**（blocks 模式）：
  - **图片**：下载后存入 WeKnora 存储，Markdown 正文内嵌 WeKnora 持久图片地址；配置了 VLM 的知识库会自动生成 OCR/描述子分块（未配置则仅保留图片，不报错）。**画板**（block 43）经官方 `download_as_image` 接口导出为图片走同一管线，无权限/失败时降级占位（需应用具备 `board:whiteboard:node:read` 权限）。单篇超过 30 个图片/画板块时，正文自动走原生 docx 导出解析，避免超出内联图片预算；已列出的 file block 附件仍单独同步并关联父文档。导出失败会记录失败并在后续同步重试，不会入库带有未处理 base64 的正文。
  - **文档类附件**（PDF/Markdown/Excel/PPT/Word 等）：下载后作为独立知识入库，落在父文档同目录，文件名用附件自身名称；父文档元数据与附件元数据互相记录对方 ID，正文中附件位置以文件名列表展示。同字节文件在多个文档出现时共享同一份知识（去重）。
  - **电子表格/多维表格块**：转为 GFM 内联表格（非独立文件），检索时保持文档上下文。
  - **视频**：不存储不解析，正文留占位与飞书原链接。
- **mention 渲染增强**（blocks 模式，缺权限时同步不失败，仅降级展示）：
  - `mention_user`（@成员）：经 contacts API 反查 open_id 显示真实姓名，需 `contact:user.base:readonly`，缺失时降级为「@成员」；
  - `mention_doc`（云文档引用）：经 `POST /drive/v1/metas/batch_query` 批量回填文档标题（≤200/次），需 `drive:drive.metadata:readonly`；无权限（970003）、文档已删（970005）或接口失败时回退为 `[URL](URL)` 形式；
  - 时间轴等文档小组件块无公开读取 API，渲染为占位注记，不影响文档其余部分。
- **内容抓取**（`fetchNodeContent`）按 `obj_type` 分派：
  - `docx`/`doc` → 按上述解析模式分派；
  - `sheet`/`bitable` → 导出 `.xlsx`；
  - `file` → drive 原文件下载（PDF/Word/图片等）；
  - `mindnote`/`slides` → **跳过**（无内容读取 API），并通过 `fetchTally` 统计输出 `discovered/fetched/failed/skipped_unsupported by_type` 摘要日志，解释"发现 13 篇为何只同步了 3 篇"（issue #2136）。
- **增量逻辑**：Wiki 游标 `FeishuCursor.SpaceNodeTimes` 保存 `resourceID → nodeToken → 变更键`，由 `obj_edit_time`、`node_edit_time` 的较新值、目标路径指纹以及 docx 的有效解析模式组成，同时识别内容编辑和祖先目录改名/移动；文档源更新时间仍保留内容编辑时间。旧格式游标会刷新一次以升级格式。抓取失败的节点**不推进游标**（保留旧变更键，下次重试），避免瞬时导出失败导致文档被永久跳过。
- **FetchStream / FetchFullStream**：增量按变更键跳过未修改文档；全量重新抓取全部文档，同时保留旧游标中的删除基线，只有完整列举后才确认删除。若用户直接勾选的单个 Wiki 节点或云盘子资源在源端被删除（Wiki `131005` / Drive `1061003`），会按已删资源对账其知识条目并继续同步其余勾选资源，不会中断整轮同步（权限不足等非 404 错误仍按失败中止并保留知识条目）。中途 checkpoint 保留尚未遍历的旧节点，抓取失败的节点会在后续同步重试。每处理 `FeishuStreamCheckpointInterval = 50` 个节点、或距上次 checkpoint 超过 `FeishuStreamCheckpointMaxInterval = 30s` 就落盘一次游标——后者兜底"少量文档但每篇导出都极慢（被限流）"导致 2 小时超时前从未 checkpoint 的场景。
- **错误分类**（`feishuFailure`）：把原始错误归类为稳定 i18n code（`feishu_auth_or_permission` / `feishu_rate_limited` / `feishu_timeout` / `feishu_server_unavailable` / `feishu_api_error`(+code) / `sync_failed`），前端本地化展示；原始 status/body/log_id 只留在服务端日志。

#### GitLab（`connector/gitlab/`）

在数据源中选 GitLab，填写 credentials.base_url 与 access_token，然后选择项目、分支或标签及目录。Token 必须能读取所选项目的仓库；私有项目的可见性由 GitLab 凭据决定。

`config.settings.projects` 为非空数组，每项包含字符串 project_id、可选 ref 和 paths。ref 留空使用默认分支；paths 留空选整个仓库，目录使用相对路径与正斜杠。先验证凭据并浏览资源，再保存定时同步。

流式同步支持恢复检查点；增量通过仓库提交差异更新文件，源端删除按 sync_deletions 处理。选择的仓库文件仍经过 WeKnora 文件类型、大小与解析引擎校验，并非所有代码或二进制文件都可直接入库。不同路径下内容完全相同的文件（如各子目录的 README 模板）会作为独立知识保留，重复判定只在同一数据源、同一文件路径内生效。

```json
{"credentials":{"base_url":"https://gitlab.example.com","access_token":"<token>"},"settings":{"projects":[{"project_id":"123","ref":"main","paths":["docs"]}]}}
```

#### Seafile（`connector/seafile/`）

1. 获取 Seafile 账号的用户 API Token，确认该账号对目标资料库有读取权限。
2. 添加「Seafile」数据源，填写 Seafile 地址（支持部署路径前缀）和 API Token。私网部署或独立 fileserver 地址需先加入 `SSRF_WHITELIST`。
3. 测试连接后，在资源树中勾选同一资料库内的根目录、目录或文件；加密资料库和不支持的文件格式不会出现在选择器中。
4. 发起首次同步；文件按 `<资料库名>/<资料库内路径>` 进入知识库，来源显示为「Seafile」。

连接器支持定时、增量、流式检查点及同步删除。同步逐层扫描目录，以「对象 ID + 修改时间 + 大小」比较文件指纹，只下载需要更新的文件；下载经过 API 获取链接、fileserver 获取内容两步，fileserver 请求不携带令牌。每 50 次游标变更保存检查点，中断后从检查点继续。

单文件获取失败不阻断其他文件，已知路径保留待重试状态；目录扫描失败或 `Retry-After` 超过 60 秒时停止本轮并暂停删除对账。删除知识条目受「同步删除」开关控制，单文件大小沿用 `MAX_FILE_SIZE_MB`。已同步的数据源不能改绑其他资料库，需新建数据源。

配置、格式限制、失败恢复与删除边界见 [Seafile 接入](25-seafile.md)。

#### 腾讯 IMA（`connector/ima/`）

填写 credentials.client_id 和 api_key；base_url 可选，默认 `https://ima.qq.com`。资源列表是该凭据可见的 IMA 知识库（扁平列表，不展开目录），选择结果保存为 config.resource_ids；同步时递归遍历所选知识库中的全部子文件夹。源端授权失败或资源不可见时，先检查 IMA 凭据及知识库访问权。

可下载文件进入文档解析，网页类按 URL 获取；笔记通过 note OpenAPI 读取正文。AI 会话和视频解析没有可用正文读取入口，会被跳过。支持全量与增量同步：按知识库、父目录和标题建立稳定身份，同名文件替换后 media_id 改变会触发更新；完整列举成功后才检测删除。

```json
{"credentials":{"client_id":"<client-id>","api_key":"<api-key>"},"resource_ids":["<resource-id-from-tree>"]}
```

飞书/Lark 同步记录的更新时间取内容编辑时间，避免仅凭 Wiki 节点操作时间遗漏正文变化。GitLab 与 IMA 都支持删除检测；RSS 的自然滚动淘汰不视为删除。

#### Notion（`connector/notion/`）

- **认证**：Internal Integration Token（凭据字段 `api_key`），API 版本 `NotionAPIVersion = "2026-03-11"`，默认 `https://api.notion.com`（`Settings.base_url` 可覆盖）。
- **资源列举**：Search API 一次拉取全部可见页面与数据库，返回带 `ParentID` 的完整树（因此 `parentID != ""` 的懒加载请求直接返回空；`ResolveResourceAncestors` 亦无需额外处理）。`resolveParentID` 处理 2025-09-03+ API 的 `data_source` 对象：其 `parent` 指向数据库容器，真实工作区位置要看 `database_parent`。
- **抓取**：`fetchPage` 递归处理页面——`GetBlockChildrenAll` 拉块 → `BlocksToMarkdown`（`markdown.go`）转 Markdown；`file_upload` 型文件块先 `ResolveBlock` 换临时下载 URL；**附件**（PDF 等，图片除外——图片已以 `![](url)` 内联在 Markdown 中）作为独立条目下载入库；`child_page` / `child_database` 块递归下钻。数据库两种形态：整库渲染成一张 Markdown 表格（`buildDatabaseItem`，含每条记录的块内容附录），数据库记录单独出现时按"属性列表 + 块内容"渲染（`buildRecordItem`）。属性提取 `propertyToString` 通用地跟随 `type` 链，覆盖全部 22 种属性类型；属性名按字母序排序保证增量比对的确定性。
- **增量逻辑**：首次同步（游标为空）直接委托 `FetchAll` 并用返回条目的 `UpdatedAt` 构建游标；后续同步 `discoverAllResources` 用 Search API + BFS 圈定选中根下的全部后代，逐页比对 `last_edited_time`。数据库走 `fetchDatabaseIncremental`：任一记录变更就整表重建。
- **删除与取消勾选的区分**：源端消失的页面报 `IsDeleted`；仍可见但因用户取消勾选祖先而不再可达的页面进入 excluded 集合，**不会**被误报为删除。`computeExcludedSet` 同时保证"用户从未见过的新页面"不被排除——选中的父节点仍会自动带上新子页面。

#### Confluence（`connector/confluence/`）

支持 Confluence Server / Data Center 与 Confluence Cloud。Server/DC 可使用个人访问令牌（PAT，Bearer 认证）或用户名与密码（HTTP Basic）；Cloud 使用邮箱与 API token（HTTP Basic）。

| 字段 | 必填 | 说明 |
| --- | --- | --- |
| `edition` | 否 | `server`（默认，Server / Data Center）或 `cloud` |
| `base_url` | 是 | Confluence 地址，缺少协议时补 `https://`；Cloud 填 `https://<站点>.atlassian.net` 时自动补 `/wiki` |
| `username` | Basic 认证必填 | Server/DC 用户名；Cloud 为 Atlassian 账号邮箱；Server/DC 使用 PAT 时可留空 |
| `token` | 否 | Server/DC 个人访问令牌；填写后优先使用 Bearer 认证，无需用户名和密码；Cloud 不使用此字段 |
| `password` | Server/DC 未填 PAT 时必填 | Server/DC 账号密码 |
| `api_token` | Cloud 必填 | 在 Atlassian 账号的 API tokens 页面创建 |

`edition`、`base_url`、`username` 不属于密钥，界面会同时写入 Settings 以便编辑时回显；`token` / `password` / `api_token` 只存加密凭据。

Server/DC PAT 适用于 Confluence 7.9 及以上版本，可在个人设置的 Personal access tokens 中创建，详见 [Atlassian 官方说明](https://confluence.atlassian.com/enterprise/using-personal-access-tokens-1026032365.html)。连接测试、空间与页面读取以及同源私有图片下载使用同一种认证方式。

<Screenshot
  src="/screenshots/datasource-confluence-pat.png"
  caption="Confluence Server/DC 数据源：使用个人访问令牌"
  hint="Server / Data Center 凭据表单：填写 PAT 后，用户名和密码可留空。截图使用本地模拟配置和示例令牌。" />

- **范围**：资源列表是凭据可见的空间（扁平列表），至少选择一个空间；同步空间内全部已发布页面，不导入博客文章；PDF/Office 附件可按下面的设置启用。
- **内容**：取页面渲染后的 HTML 转为 Markdown（每页一个 `.md` 条目），正文为空时仅保留标题。条目 metadata 带 `space_key`、`space_name`、`page_id`，有作者时带 `creator`。
- **增量**：按页面版本号比对，版本未变的页面跳过。实现了流式同步，每页入库后保存游标；全量同步的中途游标同时保留上次的页面基线，任务重试可续传，也能继续对账删除。
- **删除保护**：所选空间不可访问、页面列表为空而上次有内容，或本次消失的页面不少于 20 个且占上次页面数 80% 以上时，整次同步报错，不执行删除。开启同步删除后，其余情况下消失的页面按删除处理。
- **错误**：单页失败生成带错误信息的占位条目并继续；错误码为 `confluence_auth_or_permission`、`confluence_not_found`、`confluence_rate_limited`、`confluence_server_unavailable`、`confluence_api_error`、`confluence_sync_failed`，原始响应只记服务端日志。

```json
{"credentials":{"edition":"cloud","base_url":"https://team.atlassian.net","username":"me@example.com","api_token":"<token>"},"resource_ids":["<space-id>"]}
```

**可选附件同步**：在数据源配置的 `settings` 中设置 `"sync_attachments": true`（默认关闭；目前通过数据源 API 配置，没有新增 UI 开关）。连接器使用 [Server/DC 附件列表](https://developer.atlassian.com/server/confluence/rest/v951/api-group-attachments/) 或 [Cloud v2 附件列表](https://developer.atlassian.com/cloud/confluence/rest/v2/api-group-attachment/#api-pages-id-attachments-get)，将 `.pdf`、`.doc`、`.docx`、`.ppt`、`.pptx`、`.xls`、`.xlsx` 文件分别作为知识条目交给现有文件入库/解析流水线。其它扩展名不在此同步范围；内联图片继续沿用页面图片处理。

**正文增量同步范围**：连接器根据页面自身的版本判断是否重新抓取正文。只更新正文里引用的附件图片，或只编辑被 `include` / `excerpt-include` 引用的其他页面时，如果当前页面的版本号未变，增量同步会跳过正文。这与上面的独立附件同步不同。要刷新受影响的正文，可以在 Confluence 保存该页面的新版本，或在 WeKnora 手动触发一次全量同步。

- 单附件上限为 20 MiB，既检查声明大小，也限制实际读取字节数。文件 metadata 保留来源页面标题/URL、附件 ID/版本与更新时间。下载沿用现有 Confluence 同源及上下文路径边界；跨域下载重定向会明确失败，不放宽凭据转发规则。依赖跨域 CDN 重定向的 Cloud 文件目前不支持下载。
- 附件独立于页面正文版本检查。页面不变但附件更新时，只重新导入变更附件；稳定子项 ID 保持来源身份，复用已有文件替换逻辑。入库确认不代表异步解析已完成，解析进度仍在文档任务中查看。
- 下载或入库失败时记录失败并中断本轮，保留该附件的旧文件及已确认的先前进度。修复失败原因后重试；全量同步的重试也会从已确认附件继续。大小超限等持续失败需要先处理源文件。已同步文件被改名为不支持的扩展名时会报告失败并保留旧文件，避免误判为删除。
- 完整附件列表中消失的文件，以及被确认删除页面的已知附件，均通过原有 `sync_deletions` 开关处理。分页失败时不推断删除；删除失败时不确认游标，后续重试仍会看到待删除项。关闭附件同步不删除已有文件，并保留其状态供重新开启时对账；页面删除仍受原有删除检测和保护阈值约束。

非机密设置示例（合并到现有 `settings`，保留其它配置）：

```json
{"settings":{"sync_attachments":true}}
```


#### Yuque 语雀（`connector/yuque/`）

- **认证**：个人 Token（语雀设置 → Token）或团队 Token，凭据字段 `api_token`（请求头 `X-Auth-Token`）+ 可选 `base_url`（企业私有化域名，缺 scheme 自动补 `https://`）。
- **资源列举**：`GET /api/v2/user` 判断 token 身份——`type=="Group"` 为团队 token，直接列团队 repo；否则列个人 repo + 已加入 group 的 repo（用户未加入任何 group 时语雀返回 404，按空处理）。输出扁平的 `book` 资源列表，按 ExternalID 稳定排序。
- **抓取**（`walk`，全量/增量共用）：`ListBookDocs` 列文档 → 过滤 `type != "Doc"`（跳过 Sheet/Thread/Board/Table）与 `status != "1"`（跳过草稿）→ 每次 `GetDocDetail` 之间 sleep 300ms 规避限流 → `format` 为 `markdown`/`lake` 时取 `body` Markdown 原文入库（其他格式如 html 防御性跳过并记 `skip_reason`）。
- **增量逻辑**：游标 `yuqueCursor.BookDocTimes`（`bookID → docID → content_updated_at`），一致则跳过。删除检测：游标里有、当前列表没有 → `IsDeleted`。
- **目录结构（`settings` 配置项）**：默认所有文档平铺在知识库根目录。两个键控制这一点：
  - **`folder_mode`**（默认 `none`）：`none` 输出裸的 `<标题>.md`，与历史行为逐字节一致；`toc` 按书的目录层级拼出 `<书名>/<分组>/…/<标题>.md`。前端在**新建**数据源时写入 `toc`，已有数据源保持 `none`，因此升级不会改变现有来源的行为。
  - **`toc_only`**（默认 `false`）：只让出现在该书目录节点列表中的文档入库。**仅在 `folder_mode=toc` 时生效**——目录只在该模式下才会被拉取，平铺模式下这个键不起作用。判据是"是否出现在目录中"，不是"是否有路径"——挂在目录下但未归入任何分组的文档仍会保留。**它是准入过滤器，不是清理器**：被过滤的文档只是不入库，已经同步进知识库的副本原样保留，不会被报成删除。语雀 Web UI 不显示"通过 API 创建、从未挂到目录"的文档，若把这类文档判为已删除，其内容会在源端和知识库两侧都不可达。
- **目录归属**：`toc` 开启后目录由连接器托管——在知识库里手动调整过的目录，会在该文档下次同步时被覆盖回语雀的结构。
- **注意 / 限制**：
  - **切换目录模式后跑一次全量同步**：已有数据源修改 `folder_mode` 后，增量同步只会移动内容有变化的文档；手动触发一次全量同步，已导入的文档才会整体按新模式重新归位。
  - **仅在语雀目录中移动文档不会立即反映**：增量同步按 `content_updated_at` 判断变化，只调整目录位置、未改内容的文档，会在下次内容变更或全量同步时移到新目录。
  - **`toc_only` 不会移除已导入的文档**：开启后被过滤掉的文档不再同步，知识库中已有的副本原样保留，之后它在语雀被删除也不会同步删除，需要时请在知识库中手动清理。

#### 钉钉文档（`connector/dingtalk/`）

- **认证**：企业内部应用 Client ID、Client Secret 和有目标知识库访问权限的操作人 Union ID；开通 `Wiki.Workspace.Read`、`Wiki.Node.Read`、`Storage.File.Read` 后发布应用。
- **范围**：选择知识库、文件夹或单篇 `ALIDOC/adoc` 在线文档，通过公开 Wiki / Blocks API 转为 Markdown。当前不导入钉钉表格，也不依赖异步导出回调。
- **上传文件（默认关闭）**：`Settings.include_uploaded_files`（默认 `false`）开启后，所选范围内钉盘中的普通上传附件（`FILE/DOCUMENT` 的 `docx` / `pptx` / `xlsx` / `pdf`）会被下载并交给 WeKnora 自带解析器入库，文件名保留原扩展名、按扩展名选择解析器；单个文件上限 64 MiB，超出上限记录为文件失败并提示压缩或拆分，本轮不重复下载（重签名只会拿到同样的字节）。即使本轮待处理文件全部超限，也记为部分成功并保留后续定时同步；失败文件不推进成功版本游标，压缩或拆分后可在后续同步恢复。下载失败（401/403/404 等）会重新申请签名后重试，最多 3 次。
- **开关的默认值与成本**：`include_uploaded_files` 未设置或非法值一律按 `false` 处理，因此**存量数据源升级后的下一次同步（含增量同步）行为不变**，不会突然开始下载和向量化附件。打开后，这些文件的正文会进入知识库，占用存储并产生 embedding 成本；不需要时请保持关闭。关闭时连接校验、资源列表和同步都会跳过上传附件，同步日志给出的原因是 `include_uploaded_files` 未启用，而不是类型不支持。
- **开关的作用点**：测试连接（校验）、资源选择列表、全量同步与增量同步共用同一个判据，一处关闭即处处一致。
- **保留目录结构**：开启 `settings.preserve_folder_structure` 后，以工作区名为根目录保留来源层级。默认关闭，不改变已有数据源的导入路径；同一文档不因选择整个工作区、子目录或单篇文档而产生不同路径。
- **更新已有目录**：开启后仅新读取的文档使用新结构。需要整理全部已导入内容时，手动执行一次全量同步。开启期间，来源目录由连接器管理，手动调整的本地目录可能在后续同步时被覆盖。
- **目录与文件范围分别设置**：目录开关只影响入库路径；`include_uploaded_files` 决定是否导入上传到钉盘的 Office/PDF 等文件。在线文档不受后者影响。目录深度和长度仍遵循知识库路径限制。
- **同步**：按文档 `modifiedTimestamp`（毫秒）增量读取，缺失时回退 `modifiedTime`；合并重叠选择。全量同步也会对照上次游标对账删除，避免 `sync_mode=full` 漏删。目录遍历不完整时暂缓删除。
- **正文**：公开 Blocks API 只返回文档根下的一级块；高亮块等容器若响应里带有 `children` 会继续渲染，否则在元数据中标记 `nested_blocks_unavailable`，避免把残缺正文当成完整成功。
- **校验**：测试连接会列出知识库、探测根节点列表，并在根下存在在线文档时试读 Blocks；对已开启摄取的上传文件只解析存储位置并申请下载 URL，不下载正文，以便尽早发现缺少 `Wiki.Node.Read` / `Storage.File.Read`，同时让校验对多兆字节文件保持廉价。
- **失败与恢复**：资源失效不阻断其他范围；失败范围和正文失败文档保留旧版本以便重试。任一范围无法完整扫描时暂缓删除，并保留待核对记录。失效的单独选择需要检查权限或重新选择。
- **删除开关**：开启同步删除才移除确认在源端删除的本地知识；不可访问的资源不会直接视为已删除。

#### 企业微信微盘（`connector/wecomdrive/`）

连接器使用企业微信智能机器人的 **Bot ID 和 Secret**，按 [企业微信官方 CLI](https://github.com/WecomTeam/wecom-cli) 使用的协议直接请求企微服务。WeKnora 服务端无需安装 CLI。该协议的可用能力由企微动态下发，可能随服务版本变化。

**授权和首次同步**

1. 在企业微信客户端依次打开「工作台 → 智能机器人 → 创建机器人 → 手动创建」。选择「API 模式 → 使用长连接」，保存 Bot ID 和 Secret，设置可见范围并保存机器人。详见[获取机器人凭据](https://open.work.weixin.qq.com/help2/pc/cat?doc_id=21677)。
2. 打开「智能机器人 → 管理」，编辑该机器人，在「可使用权限 → 去授权」启用「搜索与获取微盘文件内容」和「搜索与获取文档内容」。企业开启审批时，需等管理员批准。详见[企微授权与审批说明](https://open.work.weixin.qq.com/help2/pc/21676)。
3. 在目标知识库的「数据源」中选择「企业微信微盘」，填写凭据并测试连接。此步骤验证机器人身份和微盘空间列表权限。在线文档权限在读取具体文档时检验。
4. 「选择范围」默认列出可见的微盘空间。展开空间逐级浏览，或按名称搜索，勾选至少一项。建议先选一个小文件夹，手动同步，确认普通文件、在线文档和表格内容均可检索后再扩大范围并开启定时同步。

**同步范围与权限**

- 只能看到企微返回给当前授权身份的资源。空间和文件夹会递归同步后续新增内容。单独勾选文件只跟踪该文件。搜索用于选取文件，后续的搜索命中不会自动加入范围。如果空间列表中找不到目标文件，可尝试按名称搜索。
- **导入后由知识库权限控制访问**。连接器不复制微盘成员权限。取消勾选、撤销授权或源端删除都不会自动删除知识库中的副本。请先确认目标知识库的可见范围，必要时从知识库移除已导入内容。
- 授权过期后需在企微重新授权并重试。更换 Bot ID 时会暂停旧范围，重新选取并保存后才恢复同步。凭据写入沿用数据源的加密配置，部署时应设置 `SYSTEM_AES_KEY`。

**内容与增量更新**

| 来源 | 同步方式 |
| --- | --- |
| 普通文件 | 下载知识库支持的文件格式，按路径、大小和修改时间判断变更。无可靠时间时按内容比较 |
| 在线文档 | 读取 Markdown 正文 |
| 在线表格 | 按工作表读取 CSV 数据，以工作表名分节，合并为一份 Markdown |
| 智能表格 | 按子表分页读取授权可见记录，保留字段名和显示值。仪表盘、图片和附件正文不导入 |

在线文档和表格每次增量同步会读取内容并比较摘要，只有路径或内容变化才重新入库。工作簿为空、工作表或记录页读取失败时会跳过整份表格，保留原有版本。单文件失败可在同步日志中查看，后续同步会重试。在线幻灯片、智能主页、收集表等类型暂不支持。

**分页与限流**

- 选取资源时，每次向企微请求最多 100 项。点击「加载更多」继续浏览，加载失败后可重试当前页，之前的列表和勾选项会保留。某一页的文件可能全部因格式不受支持而被过滤，有下一页时仍可继续加载。
- 同步会逐页处理目录，在请求下一页前保存已成功入库文件的指纹。任务重试时会重新列目录，有可靠修改时间且指纹未变的普通文件会跳过下载。在线内容仍需重新读取，若单次同步接近 2 小时的任务时限，建议分批选择子目录。
- 同一服务进程内，同一 Bot 的微盘和文档请求至少间隔 1.5 秒。遇到企微错误码 `850005` 或 HTTP 429，等待 30 秒后重试当前请求，最多重试两次。仍被限流时，后台会保留进度，交由任务队列重试。等待队列重试期间，同步状态保持「运行中」。重试次数耗尽后才记为失败，已启用的定时同步保持开启。

**本地验证**

在已安装 Go 的 macOS 或 Linux 终端中，从仓库根目录运行 `./scripts/test_wecom_drive.sh`，按提示输入 Bot ID 和 Secret。脚本不会修改微盘或写入知识库。

1. 启动后列出可见空间，每页最多 20 项。输入编号进入目录，`n` 下一页或重试，`p` 上一页，`b` 返回上级。输入 `s` 回到空间列表，或输入 `/关键词` 搜索。
2. 输入普通文件编号即可下载。脚本会校验文件大小，显示保存路径、字节数和 SHA-256。文件以随机文件名保存在本机私有临时目录中，保留扩展名，重复下载会创建新文件。退出后文件保留，验证完请自行删除。
3. 输入在线文档或表格编号可预览内容。输入 `u` 可粘贴企微在线文档链接验证正文权限，脚本只使用文档 ID，忽略分享参数。输入 `q` 查看结果并退出。

终端会显示资源名称及最多 500 个字符的在线内容预览，请勿公开含有企业数据的终端记录。

#### RSS / Atom（`connector/rss/`）

- **配置**：`feed_urls`（换行/逗号分隔，多条去重）存放在 **Settings**（非机密，UI 可直接编辑）；`auth_headers`（`Name: Value` 每行一条，仅附加在 feed 请求上、绝不发给第三方文章页）存放在 **Credentials** 并加密。`HasConfiguredCredentials` 对 RSS 特判：只有 `auth_headers` 才算已配置凭据。
- **抓取**：`gofeed` 解析 RSS/Atom/JSON feed；条目有链接时抓原文页过 readability 抽取器，成功则以全文为准，失败回退 feed 自带内容（`content:encoded`/`description`）；HTML 经 `html-to-markdown/v2` 转 Markdown。条目 ID 取 `GUID > Link > Title` 第一个非空值。
- **增量逻辑**：双层指纹——先比 feed 侧信号指纹（`feedSignalFingerprint`，未变则连原文页都不抓）；再比抓取后内容的 SHA-256 指纹。**不支持删除同步**（feed 会自然淘汰旧条目）。
- **部分失败**：单个 feed 抓取/解析失败时沿用旧游标（`copyFeedCursor`）并继续其余 feed，最终以 `datasource.PartialFetchError` 上报（SyncLog 记 `partial`）；全部 feed 都失败才整体报错。

### 数据源生命周期与 REST API

路由注册在 `internal/router/routes_infra.go` 的 `RegisterDataSourceRoutes`（列表、详情、同步日志为 Viewer+，其余操作 Admin+；API Key 需 `manage_datasources` 或 full-access）：

| 方法与路径 | 权限 | 说明 |
| --- | --- | --- |
| `GET /api/v1/datasource/types` | Viewer | 可用连接器元数据列表（`ListAvailableConnectors`，按 Priority 排序） |
| `POST /api/v1/datasource/validate-credentials` | Admin | 用裸凭据测试连通性（不落库），供创建向导的"测试连接"按钮 |
| `POST /api/v1/datasource` | Admin | 创建数据源（校验 KB 归属租户 → 校验连接器类型 → 在线 Validate → 落库 → 注册 cron） |
| `GET /api/v1/datasource?kb_id=` | Viewer | 按知识库列出数据源（附带最近一次 SyncLog） |
| `GET /api/v1/datasource/:id` | Viewer | 详情 |
| `PUT /api/v1/datasource/:id` | Admin | 更新（凭据字段被忽略；配置实际变化且已有凭据时才触发在线校验；同步更新 cron） |
| `DELETE /api/v1/datasource/:id` | Admin | 软删除 + 移除 cron + 取消 pending/running 的 SyncLog |
| `PUT /api/v1/datasource/:id/credentials` | Admin | 原子替换凭据（见[凭据加密存储](#凭据加密存储)） |
| `DELETE /api/v1/datasource/:id/credentials/:field` | Admin | 清空凭据（field 只接受 `credentials`） |
| `POST /api/v1/datasource/:id/validate` | Admin | 对已存数据源做连接测试；失败置 `status=error`，成功清除 error 状态 |
| `GET /api/v1/datasource/:id/resources?parent_id=` | Admin | 默认返回资源数组，`parent_id` 指定父目录。微盘可传 `page_size`（1–100）或 `cursor` 获取单页对象，包含 `resources` 和可选的 `next_cursor` |
| `POST /api/v1/datasource/:id/resource-ancestors` | Admin | 解析选中资源的祖先链（编辑时回显深层勾选） |
| `POST /api/v1/datasource/:id/sync` | Admin | 手动触发同步（创建 SyncLog + 入队 Asynq 任务） |
| `POST /api/v1/datasource/:id/pause` / `resume` | Admin | 暂停/恢复（同时移除/重挂 cron） |
| `GET /api/v1/datasource/:id/logs`、`GET /api/v1/datasource/logs/:log_id` | Viewer | 同步历史 |

所有 `:id` 路径都先经 `getOwnedDataSource` → `getOwnedKnowledgeBase` 做**租户隔离**校验（数据源归属的 KB 必须属于当前租户，且通过 API Key 的 KB 授权检查）。

生命周期状态流转：

```mermaid
flowchart LR
    A["创建<br/>POST /datasource"] --> B["授权<br/>PUT /:id/credentials<br/>(AES-256-GCM 加密落库 + 在线 Validate)"]
    B --> C["选择资源<br/>GET /:id/resources<br/>(ResourceIDs 写入 Config)"]
    C --> D["active<br/>(cron 调度 / 手动同步)"]
    D -- "同步失败" --> E["error"]
    E -- "validate 通过 / 同步成功" --> D
    D -- "POST /:id/pause" --> F["paused"]
    F -- "POST /:id/resume" --> D
    F -- "手动同步仍允许" --> D
    D -- "DELETE /:id" --> G["软删除<br/>(移除 cron + 取消未完成 SyncLog)"]
```

## 同步与存储参考

### 同步调度（internal/datasource/scheduler.go）

`Scheduler` 基于 `robfig/cron`（`cron.WithSeconds()`，支持秒级 6 段表达式）为每个配置了 `SyncSchedule` 的 active 数据源维护一个 cron entry；服务启动时 `Start()` 从 DB 加载全部 active 数据源批量注册。

由于 robfig/cron 按**绝对墙钟时间**触发（例如 `0 0 * * * *` 总在整点触发），多实例部署时所有实例会同时触发。去重靠两层机制：

1. **DB 层防重叠**：`syncLogRepo.HasRunningSync` —— 上一次同步还在 running 就跳过本次（防止同步耗时超过 cron 间隔时叠加执行）。
2. **Redis 层跨实例去重**：确定性的 `asynq.TaskID = "dssync:<dsID>:<yyyyMMddHHmm>"`（按分钟截断）。同一分钟内所有实例产生相同 TaskID，Redis 保证只有一个入队成功，其余得到 `asynq.ErrTaskIDConflict`，对应 SyncLog 标记为 `canceled`（"deduplicated: another instance enqueued first"）。

入队参数：队列 `types.QueueSync`、`MaxRetry(5)`、`Timeout(2*time.Hour)`。任务类型为 `types.TypeDataSourceSync`（`"datasource:sync"`），由 `internal/router/task.go` 中 `mux.HandleFunc(types.TypeDataSourceSync, params.DataSourceService.ProcessSync)` 消费。

### 同步执行与知识入库（datasource_service.go）

`ProcessSync` 是 Asynq 任务处理器，完整流程见下方时序图。要点：

- **防御性取消**：数据源或知识库已被删除时，把 SyncLog 置为 `canceled` 并返回 nil（不再重试）。
- **两条抓取路径**：连接器实现了 `StreamingConnector` 走 `processSyncStreaming`（流式）；否则按 `ForceFull || SyncMode==full` 走 `FetchAll`，或带上 `ParseSyncCursor()` 的游标走 `FetchIncremental`（批量）。
- **流式路径的游标策略**（`streamStartCursor`）：用户触发的全量同步在**首次尝试**时丢弃游标全量抓取；Asynq **重试**（attempt > 0）以及所有增量同步都从最后一个 checkpoint 续传。实现了 `FullStreamingConnector` 的连接器（包括 Feishu/Lark Wiki 与云盘、Seafile、Nextcloud、Confluence）在全量同步时改走 `FetchFullStream`：重新抓取全部条目，同时保留旧游标作为删除对账基线。
- **入库核心 `applyFetchedItem` → `ingestItem`**：
  - `IsDeleted=true` 且 `sync_deletions=true` 时，按租户、知识库、数据源 ID 和 external_id 查找并真实删除对应知识；关闭同步删除则保留已有知识。删除能力还取决于连接器是否提供可靠的删除检测；
  - 有 `Content` 字节 → 包装成 `multipart.FileHeader` 走 `KnowledgeService.CreateKnowledgeFromFile`（完整文档解析流水线）；只有 `URL` → 走 `CreateKnowledgeFromURL` 由 WeKnora 下载解析；
  - **更新 = 先删后建**：按 metadata `external_id` 查到既有知识条目就先 `DeleteKnowledge` 再重建，计为 Updated；
  - 重复文件（`DuplicateKnowledgeError`）计为 Skipped，不算失败；
  - 每个条目自动带上 metadata：`external_id`、`source_resource_id`、`datasource_id` 以及连接器附加的 metadata。若源端提供时间，还保存 UTC RFC3339 格式的 `source_created_at` / `source_updated_at`；它们表示源文档时间，与 WeKnora 的 created_at/updated_at 分开。
- **自动打标**：`resolveAutoTagIDs` 按数据源名称在目标 KB 中 FindOrCreate 一个标签，所有同步条目自动挂上，便于在 KB 中识别来源；打标失败不阻断同步。
- **结果状态**：按条目独立跟踪游标的流式连接器（Feishu/Lark、Seafile、Nextcloud、Confluence、企业微信微盘）实现 `ItemFailureIsolatingConnector`，单个条目的入库失败会被隔离（不推进该条目游标以便后续重试，连续失败达到上限或配额超限等全局异常仍立即中止），不会阻塞同目录其余文件或新增目录；增量轮次若存在游标命中的未变更条目，残留的单条失败仍记为 `partial` 并保持定时同步活跃。全部条目失败且无未变更/非阻断条目 → `failed`（`allFetchedItemsFailedError`）；RSS 部分 feed 失败（`PartialFetchError`）或存在单条失败文档 → `partial`；其余 → `success`。失败样本以 `SyncItemError` 形式最多保留 100 条。
- 抓取失败时若连接器返回了新游标（如 RSS），仍会持久化游标，避免瞬时故障后被迫全量重抓。

```mermaid
sequenceDiagram
    autonumber
    participant U as "用户 / Cron Scheduler"
    participant H as "DataSourceHandler"
    participant S as "DataSourceService"
    participant Q as "Asynq (QueueSync)"
    participant C as "Connector (如 Feishu)"
    participant EXT as "外部系统 API"
    participant K as "KnowledgeService"
    participant DB as "PostgreSQL"

    U->>H: POST /datasource/:id/sync (或 cron 触发)
    H->>S: ManualSync(dsID)
    S->>DB: 创建 SyncLog(status=running)
    S->>Q: Enqueue(datasource:sync, MaxRetry=5, Timeout=2h)
    Q-->>S: ProcessSync(payload)
    S->>DB: 加载 DataSource / SyncLog / 校验 KB 存在
    S->>S: ParseConfig() 解密凭据
    alt "StreamingConnector（Feishu/Lark、GitLab、Confluence）"
        S->>C: FetchStream(config, cursor, handler)
        loop "遍历 Wiki 节点"
            C->>EXT: ListWikiNodesRecursive / ExportAndDownload
            EXT-->>C: 文档内容 (.docx/.xlsx/原文件)
            C->>S: handler.Emit(item)
            S->>K: CreateKnowledgeFromFile (先删后建=更新)
            C->>S: handler.Checkpoint(cursor) 每 50 节点或 30s
            S->>DB: 持久化 LastSyncCursor + SyncLog 进度
        end
        C-->>S: 最终 cursor
    else "批量连接器（Notion/Yuque/钉钉/IMA/RSS）"
        S->>C: FetchAll 或 FetchIncremental(cursor)
        C->>EXT: 列表 + 拉取变更内容
        EXT-->>C: 文档 / Markdown
        C-->>S: []FetchedItem + nextCursor
        loop "每个条目"
            S->>K: applyFetchedItem → ingestItem
        end
    end
    S->>DB: 更新 SyncLog(success/partial/failed) + DataSource(LastSyncAt/Cursor/Result)
    S->>DB: 记录审计日志 (recordKBActivity)
```

### 凭据加密存储

凭据在写入、读取和 API 返回时分别处理：

**1. 写入时加密 —— `DataSourceConfig.ToJSON()`**（`internal/types/datasource.go`）：

```go
// 当配置了 SYSTEM_AES_KEY 时，Credentials 中的每个字符串值在序列化前
// 都会做 AES-256-GCM 加密。这是凭据进入 DB 的唯一写路径（GORM 的 JSON
// 类型本身是字节透传），因此在这里加密即可保证 DataSource.Config 落库全程密文。
if key := utils.GetAESKey(); key != nil && len(out.Credentials) > 0 {
    ...
    if enc, err := utils.EncryptAESGCM(s, key); err == nil { encCreds[k] = enc }
}
```

**2. 读取时解密 —— `DataSource.ParseConfig()`**：透明处理三种情况——空串原样返回；无 `enc:v1:` 前缀的历史明文原样返回（免迁移）；密文用 `SYSTEM_AES_KEY` 解密。解密失败（密钥丢失/轮转）时将对应凭据字段置空，UI 显示"凭据未配置"，用户重填即可，不会丢失数据源其他配置。

**3. 独立的凭据子资源 —— `internal/handler/datasource_credentials.go`**：凭据不走普通的 `PUT /datasource/:id`，而是独立的 `/credentials` 子资源，采用整体原子替换，确保连接器一次获得完整凭据：

- `PUT /api/v1/datasource/:id/credentials` — 整体替换凭据 map，替换后立即调用连接器 `Validate` 做在线校验（凭据无效时立即返回错误）
- `DELETE /api/v1/datasource/:id/credentials/credentials` — 整体清空
- 响应中**永远不回传密文/明文**，只返回 `{"credentials": {"configured": true/false}}`；列表/详情接口经 `dto.NewDataSourceResponse` 序列化时也从构造上剥离 `Credentials`

普通更新接口 `UpdateDataSource`（`datasource_service.go`）会**强制保留库中已存凭据**，即使请求体里带了 credentials 也被忽略并打警告日志。另外 `StripNonSecretCredentials` 会把误放进 credentials 的非机密字段清出去（目前只有 RSS 的 `feed_urls`，它属于 `Settings`）。

### 安全限制（internal/datasource/httpclient.go 与 errors.go）

`httpclient.go` 提供两个所有连接器共用的 SSRF 防护入口：

```go
// ValidateConnectorBaseURL 对连接器 base_url 做 SSRF 策略校验（空值放行，由调用方套默认值）
func ValidateConnectorBaseURL(rawURL string) error {
    ...
    if err := utils.ValidateURLForSSRF(url); err != nil { ... }
}

// NewConnectorHTTPClient 返回带重定向与拨号期 SSRF 防护的 HTTP 客户端
func NewConnectorHTTPClient(timeout time.Duration) *http.Client {
    cfg := utils.DefaultSSRFSafeHTTPClientConfig()
    cfg.Timeout = timeout
    return utils.NewSSRFSafeHTTPClient(cfg)
}
```

底层 `internal/utils/security.go` 会拒绝私网地址、回环地址、link-local 等目标，并且在**每次重定向和实际拨号时**重新校验（而非只校验初始 URL），防止恶意 feed 或自定义 base_url 把 WeKnora 引向内网服务。各连接器的 `parseXXXConfig` 都会对 base_url 调用 `ValidateConnectorBaseURL`。

`errors.go` 定义了模块级哨兵错误（`ErrConnectorNotFound`、`ErrDataSourceInvalid`、`ErrInvalidCredentials`、`ErrSyncFailed` 等）与 `PartialFetchError`（部分资源成功、部分失败；调用方应处理已得条目、持久化游标、把 `Details` 以 partial 状态呈现给用户）。

### 核心抽象：Connector 接口

所有连接器必须实现 `internal/datasource/connector.go` 中的 `Connector` 接口：

```go
type Connector interface {
    // Type 返回连接器类型标识（如 "feishu"、"notion"）
    Type() string
    // Validate 通过实际调用外部 API 验证配置与凭据有效性
    Validate(ctx context.Context, config *types.DataSourceConfig) error
    // ListResources 列出可同步的资源（文档、空间、文件夹等）。
    // parentID 支持层级资源的懒加载：""=顶层；非空=该资源的直接子节点
    ListResources(ctx context.Context, config *types.DataSourceConfig, parentID string) ([]types.Resource, error)
    // ResolveResourceAncestors 解析已选资源的祖先链，用于懒加载选择器回显深层选中项
    ResolveResourceAncestors(ctx context.Context, config *types.DataSourceConfig, resourceIDs []string) ([]string, error)
    // FetchAll 全量同步指定资源
    FetchAll(ctx context.Context, config *types.DataSourceConfig, resourceIDs []string) ([]types.FetchedItem, error)
    // FetchIncremental 基于游标增量同步，返回变更项与下一次同步的新游标
    FetchIncremental(ctx context.Context, config *types.DataSourceConfig, cursor *types.SyncCursor) ([]types.FetchedItem, *types.SyncCursor, error)
}
```

#### 可选扩展：StreamingConnector（流式可恢复同步）

`StreamingConnector` 支持逐条抓取、入库并保存游标，适用于大规模同步，减少一次性缓存全部内容的内存占用：

```go
type StreamHandler interface {
    // Emit 逐条入库一个抓取项；返回错误则中止整个流
    Emit(ctx context.Context, item types.FetchedItem) error
    // Checkpoint 同步持久化游标快照（必须是完整可恢复的快照，而非增量）
    Checkpoint(ctx context.Context, cursor *types.SyncCursor) error
}

type StreamingConnector interface {
    Connector
    FetchStream(ctx context.Context, config *types.DataSourceConfig,
        cursor *types.SyncCursor, h StreamHandler) (*types.SyncCursor, error)
}
```

任务超时后可从最近的 checkpoint 继续处理。Asynq 同步任务超时为 2 小时，流式路径按条目推进，避免缓存全部文件正文。Feishu/Lark（知识库与云盘）、GitLab、企业微信微盘和 Confluence 连接器实现了 `StreamingConnector`；Feishu/Lark、Seafile、Nextcloud 和 Confluence 另实现 `FullStreamingConnector`，全量同步也能对账删除。钉钉目前走 batch `FetchAll`/`FetchIncremental`/`FetchAllFromCursor`，超大知识库建议使用增量模式以免一次装入全部 Markdown。

#### ConnectorRegistry：注册与查找

`ConnectorRegistry` 是简单的 `map[string]Connector` 注册表。实际注册发生在 `internal/container/container.go` 的 `initConnectorRegistry()`：

```go
registry.Register(wiki.NewConnector(core.RegionFeishu))             // feishu
registry.Register(wiki.NewConnector(core.RegionLark))               // lark（国际版，同一实现不同 Region）
registry.Register(drive.NewDriveConnector(core.RegionFeishuDrive))  // feishu_drive
registry.Register(drive.NewDriveConnector(core.RegionLarkDrive))    // lark_drive
registry.Register(notionConnector.NewConnector())                   // notion
registry.Register(confluenceConnector.NewConnector())               // confluence
registry.Register(yuqueConnector.NewConnector())                    // yuque
registry.Register(dingtalkConnector.NewConnector())                 // dingtalk
registry.Register(imaConnector.NewConnector())                      // ima
registry.Register(rssConnector.NewConnector())                      // rss
registry.Register(gitlabConnector.NewConnector())                   // gitlab
registry.Register(seafileConnector.NewConnector())                  // seafile
registry.Register(nextcloudConnector.NewConnector())                // nextcloud
registry.Register(wecomdriveConnector.NewConnector())               // wecom_drive
```

> 注意：`connector.go` 中的 `ConnectorMetadataRegistry` 仍包含尚未实现的连接器（GitHub、Google Drive、OneDrive、Web Crawler、Slack、IMAP 等）。当前实际注册可用的类型为：`feishu`、`lark`、`feishu_drive`、`lark_drive`、`notion`、`confluence`、`yuque`、`dingtalk`、`ima`、`rss`、`gitlab`、`seafile`、`nextcloud`、`wecom_drive`。未注册类型在创建数据源时会被 `connectorRegistry.Get()` 以 `ErrConnectorNotFound` 拒绝。

### 数据模型（internal/types/datasource.go）

| 结构 | 说明 |
| --- | --- |
| `DataSource` | 数据源配置实体（表 `data_sources`）。关键字段：`Type`（连接器类型）、`Config`（JSONB，含加密凭据）、`SyncSchedule`（cron 表达式）、`SyncMode`（`incremental`/`full`）、`Status`（`active`/`paused`/`error`/`deleted`）、`ConflictStrategy`、`SyncDeletions`、`LastSyncCursor`（增量游标 JSONB）、`LastSyncAt`、`LastSyncResult`、`SyncLogRetentionDays` |
| `SyncLog` | 单次同步执行记录（表 `sync_logs`）。状态：`running`/`success`/`partial`/`failed`/`canceled`；计数：`ItemsTotal/Created/Updated/Deleted/Skipped/Failed`；`Result` 保存 `SyncResult` JSON |
| `DataSourceConfig` | 解密后的配置结构：`Type` + `Credentials map[string]interface{}` + `ResourceIDs []string`（选中的资源）+ `Settings map[string]interface{}`（非机密配置） |
| `Resource` | 外部系统的可选资源：`ExternalID`、`Name`、`Type`、`URL`、`ParentID`、`HasChildren`、`ModifiedAt`、`Metadata` |
| `FetchedItem` | 单个抓取到的文档：`ExternalID`、`Title`、`Content []byte`、`ContentType`、`FileName`、`URL`、`UpdatedAt`、`Metadata`、`IsDeleted`、`SourceResourceID` |
| `SyncCursor` | 增量游标：`LastSyncTime` + `ConnectorCursor map[string]interface{}`（连接器自定义结构） |
| `SyncResult` | 同步结果汇总 + `Errors []SyncItemError`（失败样本）+ `DeletedItems []SyncDeletedItem`（源端已删除样本，均以 `maxSyncResultErrors = 100` 为上限） |
| `SyncItemError` | 面向用户的失败样本：稳定的 i18n `Code` + 插值 `Params` + 兜底 `Message`；原始 API 状态码/响应体只留在服务端日志 |
| `SyncDeletedItem` | 源端已删除条目样本：`ExternalID`、`SourceResourceID`、`Title`，供同步历史抽屉展示及编辑资源树回显已失效勾选项 |
| `DataSourceSyncPayload` | Asynq 任务载荷：`DataSourceID`、`TenantID`、`SyncLogID`、`ForceFull`、`Trigger`（`manual`/`schedule`） |

## 参考

- 连接器开发指南（随代码维护）：`internal/datasource/CONNECTOR_IMPLEMENTATION_GUIDE.md`
- 模块说明（随代码维护）：`internal/datasource/README.md`

## 实现参考

- 连接器框架与实现：`internal/datasource/`（`connector.go`、`scheduler.go`、`httpclient.go`、`errors.go`、`connector/` 各实现）
- HTTP 接口层：`internal/handler/datasource.go`、`internal/handler/datasource_credentials.go`
- 业务服务层：`internal/application/service/datasource_service.go`
- 数据模型：`internal/types/datasource.go`
