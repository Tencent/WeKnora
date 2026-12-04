# 默认评测数据集加载错误与选择语义

基线 main `73cf4329319014a547fdda23e79e5f8fe599c432`。本地补强，无虚构上游 PR。原 GetDatasetByID 无视传入 ID，DefaultDataset 五次读取失败均直接 panic；缺少部署数据文件可使后台评测 panic，而非返回任务失败。

默认加载改为返回错误，保留原 Parquet 格式和默认目录；取消在加载前后返回 context 错误。空 ID/default 使用默认集，其他 ID 显式报未知数据集，不再默默换成另一份数据。当前尚未实现 JSONL，不能把该错误当作 JSONL 已支持。全仓只有这一个 DefaultDataset 调用点，已核查并适配错误签名。

问题迭代按 QID 排序，确保相同冻结语料的输入顺序稳定；不改标签、权限、企业模型或业务文档。不能由稳定顺序推导为真实业务 A/B 已完成。

实际直接编译生产 dataset.go 与新测试，使用真实临时 Parquet 文件：五种文件缺失、损坏文件、未知 ID、二十次稳定排序、问答与证据对应、已取消上下文全部 PASS（2.112s）。这不是完整 service 包测试；完整后端、race 及企业权限回归由 CI 执行，当前 PENDING。

已知剩余问题：旧 EvalDataset 从 QA 相关 passage 组建语料，可能丢掉完整 corpus 中的干扰文档；JSONL 接入必须同时保留完整固定语料、密集 ID 映射与来源/权限预期，不能只让加载器“读通”。无答案、越权、多模式、持久化及中心 UI 仍未完成。真实模型/业务 A/B NOT_RUN，测试机 BLOCKED，部署/生产 NOT_RUN。
