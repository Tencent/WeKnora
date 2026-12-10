# KnowHub / Tencent WeKnora 选择性差异与修复报告

本轮只修改开发代码、测试与草稿PR。没有合并生产main、没有部署、没有修改生产数据，也没有整体merge或cherry-pick Tencent main/PR。

## 远端基线

2026-12-10重新fetch，两端SHA与任务提供值一致：

| 仓库 | main SHA |
|---|---|
| suoak/WeKnora | `819a6f41145f285ffebe488c6c678c167775b378` |
| Tencent/WeKnora | `22f68558b4f8d68fad06de61532d12bad5cee77e` |

初次`git rev-list --left-right --count origin/main...upstream/main`：2603 / 1276。随后收尾复查发现KnowHub main推进至`13d4ebc828e81a6904a35979ae630cecbd4494aa`（#578/#579：Wiki任务重新入队、重解析页面保留），Tencent main未变。四个开发分支已分别重放到该最新KnowHub main，当前分叉2611 / 1276；没有覆盖这些新修复，四个PR仍互相独立。本轮没有合并生产main。

## 已有PR #575复核

没有重新开发统一应用。现有全局应用配置通过AES-256-GCM整体加密写入system_settings，读取拒绝无加密标识/错误密钥；客户端与审计不返回AppSecret。SystemCredentialProvider从专用配置读取，WithSystemCredentialScope仅在单轮同步内复用，下一轮重新读取禁用或轮换配置，不是进程永久secret缓存。进行中的同轮执行仍可能使用该轮凭证快照，不能把下一轮生效描述为所有在途请求立即中止。

DatasourceEnabled与个人OAuth Enabled分别控制；平台模式只用于大陆Feishu，Lark拒绝大陆系统凭证；自定义应用和历史自定义来源保留。Token缓存由区域、AppID、secret派生作用域隔离。应用测试已有CredentialsValid / ResourceAccessVerified区分；新增资源探测补足真实资源目录/metadata读取，不把Token成功等同于内容权限成功。

## 四批交付

| 批次 | 草稿PR | 已实现 |
|---|---|---|
| 1 | [#580](https://github.com/suoak/WeKnora/pull/580) | DocReader SystemAdmin JWT双重校验、全部API Key拒绝、系统审计；Pause/Resume字段级更新，双向Worker竞态保护 |
| 2 | [#581](https://github.com/suoak/WeKnora/pull/581) | 应用Token被拒后至多一次恢复，旧Token比较失效、JSON/下载共用；编辑会话快照、异步代际与草稿归属保护 |
| 3 | [#582](https://github.com/suoak/WeKnora/pull/582) | Wiki对象去重与恢复身份保护；XLSX字面类型、CSV字段边界、Docx引用/公式/动态Fence、结构化错误原因 |
| 4 | [#583](https://github.com/suoak/WeKnora/pull/583) | 可选只读资源访问验证、Markdown图片opener修复、链接来源技术方案/测试原型、串行遍历benchmark与可选功能评估 |

每批的原始缺陷证据、设计/文件、验证范围和回滚见同目录 `feishu-upstream-reliability-batch1.md` 至 `batch4.md`；链接来源方案见 [feishu-links-source-design.md](feishu-links-source-design.md)。

## 逐项状态

| 事项 | 上游 | 本轮结果 |
|---|---|---|
| DocReader权限 | [#6343](https://github.com/Tencent/WeKnora/pull/6343)，已合并 | 最小权限与审计补丁；保留SSRF；路由与Handler分别测试 |
| 暂停恢复检查点 | [#6040](https://github.com/Tencent/WeKnora/pull/6040)，已合并 | UpdateStatus只写status/updated_at；Worker不能撤销暂停或用旧paused快照撤销恢复；覆盖读写交错与重复操作 |
| 应用Token恢复 | [#5859](https://github.com/Tencent/WeKnora/pull/5859)，已合并 | 单次身份恢复、共享缓存CAS式失效、无403刷新；HTTP401/99991663及实测99991668；真实JSON恢复PASS，个人OAuth分支保留 |
| 编辑保存竞态 | [#6487](https://github.com/Tencent/WeKnora/pull/6487)，未合并 | 提前固定目标/KB/模式/请求；每次await后检验会话；旧响应不关闭新drawer、不删新草稿 |
| Wiki快捷方式 | [#6727](https://github.com/Tencent/WeKnora/pull/6727)、[#6744](https://github.com/Tencent/WeKnora/pull/6744)，均未合并 | 使用本地对象身份算法；保留部分失败保护、旧checkpoint与ExternalID。历史重复项只防新增、不自动物理清理 |
| XLSX合并文本 | [#5862](https://github.com/Tencent/WeKnora/pull/5862)，已合并 | 复制data_type；字面公式/错误文本保持文本；原文件不变 |
| Excel字段边界 | [#6274](https://github.com/Tencent/WeKnora/pull/6274)，未合并 | CSV最少引号，保留编号/上下文/来源行及父子块；图片字面安全断言改为解码后检查 |
| Docx内容 | [#6114](https://github.com/Tencent/WeKnora/pull/6114)、[#6420](https://github.com/Tencent/WeKnora/pull/6420)，均未合并 | MentionUser/MentionDoc/Equation与安全Fence；合成边界fixture加真实API首20块完全脱敏fixture，解码/渲染通过；全量正文接入未验收 |
| 错误原因 | [#5353](https://github.com/Tencent/WeKnora/pull/5353)，已合并 | errors.Is/As + Operation/Category/ProviderReason；导出/下载/大小/Scope/超时分类及五语种安全文案 |
| 单链接持续同步 | [#3312](https://github.com/Tencent/WeKnora/pull/3312)，未合并 | 技术方案和四类型链接/版本原型通过；没有注册feishu_links，不改变个人更新禁用语义 |
| Wiki目录并发 | [#5596](https://github.com/Tencent/WeKnora/pull/5596)，已合并 | 只完成合成基线约4.006秒；没有大型真实Wiki样本，不启用并发代码 |
| WPS格式 | [#6278](https://github.com/Tencent/WeKnora/pull/6278)，已合并 | 暂缓全面支持；现有前端加密识别已有wps/et/dps，但注册、白名单、MIME、预览及受限文件样本尚未完整验收 |
| Markdown图片 | [#6782](https://github.com/Tencent/WeKnora/pull/6782)，已合并 | 必要正则修复，alt右括号、相邻图、引用/代码/嵌入图测试通过 |
| 多APP调度 | [#6848](https://github.com/Tencent/WeKnora/pull/6848)，已合并 | 已真实只读核查生产仅1个APP；按条件不移植Pub/Sub/reconciliation，不改02:00增量与预算 |
| 分页断点续传 | [#6168](https://github.com/Tencent/WeKnora/pull/6168)，未合并 | 等待上游，保留现有checkpoint机制 |
| Docx固定revision | [#6372](https://github.com/Tencent/WeKnora/pull/6372)，关闭未合并 | 不移植 |
| URL来源过滤 | [#6571](https://github.com/Tencent/WeKnora/pull/6571)，未合并 | 本地仍按type=url查询，没有完整等价逻辑；已记录，暂不混入飞书补丁 |
| 标签保留 | [#6091](https://github.com/Tencent/WeKnora/pull/6091)，未合并 | 当前自动标签与安全发布替换路径单独评估；本轮未改手工标签/覆盖规则 |

## 测试证据与验收边界

- 第二批：应用Token新测试、全部39项编辑器运行时组件测试通过；旧提交`8e825acd6`的GitHub检查全部成功（Datasource Sync Execution Gate为skipped，不记为通过）。真实只读测试初次发现人为无效缓存返回400/99991668；补齐该Token拒绝码后，关闭transient重试的实际Client JSON恢复测试PASS。真实文件下载和自然过期Token未验收，新提交与新main基线的CI需重新完成。
- 第三批：本地Feishu core/drive/wiki全包回归通过；新增Wiki恢复HTTP fixture证明不重复发布/删除与ID不变；相关Go race通过。完整锁定DocReader环境83项：80通过、3跳过；跳过原因是LibreOffice和两个历史工作簿样本缺失。新增6项全部通过；语言审计16项通过。完整DocReader CI曾暴露旧图片文本断言与CSV转义不兼容，保留失败记录并修正断言，结果以最新提交重跑为准。
- 第四批：本地core/handler只读探测测试、38项组件测试、16项语言审计、10项Markdown解析测试通过；链接方案原型与限流benchmark通过。显式真实API测试在最新main基线下，3项Wiki节点和1项Drive文件夹metadata全部PASS。Service原生测试受本机MinGW/DuckDB C++ ABI链接兼容性阻塞，未用stub替代，交给Linux CI。
- 第一批：路由、Handler、SQLite字段保护测试在隔离源码快照通过；专项Linux race CI包含并发服务测试并已成功。Windows的既有SQLite临时目录清理问题及DuckDB系统库限制单列，不把构建失败当通过。

所有本地mock/HTTP fixture、编译、CI数据库fixture都不能替代真实飞书验收。本轮真实PASS仅为JSON Token恢复、所选资源metadata与Docx单页读取；没有宣称真实Knowledge/Chunk/向量、权限失效与完整发布链端到端通过。

## 真实只读核查

通过CurrentUser DPAPI读取SSH凭据，只在内存使用。测试机标记isolated-test，1个APP+1个独立Worker；生产使用当前known_hosts校验后只读列容器，1个APP。未输出secret、Token或原始响应，未启停容器。

测试机平台应用换tenant_access_token成功（HTTP200/code0）。初次空间列表分页为空，旧测试源选择读取目录为400/131002；这些现象不能直接推断无权限。继续利用既有授权fixture后，真实Client对3项Wiki节点（底层Sheet/Bitable/Docx）和1个Drive文件夹metadata验证PASS；Docx首20块读取200/code0，并在远端完成正文、ID、Token、URL脱敏后才保存协议fixture。另完成真实JSON缓存Token被拒后的恢复PASS。datasource_enabled=false仍未更改，无同步或资源授权变更；完整正文导入/导出/下载与历史知识/向量不变性仍为未验收。

## CI与剩余工作

本报告中的PASS仅指明确列出的检查。以下为重放到新main之前的CI历史快照，不能冒充重放后的最新提交已通过；最新基线上的CI明确为PENDING，实际状态见各PR检查：

| PR / 已查询代码提交 | CI结果快照 |
|---|---|
| #580 / `925113dae` | 23项成功、1项跳过，Portal Final Gate仍运行；专项原生race和App成功 |
| #581 / `8e825acd6` | 12项成功、1项跳过，无失败或运行中检查 |
| #582 / `d8dbaf8ac` | 最新重跑已有4项成功、9项排队/运行，无失败；旧CSV断言失败已修正，不能拿旧失败批次的其他结果代替最新完整验收 |
| #583 / `efd3bc0ee` | 已有3项成功、19项排队/运行，无失败；专项和完整App/Parser尚待完成 |

组合验证使用不改分支引用的临时Git树（合成提交`535b069c98bae432a539f846eb3c444aa7131f35`），唯一冲突是编辑器测试新增块；保留两侧完整用例后，组件及五语种审计共56项通过。组合的Go Feishu core/drive/wiki专项回归通过，含Token恢复、去重恢复/重叠根、资源探测、Docx、错误分类、系统凭证及链接原型。组合完整锁定Parser环境18项通过，含CSV图片字面安全、XLSX合并与Markdown图片。临时树没有合入任何main，也没有发布成生产代码。

新main上的四批最终组合树为`a5c0a53cd7dc5b33cd0daa969acaa0a85938dc25`，同样未修改任何分支引用。其frontend与docreader/parser及测试源码与上述56项/18项PASS快照逐文件一致；新组合的Feishu core、wiki、drive三个完整包再次全部通过（分别6.645秒、113.967秒、66.034秒），包含新增真实Docx脱敏fixture和Token拒绝码99991668。此为本地包回归，不替代Linux service/race CI或真实全链路验收。

收尾再次核对四个PR：均为draft，base均为`13d4ebc828e81a6904a35979ae630cecbd4494aa`；最新代码head分别为`25368efe1`、`bec4b109f`、`c56c67a85`、`e1b65e681`。该轮Actions已触发，查询时仍排队/运行，无失败结论；不能继承上表旧提交的PASS。最终文档提交不改变被测业务代码。

草稿PR不能视为生产发布许可。已有授权资源仅完成上述只读验证；完整导入/导出/下载、历史Knowledge/Chunk/向量不变性与权限撤销/恢复生命周期仍需在隔离环境验收。没有把测试机`datasource_enabled=false`改为启用，也没有触发完整同步。上述未完成的CI和真实API验收明确保留为PENDING，不记为PASS。

真实只读证据另见第二批`feishu-tenant-token-live-20261210.json`、第四批`feishu-resource-access-live-20261210.json`；完全脱敏的真实Docx Blocks协议样本位于第三批`core/testdata/docx-live-redacted.json`。这些文件不包含应用凭证、原始正文或真实资源标识。

## 回滚

四批均无数据库迁移或生产数据修改。按PR独立回滚代码，保留数据源、历史知识与游标；不物理删除历史重复项。回滚第一、二批会重新引入权限/同步/会话漏洞，生产操作前应按现有发布流程隔离相应接口或暂停受影响同步。本轮未执行任何生产回滚、合并或部署。
