# 神兵规则：无包试点复跑

操作员工具，仅面向隔离 WeKnora 实例和专用测试库。每个状态文件对应一个逻辑策划文档，不需要包号或四源清单；旧状态不迁移。`sync` 从已同步到本地的 GitLab 仓读取固定提交；`upload` 读取 UTF-8 Markdown。两者共用 WeKnora 手工文档入库接口，尚未接在线 GitLab 调度或网页手传。候选隔离只对本工具的 `query` 有效，不能用试点库普通搜索代替。其余三源的独立更新和联合取证还不在这段实现中。

准备 A（Git 原件）、改名但字节相同的 A，以及改动一条规则的 B。登记 QA 问题及预期片段，准备 `source.json`：

```json
{
  "logical_document": "神兵规则", "project": "策划仓", "path": "doc/rule.md",
  "clause": "条件71", "location": "原文章节"
}
```

用操作员私有的状态目录。两路各用空状态文件与空隔离库，保持权限、模型和切块配置相同，并控制模型缓存的起始状态。`PROFILE` 记录实际处理配置；`WEKNORA_API_KEY` 或 `WEKNORA_TOKEN` 从环境注入。

```sh
pilot() { python3 scripts/iteration_pilot.py --state "$STATE" --base-url "$URL" --kb-id "$KB" --index-profile "$PROFILE" --mode "$MODE" "$@"; }
pilot init source.json
pilot sync "$PLANNING_REPO" "$COMMIT"    # 完整 SHA；记录输出 ref 为 A
pilot confirm "$A" "$QUESTION" --expect "$ORIGINAL_QUOTE"  # 可查后执行
pilot upload renamed.md                  # 记录输出 ref 为 D
pilot query "$QUESTION" --candidate "$D" # 对照路径中 D 独立处理，须查回同样的原文
pilot upload revised.md                  # 记录输出 ref 为 B
pilot query "$QUESTION"                  # 默认只查 A
pilot query "$QUESTION" --candidate "$B" # 可查后验证修订；不会替换 A
pilot status
```

分别将 `MODE` 设为 `full` 和 `incremental` 跑同一序列。`full` 对每次投递新建文档并提交处理，不是重建整库或对比两个游戏版本。`incremental` 对同一来源和 profile 的相同字节复用文档。若候选失败，用 `pilot retry "$B"` 后复查 A；重试故障演练与正常成本对照分开计数。脚本返回接收至成功读回的 `receipt_to_readback_ms`，含轮询或操作者等待；做性能对照用相同频率探测，不能将手工间隔算作处理时间差。解析次数与模型用量从隔离实例的处理记录和模型遥测独立核对，按投递归因；查询侧用量与入库侧拆开。

## 本轮验收证据

`PYTHONDONTWRITEBYTECODE=1 pytest -q -p no:cacheprovider scripts/test_iteration_*.py`：34 项通过。原件来自固定的神兵 Git 样本，HTTP 服务为 Mock；它能证明接线与提交行为，不能证明实际解析、向量化用量或生产耗时。

| 输入或检查 | 全量提交（Mock） | 增量提交（Mock） | 真实解析次数 / 模型用量 / 可查询耗时 |
|---|---:|---:|---|
| 原件 A：按预期片段查回并确认 | 1 | 1 | 未测 |
| 改名重传 A：查回相同原文 | 1 | 0 | 未测 |
| 修订 B：显式预览，默认仍返回 A | 1 | 1 | 未测 |
| 正常三步合计（不含故障演练） | 3 | 2 | 未测 |

目前可判定：原件能在受控接口中读回；原样重传少提交一次处理；两路对修订 B 都提交一次，因此此实现没有证明修订本身少算。真实环境填齐实测列后才可报告本样本的小改成本差，不能外推全项目。

本地状态锁仅约束同一状态文件，不是全局跨进程/机器分布式去重。远端已创建草稿但响应丢失时，可能留下孤立草稿，先在隔离库核对再重试。
