# 专项进度与交付台账

目标仍在进行中；不能将本轮确定性缺陷修复当作整个 v0.8.2～v0.9.1 合入完成。

| 交付 | 分支/commit/PR | 测试 | A/B | 部署/生产 | 状态 |
|---|---|---|---|---|---|
| 全量提交与源码差异台账 | integration/upstream-v091-audit；提交后填写实际 SHA/PR | 脚本已实际执行；1,242 提交 | 不适用 | 不适用 | 提交覆盖完成，功能语义复核未完成 |
| P0 解析首批 | 独立分支/PR 待提交 | XLSX 三模式、DOCX、locator 已跑；最终 receipt 待写 | 确定性 fixture 前后，真实检索 NOT_RUN | NOT_RUN | 开发验证中 |
| P0 检索失效候选 | 独立分支/PR 待提交 | service 构建/回归进行中 | NOT_RUN | NOT_RUN | 开发验证中 |
| 指标最终修复链 | 独立分支/PR 待提交 | 指标包已通过；新增 MAP 最终测试待补跑 | 待同输入前后 receipt | NOT_RUN | 开发验证中 |
| 300 题自建基线 | 用户已授权自行编制 | 未运行部分标 NOT_RUN | NOT_RUN | NOT_RUN | 待编制与运行 |
| Wiki/评测中心/P1/P2 | 见 roadmap | NOT_RUN | NOT_RUN | NOT_RUN | 未完成 |

阻碍不是批准替代物：不能以本地测试代替 CI、PostgreSQL/ParadeDB 或生产验收。
已具备 GitHub repository API 管理/推送权限，无需因本机缺 gh 命令停下 PR 工作；使用已有凭据时不落盘或输出 token。
测试服务器实际连接、PR、CI、部署结果在执行后更新，失败保持原始证据。
