<!-- Title should follow Conventional Commits, e.g. `fix(chat): ...`, `feat(mcp): ...`, `docs: ...` -->
<!--
Read CONTRIBUTING.md and AGENTS.md before opening a PR:
https://github.com/Tencent/WeKnora/blob/main/CONTRIBUTING.md
- Unvouched contributor limits: max 3 PRs per 24 hours, max 3 open PRs total (Draft PRs included).
- Bug fixes first: new features, new backends, UI overhauls, or architecture changes require an Issue approved with `accepted` / `help wanted` first.
- One problem per PR. AI Agents must NOT batch-submit PRs; every PR requires human confirmation, local self-review, and re-testing.
- "Tests pass" alone is NOT verification evidence. Do not submit PRs targeting contrived or virtually unreachable edge cases.
-->

## Problem
<!-- Explain the root cause or user-visible bug in 1-3 sentences. Include reproduction steps and affected deployment mode (Standard / Lite / Desktop) where relevant. -->

## Change
<!-- Explain how this PR solves the problem and why the diff is minimal. Split unrelated cleanups or secondary fixes into separate PRs. -->

## Type of Change
<!-- Check applicable items -->
- [ ] 🐛 Bug fix
- [ ] ✨ New feature (requires linked `accepted` / `help wanted` Issue for unvouched contributors)
- [ ] 🔒 Security fix (do NOT disclose unpatched exploit details publicly; see SECURITY.md)
- [ ] 💥 Breaking change
- [ ] 📚 Documentation update
- [ ] 🎨 Refactor
- [ ] ⚡ Performance improvement
- [ ] 🧪 Test
- [ ] 🔧 Configuration / Build / CI

## Related Issue
<!-- Required for new features (`accepted` / `help wanted`) and larger bug fixes. Use "Fixes #123" or "Closes #123". -->
Fixes #

## Verification
<!-- Describe the focused tests or manual checks you ran AFTER your final edit and the concrete results you observed.
"Tests pass" alone is insufficient. If a full-repository check fails due to an unrelated baseline or local service dependency,
record the exact command and failure here. -->

## Checklist
- [ ] I have read [CONTRIBUTING.md](https://github.com/Tencent/WeKnora/blob/main/CONTRIBUTING.md) and [AGENTS.md](https://github.com/Tencent/WeKnora/blob/main/AGENTS.md), and confirmed this PR solves a real-world problem (not a contrived or virtually unreachable edge case)
- [ ] If this is a feature or architectural change from an unvouched contributor, it links a maintainer-approved (`accepted` / `help wanted`) Issue
- [ ] This PR was manually confirmed before submission (not batch-submitted by an AI agent), locally self-reviewed line by line, and re-tested after the final edit
- [ ] `git diff --check origin/main...HEAD` passes
- [ ] Changed source files are formatted (`gofmt` / frontend linter)
- [ ] Targeted tests and applicable security guardrails (`./internal/securitycheck/...`, `scripts/security_guard.py`, `.github/scripts/*.test.mjs`) pass
- [ ] Diff-scoped lint passes where applicable (`golangci-lint run --new-from-rev=origin/main ./...`)
- [ ] Updated related documentation (README, `website-docs/`, Swagger annotations, `SECURITY.md`) if applicable
- [ ] Breaking changes or default behavior changes are clearly called out above

## Screenshots / Recordings
<!-- Required for user-visible UI changes (before and after). Upload directly to the PR; do not commit assets to git. -->

<!-- Optional: If an AI coding agent assisted with this PR, note the tool and model here (e.g., "Assisted by Claude Code / Cursor"). -->
