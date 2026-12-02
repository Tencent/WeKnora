# 评测钩子保留错误召回的排名与分母

基线 main：`aa566557943801a466b6a01307f3b55c0ade8f65`。对照上游最终 `71c32af9273482e0dad013d0e3bea2f4d719516c` 的 `internal/application/service/metric_hook.go`，两边均存在此缺陷：只把能匹配标准证据的召回写入指标输入，并提前去掉重复命中。它不是可以直接移植的上游修复，而是已有 #4995/#4871 指标修复之外的本地补强。

错误召回被过滤后，Precision 的分母缩小，MRR/NDCG/MAP 的排名前移。原始排名中不相关条目和重复条目应保留，相关条目是否重复得分由已有指标计算器处理。

本次保留每个返回位置，为未匹配的条目生成与标准 PID 不冲突的内部标识；即便数据集使用负数 PID 也不会误算命中。空内容和空指针按未命中保留位置；证据文本缺少对应 PID 时不越界、不授予命中。保持原有 Rerank 优先、空 Rerank 回退 Search 的选择方式。

| 确定性回归输入 | 原实现 | 候选实现 |
|---|---|---|
| 错误结果在第一位，正确证据在第二位 | Precision=1、MRR=1，测试 FAIL | Precision=0.5、MRR=0.5，PASS |
| 三条错误结果后出现正确证据 | Precision=1、MRR=1，测试 FAIL | Precision=0.25、MRR=0.25、NDCG@3=0，PASS |
| 结果列表有空指针 | panic，基线测试终止 | 保留未命中位置，PASS |
| 重复命中、Rerank 选择、全未命中、负数 PID、文本与 PID 长度不一致 | 基线在前述 panic 后未执行 | 五项 PASS |

验证实际使用生产 `metric_hook.go`，没有重写指标公式或调用远端模型：8 项钩子用例 PASS（1.840s），`./internal/application/service/metric` 全套 PASS（1.750s），格式与差异检查 PASS。新增用例纳入既有 Linux evaluation race 专项，CI NOT_RUN；合入、部署及真实业务 A/B NOT_RUN。

仍保留的限制：内容包含匹配可能混淆重叠文本，尚未完成按原始 chunk/文档身份的准确映射；当前旧 Parquet 路径未把全部干扰语料交给评测索引，稀疏 PID 分配也待修复；JSONL、持久化、权限/无答案评测及可视化中心未完成。因此这些单元回归数值不能代表真实企业检索质量。
