# 专项进度与交付台账

目标仍在进行中；不能将本轮确定性缺陷修复当作整个 v0.8.2～v0.9.1 合入完成。

| 交付 | 分支/commit/PR | 测试 | A/B | 部署/生产 | 状态 |
|---|---|---|---|---|---|
| 全量提交与源码差异台账 | d916ffcf6、d070415e9；[PR #328](https://github.com/suoak/WeKnora/pull/328) | 脚本已实际执行；1,242 提交 | 不适用 | 不适用 | 提交覆盖完成，853 项仍待语义复核 |
| P0 解析首批 | 65ac363f0、77c66a6de；[PR #329](https://github.com/suoak/WeKnora/pull/329) | 最新本地 197 项 Python，193 通过/4 跳过；Go chunker/docparser PASS；最新 CI 进行中 | fixture 前后；真实检索 NOT_RUN | NOT_RUN | 未合入 |
| P0 检索/维度隔离 | 0c683a41e、37b993752、a0fe32a6d、a79abfe74；[PR #330](https://github.com/suoak/WeKnora/pull/330) | 早期隔离 ParadeDB keyword/vector/Hybrid 用例 PASS，但整套因 disabled fixture 的 GORM 默认值 FAIL；已修正 fixture，最新 CI 进行中 | NOT_RUN | NOT_RUN | 未合入 |
| 指标最终修复链 | 386db9d06；[PR #331](https://github.com/suoak/WeKnora/pull/331) | 本地 PASS；CI build/vet/test、lint、postgres-proof-and-race 已通过，其余 CI 仍待完成 | 同输入确定性数值对照已记录 | NOT_RUN | 未合入 |
| 300 题自建基线 | 300 JSONL + 240 evidence passages + manifest；待独立 PR | DRAFT_REVIEW_REQUIRED；0 次真实运行 | NOT_RUN | NOT_RUN | 已编制草案，未接入引擎/未业务校核 |
| Wiki/评测中心/P1/P2 | 见 roadmap | NOT_RUN | NOT_RUN | NOT_RUN | 未完成 |

阻碍不是批准替代物：不能以本地测试代替 CI、PostgreSQL/ParadeDB 或生产验收。
已具备 GitHub repository API 管理/推送权限，无需因本机缺 gh 命令停下 PR 工作；使用已有凭据时不落盘或输出 token。
测试服务器实际连接、PR、CI、部署结果在执行后更新，失败保持原始证据。

已找到既有 `E:/AIData/Scoop/apps/gh/2.97.0/bin/gh.exe`，可用于后续 CI/PR 操作。
候选组合分支 `integration/upstream-v091-p0-candidate` 仅供隔离验证，不创建整体上游 merge PR。
新增 CI 工作流已修复 Debian 容器内 checkout safe.directory；早期失败和取消运行保留，不能算作成功。
测试服务器已连通；已授权镜像清理成功释放约 277MiB，其他历史镜像/备份仍在只读核查。
