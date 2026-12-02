# 专项进度与交付台账

目标仍在进行中；不能将本轮确定性缺陷修复当作整个 v0.8.2～v0.9.1 合入完成。

| 交付 | 分支/commit/PR | 测试 | A/B | 部署/生产 | 状态 |
|---|---|---|---|---|---|
| 全量提交与源码差异台账 | [PR #328](https://github.com/suoak/WeKnora/pull/328)；main merge `e2a26d3e68474a8b389e00c6614750a2eb6e72d1` | 脚本已执行；1,242 提交；全部已配置 CI PASS/SKIPPED | 不适用 | 不适用 | 已合入台账；853 项仍待语义复核 |
| P0 解析首批 | [PR #329](https://github.com/suoak/WeKnora/pull/329)；main merge `54bcbce0ef9bdf7456756654a290b5f412b65796` | 本地 197 Python：193 PASS/4 SKIP；Go chunker/docparser PASS；全套 CI、AnyDoc、镜像/烟测 PASS | fixture 前后；真实 300 题 NOT_RUN | NOT_RUN | 已合入 |
| P0 检索/维度隔离 | [PR #330](https://github.com/suoak/WeKnora/pull/330)；main merge `90a8863b9c1049a40112e7f5f2160a68db6cf5bd` | 候选 `34effdbfb37eeee04d64e861d948ce14b874b77d` 隔离 CI 和真实测试服务器指标/ParadeDB 检索 PASS；PR 全套已执行 CI PASS | 权限/状态/排序 fixture；真实 300 题 NOT_RUN | NOT_RUN | 已合入 |
| 指标最终修复链 | [PR #331](https://github.com/suoak/WeKnora/pull/331)；main merge `d4035e25687a4ae08af909ca60b88892935378ff` | 本地与全部已配置 CI PASS/SKIPPED | 同输入确定性数值对照已记录 | NOT_RUN | 已合入 |
| 300 题自建基线 | [PR #332](https://github.com/suoak/WeKnora/pull/332)；main merge `fbe269465086662a9cdac66b888add0d0b6afcbd` | DRAFT_REVIEW_REQUIRED；0 次真实运行；数据/生成器已合入 | NOT_RUN | NOT_RUN | 240 可回答 + 30 无答案 + 30 权限草案；尚未接入引擎/业务校核 |
| 索引窗口/保护区间排序 | [PR #333](https://github.com/suoak/WeKnora/pull/333)；main merge `4f50fca6c5cebdbfc6a4f03bb32af2543e566d9c` | 本地 retriever/chunker PASS；601 行独立 ParadeDB + race、完整构建/镜像烟测及 MCP CI PASS；条件项 SKIPPED | 16,000 行单次微基准 268ms → 111ms；非生产延迟 | NOT_RUN | 已合入 |
| 首批验收证据与清理 | [PR #334](https://github.com/suoak/WeKnora/pull/334)；main merge `22d237ef44f0d1b8df48dc8fbfa20d344158b4e1` | 已执行 CI PASS；条件项 SKIPPED；脱敏证据已保存 | 不适用 | 生产只读预检 | 已合入 |
| 同父块 TopK/工具来源信息 | [PR #335](https://github.com/suoak/WeKnora/pull/335)，已吸收最新 main `78f7e2ccb` | 本地 searchutil/reranking/chat pipeline/新增 handler 用例 PASS；Windows 全量工具/handler FAIL，不冒充通过；原始 HybridSearch/候选池新用例的 Linux/真实 PG 与组合回归以最新 SHA 为准 | 122 命中集中父块与单 Embedding 调用等受控用例；真实业务 A/B NOT_RUN | NOT_RUN | 持续补齐/验证 |
| XLSX 百分比保真 | [PR #336](https://github.com/suoak/WeKnora/pull/336)；main merge `d48745790bf555c0bd60ce460aa1bea30f32930c` | 本地 235 项：231 PASS/4 SKIPPED；最新全部适用 CI PASS，条件项 SKIPPED；未改动的消费者探测首次 FAIL，重跑 PASS | 显式关闭/开启、只读/回退与 row-aware 保真已验证；真实业务 Excel 抽样 NOT_RUN | NOT_RUN | 已合入 |
| 评测并发/快照/失败取消 | [PR #337](https://github.com/suoak/WeKnora/pull/337)；main merge `78f7e2ccb1e29238295d4d48ce48ce2e1468dbfd` | Linux race 重复 3 次与完整适用 CI PASS；条件项 SKIPPED；初轮 lint 未检查错误已修复 | 非业务评测；真实 300 题 NOT_RUN | NOT_RUN | 已合入，持久化/JSONL/中心未完成 |
| Wiki/评测中心/P1/P2 | 见 roadmap | NOT_RUN | NOT_RUN | NOT_RUN | 未完成 |

阻碍不是批准替代物：不能以本地测试代替 CI、PostgreSQL/ParadeDB 或生产验收。
已具备 GitHub repository API 管理/推送权限，无需因本机缺 gh 命令停下 PR 工作；使用已有凭据时不落盘或输出 token。
测试服务器实际连接、PR、CI、部署结果在执行后更新，失败保持原始证据。

已找到既有 `E:/AIData/Scoop/apps/gh/2.97.0/bin/gh.exe`，可用于后续 CI/PR 操作。
候选组合分支 `integration/upstream-v091-p0-candidate` 仅供隔离验证，不创建整体上游 merge PR。
新增 CI 工作流已修复 Debian 容器内 checkout safe.directory；早期失败和取消运行保留，不能算作成功。
测试服务器已连通；已授权清理悬空镜像及 16 份历史镜像导出包，累计释放约 2.36GiB，详见下方证据。

## 测试服务器与生产预检的实际边界

- `34effdbfb37eeee04d64e861d948ce14b874b77d` 的源码归档、CI 测试二进制及哈希已在独立目录验证。实际测试服务器的 `linux-metric`、`linux-retrieval` 均 PASS；`47d646...` 旧候选的 PASS 单独保留，没有套用于新提交。
- 另在测试服务器验证完整维度分组与拒绝不兼容配置；独立 DB 实际扩展版本 `pg_search=0.22.2`、`vector=0.8.1`。模型为受控测试边界，不能代表真实 LLM 语义质量。
- 已按用户授权清理超过 7 天悬空镜像及 16 份超过 30 天镜像导出包，共释放约 2.36GiB。所有目标路径、大小、时间与操作结果均在 evidence；没有删除业务数据库、数据卷或其他项目容器。
- 两个候选的独立 tmpfs PostgreSQL 均已在验收 PASS 后停止以释放资源，源码/测试二进制/日志/验收凭据均保留；未删除容器或业务数据卷。
- 生产仅执行只读预检：APP/前端实际 revision 均为初始基线 `dfcc585b0a3f647f958bc27b9ae4cc29322bb1de`，迁移 3055、dirty=false，扩展版本同测试环境。没有生产服务切换。
- APP/Worker/前端统一版本的新部署、真实 Codex/Harness/网页、300 题多模式 A/B、定向历史文档质量扫描：**NOT_RUN**。
- 完整功能语义复核、同父块 TopK、Wiki 增强、评测持久化/可视化中心与其余 P1/P2：**尚未完成**。本次不能称为整个专项验收完成。

各 PR 的实际 head、merge SHA、执行/跳过的检查结果见 `evidence/pr-*-acceptance.json`；条件未触发的 SKIPPED 检查不计为已执行通过。

## 后续组合验证与发布边界

- 候选 `528c83bb14211cfa3fe7d0cd0b966a9a78e95d79` 的归档已校验并暂存测试服务器；组合 CI 因 Debian 测试容器缺少 ensurepip 失败（run `46766084600`），没有生成可用于该候选的通过凭据或冒充完成部署。补齐 CI 依赖后将以包含 #335 最新改动及 #336/#337 的新组合重新验证。
- 发布不以完整 300 题多模式评测为统一门槛。检索改动须针对性真实 A/B 与延迟检查，解析须保真、权限/安全回归须通过；稳定能力按适用门槛分批发布。
- 真实 NTOS/业软等业务取样只经已有个人 Key 的实际授权范围；已请求现有配置/DPAPI 路径，不通过数据库管理员权限扩大个人可读范围，不将生成题或受控 fixture 记为真实业务效果。

## 2026-12-02 ????

- ??? fetch origin/main?`78f7e2ccb1e29238295d4d48ce48ce2e1468dbfd`?#336 ?? CI ????? `d48745790bf555c0bd60ce460aa1bea30f32930c`?#337 ?? CI???? race?????? `78f7e2ccb1e29238295d4d48ce48ce2e1468dbfd`????/????? acceptance evidence???? NOT_RUN?
- #335 head `15b1ed909d0d3735cfd37ef870c6a23cde2e6b0c` ??????? PASS????? MCP ?????? Portal ???????????????????? CI??????
- ?? Key ?????????????????? MCP ???????? 81 ??7488 ????? NTOS???????Bug????Excel ???? 18 ????? 8 ??????????????????????? read_document limit ??????? FAIL ?????? 18/18 ??????????????????????????
- ???????????????????????????????? A/B ?????????? Codex/Harness/??????????????? NOT_RUN?????????????????????????
