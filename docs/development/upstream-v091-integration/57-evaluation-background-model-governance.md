# 评测复用现有后台模型并发治理

最终交付：#381 head `15757b0fc18bd7fb61d4d34df0cb533b5b5c6788` 全部 15 项检查 SUCCESS，含真实隔离 Redis before/after、完整评测/limiter race；已合入 main `139f04e5ef832df49c602e6558bc30251da3f7d9`。凭据 `evidence/pr-381-acceptance.json`。下方“CI 尚未完成”保留为初始记录，由本条覆盖；真实业务、部署和生产验收仍 NOT_RUN。

开发基线 main `49baf20771045938892d917f3586c7b61658cc6c`。这是复用 EvaluationService、JSONL 数据集及原模型 governor 后发现的本地调用链缺陷，不虚构对应上游 PR，也不重复实现队列或信号量。

评测由 API 直接启动 goroutine，没有经过 asynq 的 backgroundTaskMiddleware；EvalDataset 调用的 QA/模型链路因此可能仍被当成交互请求。现有 governor 只限制带 BackgroundTaskContextKey 的调用，单评测两 worker 并不等于跨评测、跨导入的共享模型并发受到限制。

在实际 EvalDataset 入口派生后台上下文，使索引和 QA 的现有模型 wrapper 识别它，复用 model.max_concurrency、模型自己的 MaxConcurrency、Redis 分布式后端及 Lite 本地后端。Context.Clone 注册表本来就保留该标记；本次不修改克隆、租户、来源权限、物理模型调用审计或取消传播。派生上下文不会修改调用方的交互上下文。

## 验证边界

- 新回归同时运行两项评测，通过实际 EvalDataset、语料/指标逻辑和原 governor，在仅替代模型 provider 边界的 fixture 上检查共享峰值为 1、索引与 QA 均带后台标记、两项任务进度完成且原调用方上下文未改变。fixture 调用次数不算真实付费模型调用或业务评测。
- 独立云端任务使用真实隔离 Redis DB 15，强制要求 fixture 可达、只允许 loopback；先把相同测试放进冻结基线，再验证候选和原 limiter/race。基线必须失败于并发断言，不接受编译、连接或 fixture 失败作为缺陷复现。
- 本机尝试按生产文件组隔离编译，但缺少该组外的原生清理 helper/fixture 导致 setup FAIL，未执行行为断言，不能计为 baseline FAIL/PASS。正式 before/after 结果以 Linux 完整 service 包为准。
- 云端 CI 尚未完成；真实企业模型流量、业务 A/B、测试部署及生产验收 **NOT_RUN**。不启动测试机数据库或构建、不调用真实模型。

## 尚未完成

沿用原 governor 的按模型限额和 Redis 故障 fail-open 语义，不宣称强制全模型总预算、费用/Token 硬预算或所有 provider 的完整治理。当前 Rerank 没有同样的并发 wrapper，仍需单独核查。评测任务/逐题结果持久化、重启与取消、多模式、可视化中心及真实题库仍独立推进；本批不把它们标为完成。
