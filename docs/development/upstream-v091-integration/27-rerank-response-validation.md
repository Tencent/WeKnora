# Rerank 响应保真与单次请求路径

源码基线：main `2a0372a13e5c39860ed192571ec71af068b95213`。独立分支 `fix/upstream-v091-rerank-response-validation`。

| 最终修复链 | 决策及实际改动 |
|---|---|
| #4518 `81f0dc2d3676048bc747ef02107ef6bfba2ae869` | ADAPT：Cohere 形状响应支持自托管裸数组，保留包装数组、score 别名、原请求选项及越界检查 |
| #5130 `c4ae72706dc0af82a546389501fd37c2f044f29c` | ADAPT：HTTP 200 的缺失/null results 不再当成成功空排序，显式空数组继续允许 |
| #5527 `4362b010256964ca7af9efd5cb8d41328ec5c331` | ADAPT：NIM 必填字段、索引范围和唯一性校验，保留原始 logits 和对应原文 |
| `0d370dc9b967501b5aa1e3af43a791500fd702ae` | MERGE：DashScope 最终必填字段、范围和唯一性校验及完整测试 |
| 本地补强 | Cohere 最终上游未完整拒绝缺字段/重复行：增加 presence 与唯一性校验，坏行整体返回 nil/error；显式零分优先于备用分数，负分不截断 |

实际路径是 `internal/models/api/{cohererank,nimrerank,dashscoperank}/client.go`。每种客户端仍在一次 PostJSON 后解码/校验，不增加模型调用、协议探测或重试。保留企业租户模型解析、防重复计费及后续权限/候选再校验。Cohere/NIM 最终上游文件中的图片扩展未引入，多模态另行审核。合法部分排序继续支持。

先移植最终回归，原实现三个协议包均 FAIL；Cohere 额外坏行基线也 FAIL。最终实际执行以下六包测试，均 PASS：

```
go test ./internal/models/api/cohererank ./internal/models/api/nimrerank ./internal/models/api/dashscoperank ./internal/models/rerank ./internal/models/parity ./internal/reranking -count=1 -timeout=180s
```

对应耗时 3.354s / 3.375s / 3.313s / 3.290s / 5.171s / 4.298s。Windows Go 1.26.11，现有 MinGW 使用 CGO_LDFLAGS=-lssp。覆盖缺失/null 数组、坏行、越界、重复索引、显式空数组、合法部分排序、裸数组、零分及负分。日志校验和见 `evidence/rerank-protocol-local.json`。原始说明文件曾因 PowerShell 管道 ASCII 编码损坏，此提交修正文档编码，运行代码与回归测试未因此改动。

Linux CI PENDING；真实模型/业务 A/B NOT_RUN；测试机验收 BLOCKED（用户要求停止追加故障测试机工作）；部署及生产验收 NOT_RUN。上述回归不计为真实业务 300 题完成。
