# 首次 staging 失败的单项恢复

普通 `/datasource/:id/documents/:knowledge_id/reparse` 需要已有普通文档。首次入库失败只有受控 resource、私有 attempt 和预分配 Knowledge ID 时，不应创建虚假的 completed 文档去绕过该入口。

新入口复用现有持久 `task_pending_ops`、正常 source admission/执行租约、精确 `FetchDocument`、安全 staging、真实解析及向量生成和同事务 publication receipt，不新增消费者或全量遍历。源码改动不表示当前生产已经恢复。

| 方法 | 路径 | 用途 |
|---|---|---|
| GET | `/api/v1/datasource/:id/staging/:resource_id/retry/plan` | 只读返回 content-free 原失败身份/次数与当前配置绑定哈希 |
| POST | `/api/v1/datasource/:id/staging/:resource_id/retry` | 显式提交一条独立、有限预算的恢复意图 |
| GET | `/api/v1/datasource/:id/staging/:resource_id/retry` | 查看已接受请求的 queued/processing/completed/failed 状态 |

POST 必须携带刚读取的 `binding_sha256`，可以显式提供受支持的 `process_config`（parser、chunking、VLM）。不接受客户端指定 root、external ID、file type、执行代次、nonce 或预算。示例仅说明请求形状，不包含真实来源身份：

```json
{"binding_sha256":"<current 64-character SHA256>","process_config":null}
```

请求者必须是真实 Web 用户，与 caller 用户及租户一致，并具有当前源管理/KB 写权限。Personal 源要求精确 `OwnerUserID`；历史应用凭据源没有单独创建者字段，沿用现有 `SourceManagementFromDatabase`：当前租户 owner/admin 可以管理，contributor 必须是 KB creator 或精确 personal owner。不新增 KB-creator-only 限制来排除合法管理员。平台管理员身份、API Key 或后台合成身份不代替该权限。队列恢复、实际消费及发布事务再次检查当前成员权限，发布时锁定相应 live authority 行直至提交。源必须 active/error 且 access active；paused、hold、revoked、删除源及取消选根不被恢复入口改变。

私有归属不依赖 nullable LEFT JOIN 的未锁快照：最终事务单独对现有 `feishu_private_kbs` 精确行执行 `FOR SHARE` 并重验 owner，阻止检查后提交前的 owner UPDATE。无 marker 的普通 KB 沿用正式 API 仅在新建 KB 同事务创建 marker 的事实；没有声称覆盖任意直接 SQL 在现存 KB 上插入 marker 的情形，也没有引入表锁或全局 epoch。真实双 PostgreSQL 连接回归要求并发 owner UPDATE 在发布锁持有期间得到 `55P03`，提交后更新可成功、旧 owner 后续被拒绝。

目标必须是同租户、KB、source 下已经存在的 active resource，尚无任何普通文档（包括软删除行）、无活动发布、没有用户删除标志、当前私有 staging/ready attempt 租约已过期。根和原来源版本只从 source cursor 的唯一匹配 retained failure 投影；缺资源或匹配不唯一时拒绝，不伪造 resource。预览哈希绑定原失败 attempt/generation/revision/source hash、失败次数/代码、当前完整 source 配置、KB 处理配置和模型记录 stamp；同 ID 模型配置发生变化也会使旧预览失效。

早期 manifest 可能没有真实 file type。预览和排队不读取原文、不运行模型，也不凭空推断类型。实际消费通过当前身份重新列根并精确抓取一个原件，之后才按真实 file type 检查 parser、VLM 等前置条件。现有 CurrentSnapshot/source version/publication fences 保留；过期 ready 产物不能直接断言发布。

旧失败版本仅为审计 parent：v1 失败后远端合法修订为 v2，恢复意图抓取并处理当前 v2，不要求远端永远等于 v1，也不复用 v1 的向量。该显式恢复意图强制发布前再次检查同一已抓取快照；若已变为 v3，则 v2 候选保持私有并失败，不能在本意图内自动改为另一个版本。普通同步已有的一次自动快照恢复策略保留。

每条显式恢复请求使用既有有限重试预算，并保留自己的持久审计。原失败 cursor、已消耗次数、原 attempt 内容、旧失败请求及其预算不重置；新请求携带原失败预算快照。成功状态仅由正常发布事务写入，真正创建普通 Doc、Chunk 和向量之后才算完成。并发同配置请求幂等；失败仍保留原代码和诊断，不把所有失败归为源权限。

单项发布后，新 status 接口立即通过 request ID、Knowledge ID 和 `completed` 表示该意图已完成。源整体失败计数仍来自最近正常同步 cursor，直到下一次北京时间 02:00 正常增量验证/checkpoint 之前可能保留旧值；不能将它解释为已发布结果仍失败。正常同步重新列根：同版本的耗尽失败通过 `ConfirmSourceReparsePublication` 核实当前有效已发布 receipt，或对新修订读取当前原件并由 active hash receipt 跳过重复解析/向量；随后现有 `accepted` 与受执行代次约束的 checkpoint 清除当前失败条目、推进真实版本。旧失败来源/预算仍在原日志和新意图 parent 中保留。恢复入口不直接改 cursor，也不为消除面板计数重置预算或伪造成功。

单项执行的 sync log 标记 `document_only=true` 并保存自身真实结果；它不会覆盖全源 `LastSyncResult`、status/error 或 cursor，将局部成功冒充全源已遍历成功。正常增量执行仍按已有流程更新全源摘要。

生产恢复应先保留只读元数据证据，再由源所有者协调当前模型与负载，逐项提交/验证；不能将 2026-11-29 九根源的 13 项失败当作已恢复。10 项无普通 Doc 的首次 staging 失败使用新入口；已有普通文档的一项使用现有受控 reparse；两项没有 resource 的访问失败先通过当前合法身份验证原件可达性。另一租户已成功发布的两个 XLSX 不在本入口工作范围，不重复解析或构建索引。

Linux 受控测试使用独立 ParadeDB 数据库、合成原件及本机合成 embedding 服务：真实首次 Stage 拒绝后验证没有普通 Doc，再显式请求，通过真实 parser/向量/PG 发布，并校验原 cursor、原预算和失败 audit 保留；同时覆盖跨租户/API Key、暂停、取消选根、模型变更、接受后撤销 owner、幂等以及已发布目标拒绝。原错误证据与 Windows 原生依赖编译失败不得改记为通过。

合成成功用例中的 v1 不支持后缀确实在远端 v2 改为可支持格式；这不表示永久 unsupported/IRM 被绕过。独立用例保留不支持的当前原件，必须维持 `unsupported_file_type` 失败且没有普通 Doc/向量；v2 抓取后变为 v3 的用例也必须无发布。真实受保护/不支持原件继续由现有 Office/package/parser 安全门拒绝。
