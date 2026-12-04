# 检索模块最终链路复核（第二批）

基线 `82a778c619bb5dee4fd3063935934dc2929a0bef`，对照上游最终 `71c32af9273482e0dad013d0e3bea2f4d719516c`。完整 commit、路径及 blob 证据见 `semantic-reviews.json`；不以 patch-id 不同判定缺失。

| 上游 PR / commit | main 源码及最终结论 | 本地 PR / 验证 | 剩余事项 |
|---|---|---|---|
| #4584 / `0419d0f92` | **PARTIAL**：`retriever/keywords_vector_hybrid_indexer.go` 已按 200 输入、每批 40 条保存，前窗保存完成才请求下一窗；核对取消、数量错误、保存失败与向量顺序测试。最终上游另含 precomputed 图像向量跨 composite engine 分窗，本地无此入口 | #333，实际 CI PASS；保留 `feishu_personal_exact_embedding.go` 分窗输入校验、累积向量证明及来源错误不重试 | 文本内存有界已实现；预计算图像分窗归多模态适配，不重复移植文本路径 |
| #4633 / `b040b97d4` | **ALREADY_PRESENT**：`chunker/splitter.go` 比较排序按起点升序、同起点终点降序；最终 `protected_spans_order_test.go` 完全相同 | #333，CI PASS；已有混合内容回归和微基准证据 | 同文件其他 token budget/offset 后继变化仍需单独复核；本条不将其算作完成 |
| #5217 / `0d8a82006` | **BETTER_LOCAL**：`knowledgebase_search_results.go` 在主名额之前过滤取消、删除、禁用、无效 chunk；hydrate 后核对身份和版本。`knowledgebase_search_rerank.go` 重排后再次核对状态/版本，保留 published read bundle | #330、#335 CI PASS；测试服务器真实 PG 检索回归 PASS；`knowledgebase_search_eligibility_test.go` 覆盖名额回填及模型调用期间取消/删除 | 已结合 #5359、#5424 最终链比较；真实业务 A/B、生产 NOT_RUN |
| #5259 / `dd09f4f03` | **PARTIAL**：main 的企业模型优先级 helper 已存在，但 KnowledgeQA 没有调用，默认重排被跳过 | 新 #346 修复真实调用，并增加真实事件分发用例；CI PENDING；Windows 测试链接 FAIL：MinGW 缺 `-lrstrtmgr` | 候选未合入前不标已完成；发布须真实排序 A/B；详见该 PR 的 19 文档 |
| #4402 / `2fac6381f` | **PARTIAL**：main 已在结构化 Agent 结果和 Personal MCP DTO 保留类型及来源；`search_knowledge.go:formatOutput` 的 XML 文本仍未输出 chunk_type | #335 已合入并通过 CI；`portal_parent_slots_test.go` 验证定位复制及脱敏 | 继续补齐 XML 属性和转义测试，保持现有工具协议和授权机制 |
| #4502 / `9110cb2da` | **DEFER**：上游对 `paradedb.score(anyelement)` / `pgsearch.score(anyelement)` 做 schema/参数/返回值白名单探测，按 repository 缓存成功结果；main 仍固定 ParadeDB。当前已验证部署为 ParadeDB 0.22.2，无已知 PolarDB 部署需求 | 现有实际 ParadeDB 检索 PASS；上游 mock 测试及事务回滚的真实目录 fixture 已检查；PolarDB NOT_RUN | 若引入，须同时修改普通查询和权限隔离 MATERIALIZED lexical 查询的评分表达式，保留授权在 LIMIT 前生效；不能用上游无本地授权的 SQL 覆盖现有实现 |

此批只关闭六个 commit 的语义待核查状态，保留三项 PARTIAL 和一项 DEFER，不能将它们计为全部功能交付。数据库迁移、生产权限、队列及存量索引均未修改；不需要全库重建。所有真实业务 A/B 和新生产部署仍未完成。
