# 模型调用治理生命周期修复

基线 main `b4b7b52a451f0cb105f2999d0f41c5135b205551`，独立 PR #385。复用现有后台模型 governor，保留 Redis 公平排队、授权与个人 MCP 协议，不增加物理调用重试。

| 上游 PR / commit | 最终实现与本地差异 | 决策与适配 |
|---|---|---|
| #4755 / `aa58192f8104` | 心跳 ZADD 会复活已经释放的持有者 | MERGE：仅 heartbeat 改为 ZAddXX，保留本地四键 FIFO Lua |
| #4872 / `dbacd57841d4` | idle stream 接收没有监听取消 | MERGE：接收和发送同时监听取消，先释放持有者再关闭输出，排空晚到流 |
| #4874 / `a07b171d45e8` | 固定容量 channel 无法安全修改并发数 | ADAPT：跟踪活动持有者与 FIFO 等待者；降低额度不取消已调用请求，提高额度优先唤醒原等待者 |
| #5015 / `b2cccea772c5` | 超大 batch size 导致整数溢出、切片 panic | MERGE：使用安全容量公式及有界增量，保留输入顺序 |
| #4014 / `6dd0a6a3d628` | Embedding pool 首错竞态 | BETTER_LOCAL：本地 stopped/recordError 已在同锁内，且取消并停止后续提交；保留本地实现 |
| #4870 / `07f36ed55eef` | 非正 batch size 校验 | BETTER_LOCAL：本地同时检查 nil pool、非正 batch size 与错误上下文；不覆盖 |

检查最终源码、测试、调用关系及同文件后续链。无数据库迁移或新增配置；六项需在语义台账登记、核验最新 main blob 后再递减队列，当前仍剩 793 项。

## 物理 Rerank 批次限流

原 protocolReranker 在一次操作内可并行多个真实 provider 批次，外层操作锁无法限制实际模型请求。本次在每个批次内部使用既有 GateNamedN，读取模型 MaxConcurrency；取消后入场前再次检查上下文。保留分数、全局索引、PassageLimiter、日志和 Langfuse 观测。前台沿用现有行为。

Redis 故障仍为原 fail-open 策略；未提供跨模型 Token/费用硬预算。若 provider 忽略取消且永不结束，排空协程仍可能存活，释放锁不代表强制中断远端计费。

## 验证及剩余边界

相同安全切片用例在冻结基线真实 panic/FAIL，候选 PASS。Linux 专项 CI 已通过八项具名行为的基线 FAIL 断言、候选 limiter/chat/rerank/utils 全套 race 三轮、真实隔离 Redis Rerank 批次竞争及原评测跨任务 governor 回归；最终 head 全部适用 CI 仍在进行。受控假 provider 不计真实企业费用或业务质量改善。

原 Token 预算八项行为 FAIL 与本 PR 的八项模型治理回归是不同测试，不能以本 PR 替代预算适配。

| 交付层次 | 状态 |
|---|---|
| 源码 | 完成，PR #385；本机 limiter/chat/rerank/embedding 构建 PASS |
| 专项云端 before/after、Redis、race | PASS，完整 CI 待最终完成 |
| 测试环境部署 | NOT_RUN |
| 真实业务验收与成本 A/B | NOT_RUN |
| 生产部署 | NOT_RUN |
