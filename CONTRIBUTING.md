# Contributing to WeKnora / 参与 WeKnora 贡献

[简体中文](#参与-weknora-贡献) | [English](#contributing-to-weknora)

> **For Coding Agents / 致 AI 编程智能体**：在编写代码或提交 PR 前，请同时阅读 [AGENTS.md](./AGENTS.md) 与 [SECURITY.md](./SECURITY.md)。

---

## 参与 WeKnora 贡献

感谢你对 **WeKnora** 的关注与贡献！当前社区最大的瓶颈是 **Maintainer 的 Review 容量**而非代码产出量。为了保障审阅效率、代码质量与产品演进一致性，让真正解决用户痛点的改动得到及时合入，请所有贡献者在提交 Pull Request（PR）或 Issue 前仔细阅读并遵守以下规约。

> 以下规则适用于所有非核心维护者的 PR（**包括 Draft PR**，草稿状态不享有豁免或宽限）。满足全部规则并不代表自动承诺合并。

<a id="prior-approval"></a>

### 1. 贡献范围与准入规则

- **Bug 修复优先**：外部贡献者默认仅欢迎**真实、可复现的 Bug 修复**（崩溃、回归、真实性能瓶颈、安全修复）与清晰的文档纠错。将“产品行为变更”包装成 `fix:` 仍视为新特性。
- **新特性必须先获批准（Prior Approval）**：涉及新功能、新存储/向量/图数据库后端、UI 大改、新认证/接入方式、新平台适配或跨模块架构调整时，**必须先提交 [Issue](https://github.com/Tencent/WeKnora/issues) 或 [Discussions](https://github.com/Tencent/WeKnora/discussions) 讨论，获得维护者明确批准并标记 `accepted` / `help wanted` 后再提交 PR**，并在 PR 中关联该 Issue。未经讨论直接提交的大型 Feature PR 将进入关闭流程。
- **一个 PR 只解决一个问题**：包含该问题所需的完整改动与必要测试，不夹带无关格式化、重构或第二个不相关修复。
- **最高效的社区协助**：帮我们识别重复 Issue/PR、验证旧 Issue 在最新版本是否已修复、或在已有 PR 下补充实测反馈，往往比新开一个重复 PR 更有价值。

<a id="vouched-features"></a>

### 2. 信任分级（Vouch）与 PR 限流策略

本仓库通过 [.github/VOUCHED.td](.github/VOUCHED.td)、[.github/TRIAGE_EXEMPTIONS.td](.github/TRIAGE_EXEMPTIONS.td) 与自动化工作流（[PR Rate Limit](.github/workflows/pr-rate-limit.yml)、[PR Vouch](.github/workflows/pr-vouch.yml)、[Issue Vouch](.github/workflows/issue-vouch.yml)）执行分层治理：

- **未背书外部贡献者（`vouch:unvouched`）**：
  - **24 小时提交上限**：任意滚动 **24 小时内最多提交 3 个 PR**（统计包含已关闭 PR，关闭旧 PR 或重开无法绕过）。
  - **Open PR 总数上限**：同时处于 **Open 状态的 PR 最多 3 个**，第 4 个 PR 将自动关闭。
  - **准入范围**：仅限 Bug 修复或已获维护者 `accepted` 批准的 Issue。
- **受信任外部贡献者（`vouch:trusted`，由维护者加入 `.github/VOUCHED.td`）**：
  - 豁免上述 3 PR 限流与 7 天冲突自动关闭规则。
  - 允许在无需预先审批的情况下提交**小型、聚焦的 Feature PR**（仍不包含架构大改、新后端或 UI 重构）。
- **维护者豁免**：仓库 `OWNER` / `MEMBER` / `COLLABORATOR`、[.github/TRIAGE_EXEMPTIONS.td](.github/TRIAGE_EXEMPTIONS.td) 成员及受信任官方机器人不受限制。

<a id="conflict-window"></a>

### 3. 冲突清理与生命周期窗口

- **合并冲突窗口（`needs-rebase`）**：由 [PR Cleanup Sweep](.github/workflows/pr-cleanup.yml) 每日巡检。未背书 PR 与目标分支冲突时将打上 `needs-rebase` 并提醒；如在 **7 天**内无任何新活动且仍处于冲突状态，将自动关闭。解决冲突后标签自动移除。
- **Issue 补充信息窗口（`needs-more-info`）**：由 [Stale Needs-More-Info](.github/workflows/stale-needs-more-info.yml) 执行。维护者要求补充信息并打上 `needs-more-info` 后，若 **7 天**内无回复，Issue 将自动关闭（回复后自动移除标签，可随时留言重开）。

<a id="closure-and-reconsideration"></a>

### 4. 关闭缓冲期与重新审阅

- **72 小时缓冲窗（`triage:closing`）**：分诊发现 PR 不符合本指南（如未经批准的 Feature、缺少实测证据、范围混杂等）时，会贴出具体违反条款与整改方式，并标记 `triage:closing`。若 **72 小时**内无新回复或新提交，PR 将自动关闭；期间任何回复或新 push 都会自动移除该标签并重新进入分诊。
- **被关闭后的申诉**：请按提示完成整改后在原 PR 评论说明（或提交新的聚焦 PR 并关联旧 PR）；确系误判时，维护者核实后可手动重开或添加 `triage:keep-open`。

### 5. AI Agent 与自动化提交规范（强制）

我们欢迎开发者合理借助 AI 工具提升研发效率，但**严格禁止低质量的自动化批量提交**。使用任何 Coding Agent 或 AI 辅助工具参与贡献时，必须遵守以下底线：

1. **禁止 Agent 批量提交 PR 或 Issue**：严禁让 AI Agent、自动化脚本或机器人扫描仓库并连续/批量创建多个 PR 或 Issue。
2. **每个 PR 提交前必须人工确认**：每一个 PR 在创建之前，必须由人类贡献者亲自理解全部改动并明确确认，禁止让 Agent 无人值守地直接执行 `gh pr create` 或通过 API 自动提单。
3. **提交前必须在本地自行完成一轮 Review 与复测**：提交 PR 前，请自行逐行审查完整 `git diff`，确认代码逻辑清晰、无无关改动，并在**最后一次修改后**在本地重新跑通相关的构建、Lint 与测试。
4. **禁止瞄准极端边缘、现实中不可能的 Case 提交**：PR 必须解决真实用户场景下的明确问题、可复现的 Bug 或有实际价值的改进。**禁止**为了“刷 PR”而专门构造现实中几乎不可能触发的极端边缘输入、无意义的防御性死分支、过度膨胀的代码，或纯靠失真 Mock 自证的假修复。
5. **实证优先（"Tests pass" 不算证据）**：在 PR 描述中清晰说明复现步骤、实测命令与实际观察结果；涉及 UI 改动必须附上改动前后的截图或短视频（直接上传到 PR 描述，不要提交进仓库）；如使用 AI 辅助，请在 PR 描述末尾注明工具与模型。

<a id="bans"></a>

### 6. 违规封禁机制（Bans）

以下行为将导致账号被记录至 [.github/VOUCHED.td](.github/VOUCHED.td) 黑名单（`-github:<username>`），其后续新开的任何 Issue 与 PR 均会被自动化工作流直接关闭：

- 使用自动化脚本或 AI Agent 批量刷 PR / 刷 Issue；
- 反复恶意绕过限流（如开小号绕过配额、反复刷屏催促维护者、对合理关单进行骚扰争执）。

### 7. 高质量 PR 准则与本地验证

- **聚焦真实体验，改动最小化**：能用简洁代码说清的方案，不堆砌复杂状态机或无关重构；不无故引入 `//nolint` / `@ts-ignore` 等静态检查抑制注释。
- **有效测试而非形式主义**：优先补充贴近真实调用链路的集成测试或定向回归测试；不要为了凑覆盖率破坏生产函数签名、堆砌冗余单测文件或编写脱离真实环境的内部 Mock 单测。
- **分支与提交规范**：基于最新 `main` 拉取特性分支，遵循 [Conventional Commits](https://www.conventionalcommits.org/)（`fix:` / `feat:` / `docs:` / `test:` / `refactor:` / `chore:`）；无需手动修改 `CHANGELOG.md`。

**提交前必做的本地自查与复测：**

```bash
git fetch origin main
git diff --check origin/main...HEAD
```

- **Go 后端 / CLI / Client 改动**：
  ```bash
  gofmt -l .
  golangci-lint run --new-from-rev=origin/main ./...
  go test -race ./path/to/changed/package -count=1
  go test -count=1 ./internal/securitycheck/...
  go build ./...
  ```
- **Frontend 改动（`frontend/` 目录）**：
  ```bash
  cd frontend
  npm run type-check
  npm test
  npm run build
  ```
- **Python / DocReader / Docker / Helm / `.github/` 改动**：
  ```bash
  python3 scripts/security_guard.py
  node --test .github/scripts/*.test.mjs
  ```

### 8. 安全漏洞报告

如发现安全漏洞，请**切勿**通过公开 Issue 或 PR 披露，请先阅读 [SECURITY.md](./SECURITY.md) 中的威胁模型与真/假漏洞判定边界，并按指引通过私有渠道上报。

---

## Contributing to WeKnora

Thank you for your interest in contributing to **WeKnora**! Our primary bottleneck is **maintainer review capacity**, not code volume. To keep reviews responsive and protect engineering quality, please read and follow these rules before opening a Pull Request (PR) or Issue.

> These rules apply to every PR from outside the core team, **including Draft PRs**. Following the rules makes a PR eligible for review but does not guarantee a merge.

### 1. Contribution Scope & Prior Approval

- **Bug fixes first**: Unvouched external contributions should focus on **real, reproducible bug fixes** (crashes, regressions, verified performance issues, security fixes) and clear documentation corrections. Behavior changes disguised as `fix:` are still treated as features.
- **Features require prior approval**: New features, new storage/vector/graph backends, UI overhauls, new auth systems, new platforms, or cross-module architectural changes **must first be discussed in an [Issue](https://github.com/Tencent/WeKnora/issues) or [Discussion](https://github.com/Tencent/WeKnora/discussions) and approved with the `accepted` or `help wanted` label** before opening a PR. Link the approved issue in your PR. Unsolicited feature PRs will be closed.
- **One problem per PR**: Include all necessary code, tests, and docs for one focused problem; do not mix unrelated cleanups, refactors, or secondary fixes.
- **High-impact ways to help**: Flagging duplicate issues/PRs, confirming whether an open issue is already fixed on `main`, and testing existing open PRs with real observations are often more valuable than opening another PR.

### 2. Trust Tiers (Vouch) & PR Limits

WeKnora enforces tiered contribution governance via [.github/VOUCHED.td](.github/VOUCHED.td), [.github/TRIAGE_EXEMPTIONS.td](.github/TRIAGE_EXEMPTIONS.td), [PR Rate Limit](.github/workflows/pr-rate-limit.yml), [PR Vouch](.github/workflows/pr-vouch.yml), and [Issue Vouch](.github/workflows/issue-vouch.yml):

- **Unvouched external contributors (`vouch:unvouched`)**:
  - **24-hour submission limit**: Max **3 PRs in any rolling 24-hour window** (counts all submitted PRs including closed ones; closing or reopening does not bypass the cap).
  - **Open PR limit**: Max **3 open PRs** at any time; a 4th open PR is closed automatically.
  - **Scope**: Bug fixes or maintainer-approved (`accepted`) issues only.
- **Vouched contributors (`vouch:trusted` in `.github/VOUCHED.td`)**:
  - Exempt from the 3-PR rate/open limits and the 7-day conflict auto-close window.
  - May open small, focused feature PRs without prior issue approval (major overhauls, new backends, and new platforms still require discussion).
- **Maintainer exemptions**: Repository `OWNER` / `MEMBER` / `COLLABORATOR`, logins in [.github/TRIAGE_EXEMPTIONS.td](.github/TRIAGE_EXEMPTIONS.td), and trusted automation bots are exempt.

### 3. Conflict & Stale Lifecycle Windows

- **Merge conflict window (`needs-rebase`)**: Enforced daily by [PR Cleanup Sweep](.github/workflows/pr-cleanup.yml). Unvouched PRs conflicting with the base branch receive `needs-rebase` and a comment; if still conflicting after **7 days** with no activity, they are closed automatically.
- **Needs-more-info issues (`needs-more-info`)**: Enforced by [Stale Needs-More-Info](.github/workflows/stale-needs-more-info.yml). Issues labeled `needs-more-info` close as `not_planned` after **7 days** with no reply; replying removes the label.

### 4. Closure Grace Window & Reconsideration

- **72-hour grace window (`triage:closing`)**: When triage identifies a policy violation, a notice naming the rule and remedy is posted and `triage:closing` is applied. If there is no activity within **72 hours**, the PR closes automatically; any reply or push clears the label and returns the PR to triage.
- **After closure**: Fix the issue and comment on the closed PR, or open a focused replacement PR linking the original one. Maintainers may reopen or add `triage:keep-open` to grant an override.

### 5. AI Agent & Automated Submission Policy (Mandatory)

Using AI tools to assist your development is fine, but **automated bulk submissions and unverified AI-generated PRs are strictly prohibited**:

1. **No bulk PR or Issue submissions by AI agents, scripts, or bots**.
2. **Human confirmation before every PR**: A human contributor must personally review, understand, and confirm every PR before creation (never unattended `gh pr create` or API submissions).
3. **Local self-review and re-testing required**: Review the full `git diff` line by line and re-run targeted builds, linters, and tests locally **after your final edit**.
4. **No contrived or virtually unreachable edge-case PRs**: Do not submit speculative defensive dead branches, bloated code, or synthetic mock-only fixes for artificial edge cases.
5. **Real verification evidence ("Tests pass" is not enough)**: Explain how you reproduced and verified the change and what you observed. UI changes require before/after screenshots or a short recording uploaded to the PR (never committed to git). If an AI agent assisted, state the tool and model at the end of the PR description.

### 6. Bans

Accounts that spam the repository with automated PRs/issues, evade limits with alternate accounts, or harass maintainers over closures will be denounced (`-github:<username>`) in [.github/VOUCHED.td](.github/VOUCHED.td). Any subsequent issue or PR opened by a denounced account is closed automatically.

### 7. Local Validation Commands

Run validation scoped to the components you changed after your final edit:

```bash
git fetch origin main
git diff --check origin/main...HEAD
```

- **Go backend / CLI / Client**:
  ```bash
  gofmt -l .
  golangci-lint run --new-from-rev=origin/main ./...
  go test -race ./path/to/changed/package -count=1
  go test -count=1 ./internal/securitycheck/...
  go build ./...
  ```
- **Frontend (`frontend/`)**:
  ```bash
  cd frontend
  npm run type-check
  npm test
  npm run build
  ```
- **Python / DocReader / Docker / Helm / `.github/`**:
  ```bash
  python3 scripts/security_guard.py
  node --test .github/scripts/*.test.mjs
  ```

### 8. Security Vulnerabilities

Please **do not** report security vulnerabilities through public Issues or PRs. Review the threat model and reporting guidelines in [SECURITY.md](./SECURITY.md) first and use private reporting channels.
