# 评测指标六项最终链源码复核

基线 `6c3f3aa6ff31a64cae5aad3bc2b47e35e27bbeb9`，最终上游 `71c32af9273482e0dad013d0e3bea2f4d719516c`。六个提交的实现及测试已逐项复核；整个 `internal/application/service/metric/` 与最终上游仅相差本地增加的 `upstream_baseline_test.go`，其他源码和测试 blob 相同。下列能力由已合并的本地 #331 提供，当前决策均为 **ALREADY_PRESENT**，无需重复移植。

| 上游 PR / commit | 当前源码与行为 | 依赖、风险与验证 |
|---|---|---|
| [#4746](https://github.com/Tencent/WeKnora/pull/4746) / `db1b0e1e519c3f422549bc826aa2a9e1ae72313d` | `metric/common.go:splitSentences` 保留每个中英文句段，避免 BLEU/ROUGE 漏掉交替句段；`common_test.go` 覆盖空白、连续句号、中英文和所有句段计分 | BLEU/ROUGE 共用分句入口；不改变分块或检索。实际业务答案评测仍 NOT_RUN |
| [#4771](https://github.com/Tencent/WeKnora/pull/4771) / `25cdf45209ab1ad9c9b0bacf0a517edac608a849` | `metric/map.go` 在每个 GT 集合内只计首次相关 ID，以全部相关文档数为分母；`map_test.go` 检查不完整召回及输入不被改写 | 旧分数可能虚高，算法 A/B 应双方统一使用同一计分版本；不是召回算法改善 |
| 无独立 PR / [`500d2ff43f106495a0b2aee3b544f6ba001af60d`](https://github.com/Tencent/WeKnora/commit/500d2ff43f106495a0b2aee3b544f6ba001af60d) | `metric/bleu.go` 非平滑模式下，正权重 n-gram 零精度保持零分；`bleu_test.go` 覆盖该分支 | 当前 `metric_hook.go` 默认使用平滑 BLEU，修复的非平滑分支主要服务显式调用者，不误报默认线上答案分数已改变 |
| 无独立 PR / [`c7e3ed396e7fc933386e2011e92417d2f2db4e61`](https://github.com/Tencent/WeKnora/commit/c7e3ed396e7fc933386e2011e92417d2f2db4e61) | `metric/ndcg.go` 理想排序按 `min(全部唯一 GT, K)` 归一化，短返回列表不再直接满分；`ndcg_test.go` 包含 1/3 命中为 0.469278726、重复 GT、空返回及 K 截断 | 与 #4995 一起看最终实现，不能覆盖后续首次命中增益修复 |
| [#4995](https://github.com/Tencent/WeKnora/pull/4995) / `fb928da8b85ec8fd50c7f2400b7d8761bfab4a01` | `metric/common.go:Hit` 与 `ndcg.go` 对重复 ID 只计首次；重复项仍占原排序位置；`retrieval_duplicates_test.go` 检查重复项不补足遗漏证据、不跨越 cutoff、输入不被改写 | Precision/Recall/NDCG 共同口径，保留原排名折扣；不能把去重后的计分改动当作真实父块检索 A/B |
| [#4871](https://github.com/Tencent/WeKnora/pull/4871) / `98d3bbc62e7fc38c2703e001dc2b7d9a94b74564` | `metric/common.go:wordTokenPattern` 包级复用固定正则；`common_test.go` 并行文本用例及 benchmark 覆盖分词顺序、符号、混合文本 | 不重新定义分词语义；保留现有 CGO/Jieba 配置，不以 benchmark 替代业务质量验证 |

实际调用链为 `evaluation.go:EvalDataset` → `metric_hook.go:MetricResult` → 指标 `Compute`。NDCG@3/@10、MAP、Precision/Recall 与 BLEU/ROUGE 已挂接现有评测引擎；没有新增重复引擎、API、迁移或配置。#337 的并发及快照修复独立保留。持久化、JSONL、多模式中心、历史评测异常召回全链及业务答案/权限验证仍未由这六个计算层修复完成。

验证凭据：`evidence/pr-331-acceptance.json`、`evidence/metric-baseline.json`、`evidence/metric-candidate.json`。当前相同指标源码还在测试服务器 `47dab72f…` 对应 Linux 测试二进制执行通过，见 `evidence/test-host-47dab72f4d98-engine.json`；该包本身不访问 PostgreSQL，不将其称为数据库或真实业务评测。上述更新仅补齐语义台账，不进行模型调用或生产重建。
