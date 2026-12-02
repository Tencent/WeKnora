# Wiki 最终修复链复核与增量反向链接

## 最新复核：已完成 #4797 的本地适配

main `b7fe1019fd9a71e3f9449dbc4a7d99e478ca3ab5` 已合入 #344，与 #338 共同补齐 #4797。当前决策为 **BETTER_LOCAL**；下方 PARTIAL 是此前的过程记录。

重新检查 `service/wiki_page.go:RebuildLinks`、`wiki_snapshot.go` 和新增 `repository/wiki_links.go`：未变链接集合不写；变更仅写 in_links/out_links/updated_at，复用 guardedWikiWrite 保留来源证明、恢复/历史和签封。严格目标 ETag 加原始入链来源的正文/身份/版本/状态校验，防止旧图覆盖并发修改；缺失旧来源并发新建也会报告冲突。canonical 来源按 32 行读取，不绕过来源读钩子。逐页错误汇总并返回，仍继续处理其他健康页；取消返回已累计错误。旧适配器不降级为 broad UpdateMeta。

#344 最终 **12 项执行 CI PASS、3 条件项 SKIPPED**，其中 Wiki 真实 PostgreSQL/SQLite 审计、来源证明、恢复及 race 均通过；凭据 `evidence/pr-344-acceptance.json`。源码和实际测试对照后刷新 ledger blob，不直接忽略 STALE。

整图仍先 ListAll 并非全图单事务原子操作，冲突需调用方再试；这不等于完成有界 Wiki 任务调度、LLM 内容冲突批次内重试、表格/异常重写保护或手工 Wiki。真实业务 Wiki/生产验收 **NOT_RUN**；未自动重建线上页面或清队列。

本轮基线：`78f7e2ccb1e29238295d4d48ce48ce2e1468dbfd`；上游最终树：`71c32af9273482e0dad013d0e3bea2f4d719516c`。仅下表已完成源码语义复核，不能把正在检查的其他 Wiki 提交计入完成数量。

| 上游 | 现有实现与差异 | 决策 | 依赖、风险与验证 |
|---|---|---|---|
| [#4797](https://github.com/Tencent/WeKnora/pull/4797) / `070ebae4fe235c6a22a52694267de7e116985e93` | 上游新增 AddInLink/RemoveInLink/UpdateLinks；本地 `repository/wiki_backlinks.go:UpdateBacklink` 已有行锁、幂等判断、生成证明校验与签封，不应被上游直接 SQL 更新替代。本地 `service/wiki_page.go:UpdatePage/UpdateAutoLinkedContent` 仍先删全部旧边再补新边，会对未变化的反向链接执行两次 UPDATE。RebuildLinks 仍逐页 UpdateMeta 并吞掉写入失败，与上游跳过未变边、只写链接、快照冲突上报不同。 | **PARTIAL / ADAPT**：复用本地原子存储，补服务层差集删除与保留边幂等修复；RebuildLinks 的专用安全写入另行适配，当前不算完成整项。 | 检查了上游服务、仓储、接口及两组测试全部六个变更文件，并对照 v0.9.1 最终实现。本地 ReadETag/ReadBodyETag、WikiMCP generation proof、保留式恢复与来源签封必须保留。新增 SQLite/真实 PostgreSQL 审计触发器统计实际目标 UPDATE，检查未变边 0 次、删除/新增各 1 次、保留其他来源、缺失旧边补齐、正文/版本/来源不变，覆盖普通更新与自动链接更新；CI **NOT_RUN**。 |

本次没有迁移、模型调用、队列重置、页面删除或全库重建。已有原子能力不是缺失能力；新增测试继续运行现有来源撤权、历史版本与保留式恢复回归。反向链接错误的原有日志行为保持，RebuildLinks 吞错与安全重建仍在剩余清单中。

`semantic-reviews.json` 保存人工结论、检查路径和本地 blob；生成脚本在刷新 patch-id/祖先数据时保留这些结论。相关本地文件变更后标记 STALE，要求重新核对，不自动宣称旧结论适用于新实现。部署、生产验收和实际业务改善均 **NOT_RUN**。

2026-12-02 重新对照 main `6c3f3aa6ff31a64cae5aad3bc2b47e35e27bbeb9` 与上游 v0.9.1：#338 已在 `UpdatePage` 和 `UpdateAutoLinkedContent` 接入 `syncInLinks`，只删除消失的目标，保留边经已有原子仓储作幂等补齐；本地来源证明与签封路径未被替换。最终 12 个已执行 CI PASS、3 项条件跳过，包含真实 PostgreSQL 更新审计及来源/恢复回归，见 `evidence/pr-338-acceptance.json`。旧表格中的 CI NOT_RUN 是开发时状态，现以此凭据为准。

新 main 的 `RebuildLinks` 仍无条件 `UpdateMeta` 并吞掉失败；上游最终实现会跳过未变集合、带正文/旧边快照调用专用 `UpdateLinks` 并汇总错误。故整项继续 **PARTIAL**，没有因增量更新完成就宣称重建安全能力完成。已重新检查四个受跟踪文件并刷新 blob/基线；首次自动刷新出现的 STALE 由这次源码复核消除，未直接忽略失效标记。
