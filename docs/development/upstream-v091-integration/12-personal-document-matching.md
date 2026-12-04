# Personal MCP 长文档短语读取

真实 Codex 基线调用生产 `dfcc585b0a3f647f958bc27b9ae4cc29322bb1de`：混合检索成功；随后 `read_document` 携带 query、limit=8 读取一份 7,823 块的授权文档失败。相同文档不带 query 的分页读取已成功。此轮实际客户端验收 **FAIL**，不能用直接 HTTP 测试或更改提示词掩盖。

根因是 Personal query 分支调用 `ReadDocument`，先加载全文并受 1,000 块安全上限限制，再在内存筛选和分页。工具 schema 已承诺 query 定位，这一路径没有使用已有分页仓储。

新增可选仓储能力 `ListReadableTextMatches`：在同租户、同文档、同库且启用、未删除的文本块范围内寻找大小写不敏感的原文短语，保留匹配前后各一块上下文，按 chunk_index/id 稳定排序，再返回指定页及匹配窗口总数。SQL 中只物化 ID、序号和命中布尔值，响应正文受每页最多 100 块限制；百分号、下划线按普通文字处理，不是 LIKE 通配符。不增加向量、模型调用或迁移。

`PortalMCPKnowledge.ReadDocumentMatches` 沿用 ResolveDocument、独立发布来源上下文、私有/历史来源读守卫、Exact worker/published 前后校验和最终撤权复核。没有新增可读文档/块类型。不支持可选能力的旧适配器保持原有全文安全上限及已脱敏文字过滤，不强迫旧 Python MCP 改造。原始工具参数与 total/chunks 响应结构保持。

已增加大于 1,000 块、跨末页匹配、重叠上下文、分页、字面通配符、精确工作域撤权与真实 MCP HTTP 路由测试；仓储 SQLite 检查已 PASS。最新增量 CI、真实 PostgreSQL、候选客户端验证、网页及测试/生产部署仍 **NOT_RUN**。私有 Codex 原始日志保存在仓库外，不能将本修复用例视为真实业务 A/B 已完成。
