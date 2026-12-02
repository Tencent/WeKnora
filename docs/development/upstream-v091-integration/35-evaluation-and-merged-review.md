# 评测失败链与已合入检索/Wiki 复核

矩阵基线 main `af2ccbe4e50c453800d55ce1a2150a089615b8bc`。

新增 #5385 同步 passage 失败传播/评测资源清理的完整源码复核，ADAPT，本地候选 #360。确认旧调用会忽略索引失败，且评测已有注册 API 和独立临时知识库；不重复开发引擎。采用最终三个实现文件及测试意图，保留本地并发/快照/空集拒绝与归属校验，详见台账。Windows 选择测试链接 FAIL，Linux CI PENDING，不宣称业务效果。

#354 已合入 `73cf4329319014a547fdda23e79e5f8fe599c432`，更新四个协议条目：Cohere 两项 BETTER_LOCAL，NIM/DashScope 校验 ALREADY_PRESENT。逐一复核当前 client、最终源码差异及完整适用 CI；DashScope 当前实现与最终上游相同。保留图片接口暂缓边界。

#356 已合入 `af2ccbe4e50c453800d55ce1a2150a089615b8bc`，#4552 改为 ALREADY_PRESENT，完整适用 CI 含 Wiki 来源证明/恢复/race 已通过。共同大文件中的 #4430/#4825 条目重新检查 mask/unmask 差异，原独立缺口仍然存在，保留 ADAPT 候选结论；不因 blob 改变重复移植。

候选 #361 是本地数据集补强，无虚构上游编号：实际临时 Parquet 测试 PASS（2.112s），完整 CI PENDING。未知数据集 ID 不再被忽略，读取错误返回而非 panic；并不代表 JSONL/完整干扰语料/多模式已完成。

人工语义复核共 49 项，原 853 项剩余 804 项；另外 389 个祖先/patch-id 项仍待语义验收。本分支依赖 #359 文档先合入，候选不得计为 main 已实现。真实业务 A/B、当前 main 统一部署及生产验收 NOT_RUN；故障测试机暂停追加工作，生产仍 dfcc585b。
