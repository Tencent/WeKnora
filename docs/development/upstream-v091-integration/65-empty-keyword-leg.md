# SQLite 空关键词分支与 Hybrid 向量召回

对照上游 `e8e0d2ed4bd660c46313884d2f2b3b243d7c318d` 的 v0.9.1 最终实现，决策 MERGE。当前主线对纯标点、空白或 Emoji 分词后得到空 FTS 表达式；FTS5 MATCH 空表达式报错，Hybrid 因而连健康的向量结果也丢失。修复仅在空分词后结束关键词分支，向量分支照常执行。

保留本地 GuardDocumentRetrieval、规范文档/租户/正文版本过滤、排除集合和 materialized KNN IN 能力检查及 HOLD 行为。未整体覆盖上游 SQLite repository，也未移植其 FTS 自动初始化/重建、删除事务等其他补丁。无迁移、模型变化或全库重建。

相同两项最终上游行为测试在 main `b8067ee6649c78c49021d9e464cfbb0f513656b5` 实际 FAIL，候选真实本机 SQLite+FTS5+vec0 完整检索器套件 PASS；非编译失败冒充基线。初次缺 sqlite3.h 的本机构建失败单独保留，使用已缓存同版 go-sqlite3 v1.14.24 的头文件后才运行有效对比。云端须强制 sqlite_fts5、断言两项均实际执行、保留基线 FAIL 和候选 race 三轮。

源码候选；云端 CI 未完成。真实 PostgreSQL/业务 A/B、测试部署、网页/Codex/Go MCP 验收和生产发布 NOT_RUN。没有在测试机追加负载，没有修改已有模型调用治理或 MCP 协议。
