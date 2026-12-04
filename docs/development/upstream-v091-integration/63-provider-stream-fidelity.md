# 模型流式解析保真修复

基线 main `b4b7b52a451f0cb105f2999d0f41c5135b205551`；只选择两项实际缺陷，不整体合并模型协议重构。最终实现核对上游 v0.9.1 `71c32af9273482e0dad013d0e3bea2f4d719516c`。

| 上游 PR / commit | 源码、调用链和最终差异 | 决策 / 风险与验证 |
|---|---|---|
| #4255 / `38621dba875847585678340168af549a94cadb58` | `internal/models/api/sse.go` 与完整 `sse_framing_test.go`；OpenAI Completions/Responses、Anthropic、Gemini 共用 NewSSEReader。本地逐 data 行发出，无法组装多行 JSON；最终实现处理 BOM、CR/LF/CRLF、分片 CRLF、相邻无空行完整包、EOF、畸形包后健康包；完整 JSON 立即发出，不等下一次网络读。组装最多 1 MiB / 128 data 行，避免无限缓存/重扫。 | MERGE，两个源码 blob 相同前不涉及其他企业定制；不是任意文本 SSE 的通用拼接器。既有 DONE/no-space/payload 回归保留。|
| #4253 / `cdd70b35d5225d74ada50d6d6b673a0edca5f00a` | `internal/models/api/json_field_extractor.go` 与完整 semantics 测试；StreamAssembler thought 与现有 SandboxFileProgress 的 path/content 使用同一 extractor。本地会把同名字串值当 key，并提前发出半个 UTF-16 代理对。最终实现验证 key 后冒号，跨 delta 等待低代理并成对解码；每个合法 UTF-8 分片边界与 encoding/json 对照。 | MERGE，仅修复既有解析器，不增加沙箱、远程 Shell 或工具权限；不是完整 JSON schema 验证器。 |

两项修复在 #3470 协议层重构之后，当前 main 已有该公共接口及全部调用点；检查 `v0.8.0..v0.9.1` 两个源文件历史，没有其他后续源文件修复需要重复移植。无迁移、无新增配置、无网络/鉴权/重试策略变化，不重试物理模型调用。

本机真实运行相同最终测试：冻结基线 **11 项顶层行为 FAIL**，不是编译失败；候选连同原有 SSE、extractor、progress 测试 **三轮 PASS**。receipt 见 [实际 before/after](evidence/provider-stream-before-after.json)。云端将执行基线断言、候选 race、完整 API/四 provider 回归并保留原始 JSONL。Token 预算原八项 FAIL 与此无关，仍未适配；本修复不计为预算通过或业务 A/B。

源码开发完成；云端 CI 待运行；测试部署、真实业务验收、生产部署均 **NOT_RUN**。原 793 队列需在审计台账登记并检查最新 main blob 后再递减，本文件不虚增完成数量。
