# Batch143：前端、CLI与工具模块源码审查

## Batch143 source checkpoint

冻结 main `fe24226125f0ed7d6465ca1596f18a5c45b96918`；上游最终 `71c32af9273482e0dad013d0e3bea2f4d719516c`。789 REVIEWED/0 STALE；原853队列剩78，完整1242清单剩453 PENDING。首次公开新增53＝31全新独立审查＋22旧私有恢复；72旧行精确源码重验证、#485将89e3273d改ALREADY_PRESENT均新增0。来源审查冻结e4c，所有新增绑定在fe242仍相同。见 [集中模块报告](143-module-batch-source-review.md) 和 [逐提交收据](evidence/batch143-source-coverage.json)。

保留CallTool尝试后未知结果不自动重放、PG显式错误向量拒绝、Personal/sourceproof/checkpoint/SID/MCP只读权限、row-aware/OfficeIRM/Wiki和physical-ledger。单条keyword-only Index有空embedding参数契约缺口，当前未发现生产调用入口；当前MVP使用的BatchIndex不受该缺口影响，修复未包含。未合入#488不属于本批。

源码闭环不等于运行或部署：真实业务A/B、生产NOT_RUN；部署仍为b797；e4c构建产物PASS由root既有产物验核确认，但该候选部署尚未完成。本批未执行产品测试、模型、数据库或服务器动作。下文历史检查点保留原冻结时间和数量。

## 覆盖与来源

本批首次公开53个原UNRESOLVED/PENDING提交：frontend26（4新＋22旧私有恢复）、other20、assistant已完成7。原始pending新增公开覆盖53不等于全新审查次数31；恢复22保留旧checkpoint/record哈希、原local/final与e4c重验证收据。未完成的frontend1、other5、assistant13均留pending，不按配额计入。各原提交完整changedpaths、最终修复链、符号/非函数、调用者/测试源码、配置/迁移和blob/null见semantic-reviews.json；集中来源与差异收据见[batch143 evidence](evidence/batch143-source-coverage.json)。

## 当前main模块重验证（新增审查0）

原736行中664绑定未变，保持历史reviewed_local_sha；72行/11路径按7c→e4c的#483/#484及e4c→fe242的#485实际差异逐path重绑定。#483在ownership校验之后为评测建立独立路由视图：BM25只keyword、Vector只vector，拒绝缺失能力且在删除旧块前退出；共享engine能力和普通/Personal ledger路径保留。PG无向量参数存SQL NULL，显式错误/缺失/空向量继续fail-closed，不能以假向量或宽松校验绕过。

#484本地未派发证明才允许重试；尝试CallTool后的404、网络、RPC、取消或OAuth错误标为unknown/retryablefalse，OAuth刷新不再次调用同一工具。保留approval和租户/principal隔离；这是单次进程内防重放，不是持久化exactly-once保证。

#485实际合入后，89e3273d目的改为ALREADY_PRESENT：handler绑定前Enabledtrue默认、移除GORM defaulttrue，使显式false落库；强SQL默认/租户可见性测试源码保留。没有迁移、回填或批量启用服务，新增原审查0。

单条keyword-only Index仍显式传空embedding map，被PG新校验拒绝。静态完整Go调用搜索只发现Composite转发和Vector单测，未发现生产入口；当前评测/knowledge过程使用BatchIndex，不受该单条缺口影响。建议仅将Index的embedding键赋值移入Vector分支，保留PG严格拒绝。修复不在此冻结版本，不能描述为已修复或已证实生产回归。

## 验证边界

本次只做Git源码和结构校验；新增测试未运行、真实业务A/B和生产NOT_RUN。部署仍b797；e4c构建产物PASS按root已验核记录，候选部署未完成。保留Feishu Personal OAuth/sourceproof/checkpoint/SID、GoPersonalMCP只读、row-aware、OfficeIRM、Wiki、physical-ledger与数据历史。content clock元数据不是全文重建；不引入未合入#488或新的数据源/模型调用。
