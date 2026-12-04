# 评测失败链与已合入检索/Wiki 复核

矩阵基线 main `b6b87d0fb987ebb42cfcfecdb384fc263e6f0228`。

新增 #5385 同步 passage 失败传播/评测资源清理的完整源码复核，本地 #360 已合入 `b6b87d0f`，BETTER_LOCAL。采用最终错误返回链并补齐加载/取消后的隔离资源清理，保留已注册引擎、并发、快照、空集拒绝与归属校验。最终适用 CI 全部 PASS；Windows 链接及早期 lint FAIL 保留，不宣称业务效果。

#354 已合入 `73cf4329319014a547fdda23e79e5f8fe599c432`，更新四个协议条目：Cohere 两项 BETTER_LOCAL，NIM/DashScope 校验 ALREADY_PRESENT。逐一复核当前 client、最终源码差异及完整适用 CI；DashScope 当前实现与最终上游相同。保留图片接口暂缓边界。

#356 图片引用已合入 `af2ccbe4`；#357 异常改写保护已合入 `dffb6e09`；#358 扫描 OCR 与引用归属已合入 `cf98f7ba`，最终适用 CI 均 PASS。重查共同大文件与最终修复链后，#4552 为 ALREADY_PRESENT，#4430/#4825 为 BETTER_LOCAL。模型替身与单位回归不计真实 Wiki 质量验收。

新增 #4820 批次内冲突重试为 ADAPT，候选 #363。不复制上游快照 DTO/仓储：本地 AfterFind 的原始 ETag、来源证明和恢复机制已更强；仅补页面级有界重试、重读和取消/来源复查。保留计费未知结果不重试。候选完整 CI PENDING，业务 NOT_RUN。

候选 #361 是本地数据集补强，无虚构上游编号：实际临时 Parquet 测试 PASS（2.112s），完整 CI PENDING。未知数据集 ID 不再被忽略，读取错误返回而非 panic；并不代表 JSONL/完整干扰语料/多模式已完成。

完整再审初次发现 7 项 STALE：图片守卫的共同文件，以及六个指标条目的 evaluation.go。逐个检查已合入差异，仅涉及错误传播/清理及独立 Wiki 链，排序参数、公式和快照/并发契约保留；刷新逐文件 blob 和证据后为 50 REVIEWED、1192 PENDING、0 STALE。原 853 项剩余 803 项，另外 389 个祖先/patch-id 项仍待语义验收，未因 patch-id 不同认定缺失。

#359 文档已合入，候选不得计为 main 已实现。测试机已恢复，只读调查和资源防护见 #364；当前缺少内核 Swap 限额能力，重负载验证 BLOCKED。冻结 main b6b87d0f 的发布产物构建已在 CI 启动（run 46826082381），未在测试机构建或部署。真实业务 A/B、统一部署及生产验收 NOT_RUN，生产仍 dfcc585b。
