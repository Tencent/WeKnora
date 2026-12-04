# 功能合入、运行证据与下一发布候选

功能 main 已到 `1b811524eeef3e64ad88b3c236e62fed53b3113a`。源码审计矩阵本批冻结在 `1d141cbf95b57c13fe4da119a7311feccdaaa691`；其后 #495 的小范围预算修复已单独完成源码与行为验证，共享文件绑定将随下一模块批次更新。814/原853剩53/完整1242剩428 是该冻结口径，不能冒充所有最新功能和业务验收已完成。

| 功能 | 实际合入 commit | 适用 CI 成功 | 新版本测试部署 | 真实业务验收 | 生产 |
|---|---|---:|---|---|---|
| #491 OAuth UTC 写入与受控迁移 | `213265ca1baff84d1c7e9d473d03fafda69ddad6` | 24 | NOT_RUN | NOT_RUN | NOT_RUN |
| #492 四种检索模式的无答案评测 | `736519fabaa59e60d5d334fdde93dc1e9214511a` | 27 | NOT_RUN | NOT_RUN | NOT_RUN |
| #493 Wiki 严格拒写证据管理 | `1d141cbf95b57c13fe4da119a7311feccdaaa691` | 27 | NOT_RUN | NOT_RUN | NOT_RUN |
| #495 图片编辑完整输入预算预检 | `1b811524eeef3e64ad88b3c236e62fed53b3113a` | 29 | NOT_RUN | NOT_RUN | NOT_RUN |

精确 head、合入与检查收据见 evidence/pr-491-acceptance.json、pr-492-acceptance.json、pr-493-acceptance.json、pr-495-acceptance.json。CI 作业成功不意味着其中明确跳过的旧 Python 客户端子测试已执行；旧 Python MCP 不是本次重点，Go Personal MCP 协议不变。

#493 的真实 PostgreSQL/race 与物理调用测试最终通过。初始失败包括 JSONB 存储格式比较、账本真实主键和未实际撤权的夹具，均已修正并保留失败来源；最终撤权测试先插入精确源绑定、确认 RowsAffected=1 和生产读保护确实拒绝，再检查候选身份隐藏。没有放宽来源验证或抹掉旧任务。

#495 云端在相同测试源码上复现三个基线场景实际先写入，并验证候选重复执行时写前拒绝、旧数据保留、无向量删除/Embedding。原八项分块契约继续通过。本机静态检查通过；本机 Service 行为没有通过，旧 MinGW 与 DuckDB 原生链接仍 FAIL，不能将其写成 PASS。下一段手动生成问题的成功结果目前没有持久复用机制，不能单独增加预算拒绝导致付费结果丢失；需完整留存与防重放适配，不将预检草案作为已完成功能。

## 已有测试环境

唯一现有环境仍为 e4c5111b 同源 APP、Worker、Frontend、DocReader，数据库 3060 clean；真实网页、Go Personal MCP 初始化/14工具、真实 Codex 客户端与三模式合成 XLSX RPC 已执行，见 [148](148-e4c-test-deployment-and-acceptance.md)。这些不是表中四项新功能的部署证明。业务 MySQL 持续运行，未修改其数据、备份或恢复实例。

已完成固定155块、9道来源生成待审核题的真实 ParadeDB 文本 BM25 组件 A/B，统一评分与排序均相同，见 [150](150-controlled-bm25-component-ab.md)。这是无回退的有限诊断，没有证明知识质量提升、原始入库、父块、Hybrid/Rerank、权限或完整300题验收。业务 Office 原件、完整业务评测和生产发布继续 NOT_RUN；独立 Harness 按用户授权跳过。

## 新候选构建

发布分支 `release/upstream-v091-1b811524` 固定完整 SHA；以下云端构建 SUCCESS，产物独立验证进行中，尚未切换服务：

- [原生 APP、前端及隔离回归产物](https://github.com/suoak/WeKnora/actions/runs/47426711418)
- [APP/Frontend 镜像](https://github.com/suoak/WeKnora/actions/runs/47426725827)
- [DocReader 镜像](https://github.com/suoak/WeKnora/actions/runs/47426740730)

接下来先验证源码、归档哈希、OCI 层/内容与迁移，再按既有资源准入准备唯一环境切换；APP 与 Worker 共用同一已验镜像。新迁移3061、数据库备份、回滚边界及任务空闲需针对本次候选重新验证。不在测试机重新构建或启动额外数据库/容器，不清理备份、卷或回滚镜像，不无差别重建索引。资源再次达到停止条件时停止新增负载，保留已完成结果。

生产仍为 `dfcc585b0a3f647f958bc27b9ae4cc29322bb1de`。完整300题和全部剩余审计不统一阻塞独立修复；各功能仍须通过其实际适用的权限、安全、保真及质量验收后分批发布。
