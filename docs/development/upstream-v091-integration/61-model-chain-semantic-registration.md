# 已合入模型链语义登记与共享路径重验

冻结并完整重新生成 main `b8067ee6649c78c49021d9e464cfbb0f513656b5` 的四版本清单。1,242 项非合并提交全部保留：387 项祖先、2 项等价 patch-id、853 项原始语义队列。当前 **71 REVIEWED、0 STALE、1171 PENDING**；原队列完成 68 项、剩余 **785**，另 3 项祖先人工核查不重复抵扣。

本次只登记 8 项新增的实际源码核查。模型/检索模块预选包有 58 项，尚有 50 项未完成登记；不能把选中、文件存在或 patch-id 不同当作语义完成，更不能声称完成了本轮建议的 50～100 项。

| 上游 commit / PR | 最终决策与证据 | 本地合入 |
|---|---|---|
| aa58192f8104 / #4755 | ALREADY_PRESENT：心跳只更新仍存活的租约，保留四键 FIFO 等待机制 | #385 |
| dbacd57841d4 / #4872 | ALREADY_PRESENT：idle receive/send 取消释放及晚到流处理，物理调用不重试 | #385 |
| a07b171d45e8 / #4874 | BETTER_LOCAL：本地动态并发适配保留 FIFO，不取消已有持有者 | #385 |
| b2cccea772c5 / #5015 | ALREADY_PRESENT：安全批次容量和推进公式，MaxInt 不再溢出 | #385 |
| 6dd0a6a3d628 / #4014 | BETTER_LOCAL：已有同锁首错保护、取消和停止提交；未用较弱实现覆盖 | #385 组合验证，batch.go 保持本地 |
| 07f36ed55eef / #4870 | BETTER_LOCAL：已有非正大小、nil pool 及上下文验证 | #385 组合验证，batch.go 保持本地 |
| cdd70b35d522 / #4253 | ALREADY_PRESENT：分片代理对、同名字串值与 key 识别修复 | #386 |
| 38621dba8758 / #4255 | ALREADY_PRESENT：有界多行 JSON SSE、BOM/CRLF 及即时完整包修复 | #386 |

逐项完整 SHA、最终上游源码/测试及本地 blob、调用关系、依赖、风险、验证和本地 PR/merge SHA 均已写入 semantic-reviews.json。详细初始差异与选择性适配见 [62](62-model-governor-lifecycle.md)、[63](63-provider-stream-fidelity.md)。无迁移或生产配置切换。

## 17 项原核查重验

完整重生成首先标记 17 项 STALE，未直接刷新为通过。实际阅读 `139f04e5..b8067ee6` 的共享路径差异后逐项记录：

- 评测 evaluation.go 新增可选持久运行绑定、租户快照读取、隔离库配置、逐步调用收据、恢复复用及取消信号；原指标计算、排名和完整语料逻辑继续复用。knowledge_create.go 只在评测绑定内关闭附加生成任务。不将新增中心当作权限/引用准确率专项指标或硬费用预算已完成。
- Wiki 旧链新增 opt-in strict_cells、精确编辑授权和阻塞恢复。实际检查 guardedWikiWrite → withWikiDependencies → 物理来源证明/恢复边界，确认链接/元数据维护不变更正文，历史、ETag、原反向链接算法、领取框架和费用收据仍保留。新增 fixture 只补规范 KB 表。
- 界面只新增策略/复核入口；原上传默认值、目录、历史与下载链未替换。发现新文案编码损坏已另行修复，不把类型检查等同于实际网页通过。

这 17 项只是已有证据重验，不增加新增完成数；每项保存此次读取路径和重验说明，最终 0 STALE。

## 交付状态

#383 评测中心 MVP、#384 严格 Wiki、#385 模型治理、#386 流式保真均已通过其最终 head 全部适用 CI 并合入，凭据为 evidence/pr-383～386-acceptance.json。源代码完成和云端 CI 通过，不代表已部署。

评测中心目前提供 bm25/vector/hybrid/rerank/rag；Wiki、Wiki+RAG、Go Personal MCP 模式、专门的权限/无答案/引用准确性指标、精确物理费用预算仍未完成。Redis fail-open 与跨模型总预算继续列为风险。真实业务问题数据、逐题 A/B、模型费用变化、测试部署、网页/Codex/Go MCP 业务验收及生产发布均 NOT_RUN。

139f04e5 完整构建产物之前已核验 SHA256/源版本；后续固定 b4b7b52a 云端构建 47012700608 的 native-app 和 frontend SUCCESS，但尚未对该批下载执行全量哈希复核，也不含后续 #384～386。更新候选将按统一版本流程准备；测试机未新增任何负载。
