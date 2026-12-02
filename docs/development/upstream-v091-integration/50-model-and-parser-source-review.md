# 模型配置、表格分块与共享 Wiki 文件复核

本批重新完整运行提交/patch-id/测试/迁移/配置台账，冻结对照 main `660219f3052ef049117d30429162e6e9a8cfc917` 和四个已固定 tag。随后按实际源码检查 7 个因 #370 变动失效的 Wiki 记录，并新增 6 项人工复核。不能将该冻结快照称为后续 main 的最新源码验收。

## 精确计数

共 1242 个非 merge 提交，59 REVIEWED、0 STALE、1183 PENDING。新增模型三项本来属于 ANCESTRY，本次才人工检查；它们不减少原 853 项队列。新增表格分块两项及 Markdown 围栏一项属于原 UNRESOLVED，故原队列从 800 降至 **797**，不是 794。祖先或 patch-id 仍只是补丁存在证据，人工状态单独计数。

新增 [#3952](https://github.com/Tencent/WeKnora/pull/3952) / `2a02807a618a18196ebc1ddbe9888fb742b24117`：MERGE（候选可复用，尚未合入）；四个最终源码/测试文件无后续变化，原 main 实际三组行为 FAIL，候选完整分块及定位器 PASS，已提交本地 [#378](https://github.com/suoak/WeKnora/pull/378)。证据 `evidence/markdown-fence-review-660219f3.json`；顶层围栏修复不等于完整 CommonMark 解析，真实文档和部署 NOT_RUN。

增量复核可使用 `python scripts/ops/audit_upstream_v091.py --semantic-only --baseline-ref 660219f3052ef049117d30429162e6e9a8cfc917` 精确复跑冻结快照。默认仍核查 origin/main；固定基线必须与台账完全一致，否则拒绝刷新，不修改远端跟踪引用来绕过检查。

## 本批新增结论

| 上游 PR / commit | 当前源码、测试与差异 | 决策及依赖/风险 |
|---|---|---|
| [#3063](https://github.com/Tencent/WeKnora/pull/3063) / `4fb0b0871957f4f19937929b437982832d304576` | `initialization.go` 已补齐存储 ExtraConfig，显式请求优先；本地 `dto/model.go` 额外保留同厂商脱敏凭据、阻止切换厂商时继承旧凭据，并处理 stored spec；最终初始化回归文件相同 | BETTER_LOCAL，保留本地 DTO 与访问控制；没有实际供应商连接验收 |
| [#3336](https://github.com/Tencent/WeKnora/pull/3336) / `c9d5987a5d7bb50b776eeff47da80199dbbd05fd` | 初始化创建模型前已有 `model.TenantID = kb.TenantID`，复用旧模型保留归属；本地保留管理员更新检查及完整新建/复用测试 | ALREADY_PRESENT，不重复开发；不能据此自动修补历史 tenant_id=0 行 |
| [#3242](https://github.com/Tencent/WeKnora/pull/3242) / `fc2c12e8ec08efc9b948438fb720db1ff88ca9ca` | `model_usage.go` 的两种 SQL 方言、KB 投影、模型删除引用检查、binding DTO、前端定位及五语言标签均已包含自动标签模型 | ALREADY_PRESENT；不等于自动标签置信度/补标签/体系推荐完成；独立问题模型 #4718 仍是另一项差距 |
| [#3969](https://github.com/Tencent/WeKnora/pull/3969) / `e915adb147d721fc265b22db24a56a535b5bcf6c` | 冻结 main 的父子块仍直接加 parent.Start，未扣除虚拟表头。实际坐标/定位用例 FAIL；[本地 #376](https://github.com/suoak/WeKnora/pull/376) 候选覆盖 legacy/adaptive/diagnostics 入口并保留原 ContextHeader | ADAPT，当前 main 缺失、候选本机通过；最终 helper 未被后续改写，token 预算与零 overlap 为独立修复链，不整体套用 |
| [#3979](https://github.com/Tencent/WeKnora/pull/3979) / `98feef38de5c39e57ef1c817e43ef6a4879f4029` | 冻结 main 仍按全部 pipe 分列；转义 pipe 触发表头丢失。#376 复用最终奇偶反斜杠判断，实际原代码 FAIL、候选 PASS | MERGE（可复用决策，不是已合入声明）；源文件在该提交后无后续实现变化；并非所有 Markdown 格式的完整保真 |

前三项 PR 号经 GitHub commit → pulls 接口核实；不能把提交正文中的关联 Issue #3057/#3333 直接当成 PR 号。工具现在将人工核实的 PR 对应关系写回生成矩阵，原始 commit 覆盖不丢失。

## 7 项共享文件失效复核

实际读取旧 reviewed_local_sha 到新基线的全部变化，而非仅替换 blob：

- #3793 → #4799：#370 已将最终 GFM 行身份保护适配到原生 UpdatePage，保持来源/版本/历史/失败预算；标记 PARTIAL。20% 摄取容忍、同身份合并及其他列值不比较仍明确存在。
- #4430 OCR、#4820 冲突重试、#4825 异常重写：共享 batch 文件只新增两处合法 retract 的单次 shrink 标记，没有改变扫描 OCR 读取、冲突错误识别或异常重写过滤；未扩大模型自动重试。
- #4797 增量反链、#4788 子目录统计：共享 Wiki 页面文件只在写入前增加表格拒写检查，原反链差集和统计查询未变。
- 进一步检查 `WikiShrinkAllowedContextKey`、context clone、精确替换工具和 SQLite/真实 PostgreSQL reducer 拒写测试：拒写不改正文/版本/来源/历史，不重放模型，不把一次写入许可传播到分离上下文。

上述复核只恢复该快照的来源证据有效性，不把 #374/#375/#376 候选功能计入 main 已实现。严格表格策略见 [52](52-strict-wiki-table-policy.md)。

## 验证性质

本地模型引用仓库测试 PASS（1.786s）、原生 DTO 测试 PASS（1.953s）、前端模型 usage 测试 8 PASS。初始化 handler 的具体源码/原有测试已检查，本机未重复已知 Windows 全服务链接失败；旧 main 对应完整 CI 凭据见 #373。

表格缺陷同一组实际测试：原 main 五项顶层 FAIL（1.706s），候选选中用例 PASS（1.693s），完整 chunker PASS（1.689s）、sourceloc PASS（1.744s）。本批没有实际模型连接、生产文档重解析、真实业务评测或部署。这些结果不能代替企业质量 A/B。

完整逐 commit 决策、最终修复链、源码 blob 与风险仍保存在 `semantic-reviews.json`、`commit-inventory.json`；脱敏验证摘要见 [证据](evidence/model-and-parser-review-660219f3.json)。
