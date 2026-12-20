# Contributing to WeKnora / 参与 WeKnora 贡献

[简体中文](#参与-weknora-贡献) | [English](#contributing-to-weknora)

---

## 参与 WeKnora 贡献

感谢你对 **WeKnora** 的关注与贡献！为了保障社区维护效率与代码质量、让真正解决用户痛点的改动得到及时 Review，请所有贡献者在提交 Pull Request（PR）前仔细阅读并遵守以下规约。

### 1. PR 提交数量与频率限制

为了防止批量刷 PR 占用社区审阅资源与 CI 算力，本仓库通过 [PR Rate Limit Workflow](.github/workflows/pr-rate-limit.yml) 对外部贡献者自动执行以下限流规则：

- **24 小时提交上限**：单个贡献者在任意滚动 **24 小时内最多提交 3 个 PR**（统计包含已关闭的 PR，不支持通过关闭旧 PR 或反复重开来绕过限制）。
- **Open PR 总数上限**：单个贡献者同时处于 **Open 状态的 PR 总计不超过 20 个**。
- **维护者豁免**：仓库维护者与协作者（`OWNER` / `MEMBER` / `COLLABORATOR`）及受信任的官方自动化机器人不受上述限制。
- **超限处理**：超出上述任一上限的 PR 将被自动关闭、标记 `rate-limited` 标签并附带说明评论。请等待 24 小时窗口释放额度，或先推进、合并、关闭已有的 Open PR 后再提交。如确系误判，可在 PR 评论区说明，具备仓库权限的维护者或协作者核实后可手动重新打开。

### 2. AI Agent 与自动化提交规范（强制）

我们欢迎开发者合理借助 AI 工具提升研发效率，但**严格禁止低质量的自动化批量提交**。使用任何 Coding Agent 或 AI 辅助工具参与贡献时，必须遵守以下底线：

1. **禁止 Agent 批量提交 PR**：严禁让 AI Agent、自动化脚本或机器人扫描仓库并连续/批量创建多个 PR。
2. **每个 PR 提交前必须人工确认**：每一个 PR 在创建之前，必须由人类贡献者亲自理解全部改动并明确确认，禁止让 Agent 无人值守地直接执行 `gh pr create` 或通过 API 自动提单。
3. **提交前必须在本地自行完成一轮 Review 与复测**：提交 PR 前，请自行逐行审查完整 `git diff`，确认代码逻辑清晰、无无关改动，并在**最后一次修改后**在本地重新跑通相关的构建、Lint 与测试。
4. **禁止瞄准极端边缘、现实中不可能的 Case 提交**：PR 必须解决真实用户场景下的明确问题、可复现的 Bug 或有实际价值的改进。**禁止**为了“刷 PR”而专门构造现实中几乎不可能触发的极端边缘输入、无意义的防御性死分支、过度膨胀的代码，或纯靠失真 Mock 自证的假修复。

> 违反上述规范的批量低质 PR 或 AI 刷单 PR 将被直接关闭，屡次违规的账号可能会被限制参与本仓库交互。

### 3. 高质量 PR 准则

- **聚焦真实体验，改动最小化**：一个 PR 只解决一个明确的问题；能用简洁代码说清的方案，不堆砌复杂状态机或无关重构。
- **先沟通大改动**：涉及核心架构调整、跨模块改动或重大新特性时，建议先提交 [Issue](https://github.com/Tencent/WeKnora/issues) 讨论方案后再编码；修复已有问题请在 PR 描述中关联对应 Issue（如 `Fixes #123`）。
- **有效测试而非形式主义**：优先补充贴近真实调用链路的集成测试或定向回归测试；不要为了凑覆盖率破坏生产函数签名或编写大量脱离真实环境的内部 Mock 单测。
- **如实填写 PR 模板**：清晰说明问题根因（Why）、改动方案（What）与本地实测步骤，不留空模板，也不直接复制未经核实的 AI 总结。

### 4. 开发流程与本地验证

1. **开发与提交**
   - Fork 仓库并基于最新 `main` 分支拉取特性分支（如 `fix/xxx`、`feat/xxx`）。
   - 遵循 [Conventional Commits](https://www.conventionalcommits.org/) 规范编写提交与 PR 标题（`feat:` / `fix:` / `docs:` / `test:` / `refactor:` / `chore:`）。
   - `CHANGELOG.md` 由发版流程统一汇总，常规功能或修复 PR 无需手动修改。

2. **本地自查与复测（提交前必做）**

   在提交前，请先验证本次改动涉及的完整范围：

   ```bash
   git fetch origin main
   git diff --check origin/main...HEAD
   ```

   - **Go 后端 / CLI / Client 改动**：
     ```bash
     gofmt -l .
     golangci-lint run --new-from-rev=origin/main ./...
     go test -race ./path/to/changed/package -count=1
     go build ./...
     ```
   - **Frontend 改动（`frontend/` 目录）**：
     ```bash
     cd frontend
     npm run type-check
     npm test
     npm run build
     ```
   - **全仓维护者检查命令**：
     ```bash
     make fmt
     make lint
     make test
     ```
     > `make fmt` 会格式化整个 Go 仓库，建议仅在工作区干净时运行并检查生成的 diff。如果全仓测试因无关的基线问题或本地基础设施依赖未就绪而失败，请在 PR 描述中如实记录具体命令与报错，同时确保本次改动范围内的定向测试全部通过。

### 5. 安全漏洞报告

如发现安全漏洞，请**切勿**通过公开 Issue 或 PR 披露，请按照 [SECURITY.md](./SECURITY.md) 中的指引通过私有渠道上报。

---

## Contributing to WeKnora

Thank you for your interest in contributing to **WeKnora**! To keep reviews responsive and maintain high engineering quality for real users, please read and follow these guidelines before opening a Pull Request (PR).

### 1. PR Submission Limits

To prevent automated spam from overwhelming maintainers and wasting CI resources, this repository enforces automatic contributor limits via [PR Rate Limit Workflow](.github/workflows/pr-rate-limit.yml):

- **24-hour submission limit**: Each contributor may submit at most **3 PRs within any rolling 24-hour window** (counts all submitted PRs, including closed ones; closing earlier PRs or reopening a rate-limited PR does not bypass the limit).
- **Open PR limit**: Each contributor may have at most **20 open PRs** at any given time.
- **Maintainer exemption**: Repository maintainers and collaborators (`OWNER` / `MEMBER` / `COLLABORATOR`) as well as trusted automation bots are exempt from these limits.
- **Enforcement**: PRs exceeding either limit are automatically closed, labeled `rate-limited`, and accompanied by an explanatory comment. Please wait for your 24-hour window to reset and/or merge or close existing open PRs first. If you believe a PR was closed in error, leave a comment and a maintainer or collaborator with repo access can review and reopen it.

### 2. AI Agent & Automated Submission Policy (Mandatory)

Using AI tools to assist your development is fine, but **automated bulk submissions and unverified AI-generated PRs are strictly prohibited**. All contributors using AI coding agents must follow these rules:

1. **No batch / bulk PR submission by AI Agents**: Do not use AI agents, scripts, or bots to scan the repository and open multiple PRs in bulk.
2. **Human confirmation is required before every PR**: A human contributor must personally review, understand, and explicitly confirm every PR before it is opened. Never let an agent submit PRs unattended (e.g., via `gh pr create` or GitHub API).
3. **Local self-review and re-testing are required before submission**: Before opening a PR, review the full `git diff` yourself line by line and re-run relevant builds, linters, and tests locally **after your final edit**.
4. **No PRs targeting contrived or practically impossible edge cases**: Every PR must address a real user problem, a verified bug, or a meaningful improvement on realistic paths. **Do not** submit speculative patches, defensive dead branches, bloated code, or synthetic fixes aimed at extreme, artificial, or virtually unreachable edge cases.

> Low-effort bulk PRs or policy-violating AI submissions will be closed directly, and repeat offenders may be blocked from interacting with the repository.

### 3. Pull Request Quality Standards

- **Prioritize real-world impact and minimal diffs**: Keep each PR focused on one clear issue. Prefer concise, maintainable solutions over unnecessary abstractions or unrelated refactors.
- **Discuss large changes first**: For architectural changes, cross-module refactors, or major features, open an [Issue](https://github.com/Tencent/WeKnora/issues) first to align on the design. Reference related issues in the PR description (e.g., `Fixes #123`).
- **Meaningful verification over synthetic mocks**: Write tests that exercise real call paths (integration or targeted regression tests) rather than degrading production signatures to write excessive artificial internal mocks.
- **Complete the PR template honestly**: Clearly describe the root cause (Why), the solution (What), and how you verified it locally. Do not submit blank templates or unverified AI-generated summaries.

### 4. Development & Local Validation Workflow

1. **Branch & Commit**
   - Fork the repository and create a branch from the latest `main` (e.g., `fix/xxx`, `feat/xxx`).
   - Follow [Conventional Commits](https://www.conventionalcommits.org/) for commits and PR titles (`feat:`, `fix:`, `docs:`, `test:`, `refactor:`, `chore:`).
   - `CHANGELOG.md` is curated during releases; regular feature and bugfix PRs do not need to edit it.

2. **Local Review & Re-testing (Required Before Opening a PR)**

   Validate the changed scope after your final edit:

   ```bash
   git fetch origin main
   git diff --check origin/main...HEAD
   ```

   - **Go backend / CLI / Client changes**:
     ```bash
     gofmt -l .
     golangci-lint run --new-from-rev=origin/main ./...
     go test -race ./path/to/changed/package -count=1
     go build ./...
     ```
   - **Frontend changes (`frontend/`)**:
     ```bash
     cd frontend
     npm run type-check
     npm test
     npm run build
     ```
   - **Full repository maintainer gate**:
     ```bash
     make fmt
     make lint
     make test
     ```
     > `make fmt` formats the entire Go repository, so run it only with a clean worktree and review the resulting diff. If a full-suite check fails due to an unrelated baseline or missing local service dependency, record the exact command and failure in the PR while providing passing targeted tests for your change.

### 5. Security Vulnerabilities

Please **do not** report security vulnerabilities through public Issues or PRs. Follow the private reporting instructions in [SECURITY.md](./SECURITY.md).
