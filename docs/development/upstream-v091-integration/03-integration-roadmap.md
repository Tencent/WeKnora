# 分专项执行路线

所有开发从重新获取的 main 创建独立分支/PR。提交台账与人工核查结论分离；未核实的项不直接 cherry-pick。

| 批次 | 内容 | 前置条件 | 合入/发布条件 | 状态 |
|---|---|---|---|---|
| A | 完整提交/patch-id/源码/测试/迁移/配置台账与已核实差异 | 四 tag 与最新 main | 可复跑，未核查项明确 PENDING | 台账完成，完整语义审查未完成 |
| B1 P0 | 检索限额前 hydrate、取消/禁用/失效块过滤、rerank revision fence | 保留 exact published read 与 owner/caller 模型语义 | service/ACL/MCP 回归 + 真实 PG/ParadeDB + CI | #330 已合入；部署/真实客户端 NOT_RUN |
| B2 P0 | XLSX literal/type、DOCX 最终修复链、PDF canonical glyph locator | 保留 row-aware 和 Office guard | 解析语料 + Office 加密/IRM + Go ingest + CI | #329 已合入；历史文档定向检查/部署 NOT_RUN |
| B3 P0 | 指标纠偏、可复现评测基线 | 复用 EvaluationService/API | MAP/NDCG/Recall/BLEU 全链回归，前后同题比较 | #331 指标修复已合入；#332 数据集草案已合入，真实 300 题 A/B NOT_RUN |
| C P0 | RRF UI、同父块 TopK、异模型分组、pgsearch scoring、索引窗口、ChunkType | B1、固定数据/模型/授权快照的 A/B | 各调用端共享底层，协议兼容 | 维度分组 #330、索引窗口 #333 已合入；同父块/工具来源信息开发验证中；其余待开发 |
| D P0 | Wiki 状态/批量重试/有界启动/反链/冲突重试/重写保护/人工协作 | 保留式恢复与来源证明基线 | 持久任务不丢失、故障注入、MCP 来源追溯 | 待逐项适配 |
| E P0 | 评测持久化/历史对比/管理员中心/失败明细 | 现有引擎与路由复用；新迁移语义审查 | 隔离数据、受控并发、权限测试、同题 A/B | 待开发 |
| F P1 | 自动标签、原文定位全链、画廊/OCR、飞书/Confluence、独立问题模型 | P0 稳定与完整语义核查 | 人工标签/模型继承/授权同步不退化 | 待开发 |
| G P2 | 裁剪企业助手及多模态 embedding 试点 | P0/P1 实测价值 | 小范围隔离试点，能回滚 | DEFER |

任何实际已完成且满足上述验证的 PR 及时合入。不能将 NOT_RUN 的真实数据库/权限验收算作通过后提前发布。
数据库只新增语义唯一的新迁移，不复制冲突版本号；已有 000xxx 与 003xxx 分支均需审查。
第一批代码只修改读路径和解析/指标，无数据库迁移、任务清空或历史文档批量写入。
