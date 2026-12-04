# Lite 执行器的稳定任务身份

基线 main `abe7b824051155660788787c352627efbe4f89d4`。这是上游 #4732 `2d1cd2712acbbd56f38c55d6dd48515cf94888bc` 中有界 Wiki 启动的前置依赖，只适配已读取的最终 `sync_task.go` TaskID 部分及 `sync_task_id_test.go`。管理员文档进度、批量启动、单文档 claim 和前端没有完成，不计为整个 #4732 已覆盖或合入。

最终 #371 已通过全部 11 项适用 CI 并合入 main `0719309303f54fb7c41bf5f23fe8ef1f86e9747f`，见 [合入凭据](evidence/pr-371-acceptance.json)。下表保留首轮失败，不将后续通过覆盖为从未失败；测试部署、真实业务与生产仍 NOT_RUN。

旧 Lite 执行器忽略 `asynq.TaskID`：请求的稳定 ID 被替换成随机 UUID，同一队列的相同任务可以重复启动。现在合并 NewTask/Enqueue 的 TaskID 和 Queue 参数，以 Enqueue 的参数为准；同一队列 ID 在延迟、执行、重试及失败回调期间保留，重复请求返回 `asynq.ErrTaskIDConflict`。不同队列可使用同一 ID，任务退出后允许再次使用。

执行器与业务处理器注入分成两个文件，仍是同一个实现和公开类型，不新增引擎。保留 TaskInfo 的现有 Lite 队列输出、无显式 ID 时的 UUID、重试/超时/Deadline、panic 恢复、最终失败回调，以及后台模型并发治理标记和飞书私有任务包装。没有清理任务、改变个人工具协议、重置失败预算或调用模型。

| 验证 | 当前结果 |
|---|---|
| 原生产执行器：显式身份与重复请求 | 两项 FAIL，2.326s：返回随机 UUID，重复无冲突 |
| 候选实际执行器：身份、延迟保留、跨队列、成功/失败后释放、原有选项/截止/重试上下文 | PASS，2.757s |
| 新增 16 路同时竞争同一 ID，加上前述完整执行器用例 | PASS，2.230s：仅接受一路，其余为明确冲突 |
| 格式/差异检查 | PASS |
| 首轮 lint | FAIL：拆分文件后 NewSyncTaskExecutor 缺导出注释；补齐后最终 head lint PASS |
| Linux 完整 router + race 三轮 | PASS，独立 task-id-and-retry-race 专项 |
| 注册业务处理器/私有包装/模型限额/MCP 等完整 CI | PASS，含完整后端、Portal/RBAC、Personal MCP、模型记账、真实 PostgreSQL 升级及镜像启动 |
| 测试部署、真实业务、生产 | NOT_RUN |

这是进程内稳定 ID 保护，不能替代 Redis 持久化、全局并发/公平排队或模型物理调用记账，也不限制不同 ID 的总任务数。已有的模型调用防重复计费机制继续保留；管理员 Wiki 请求数量上限和单文档原子 claim 仍需后续接入。
