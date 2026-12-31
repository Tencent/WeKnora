<!-- Title should follow Conventional Commits, e.g. `feat: ...`, `fix: ...`, `docs: ...` -->
<!--
Before opening this PR, please read CONTRIBUTING.md:
https://github.com/Tencent/WeKnora/blob/main/CONTRIBUTING.md
- Contributor limits: max 3 PRs per 24 hours, max 20 open PRs per contributor (maintainers exempt).
- AI Agents must NOT batch-submit PRs; every PR requires human confirmation, local self-review, and re-testing.
- Do not submit PRs targeting extreme, contrived, or practically impossible edge cases.
-->

## Description
<!-- Briefly describe the purpose and changes of this PR -->

## Type of Change
<!-- Check applicable items -->
- [ ] 🐛 Bug fix
- [ ] ✨ New feature
- [ ] 💥 Breaking change
- [ ] 📚 Documentation update
- [ ] 🎨 Refactor
- [ ] ⚡ Performance improvement
- [ ] 🧪 Test
- [ ] 🔧 Configuration / Build / CI

## Related Issue
<!-- If this PR resolves an issue, use "Fixes #123" or "Closes #123" -->
Fixes #

## Testing
<!-- Describe how these changes were tested. Include reproduction or verification steps. -->
<!--
For a focused change, run checks scoped to the files/packages you changed.
See CONTRIBUTING.md (https://github.com/Tencent/WeKnora/blob/main/CONTRIBUTING.md) for validation commands.
If a full-repository check is blocked by unrelated baseline or environment failures, record the
exact command and failure here.
-->

## Checklist
- [ ] I have read [CONTRIBUTING.md](https://github.com/Tencent/WeKnora/blob/main/CONTRIBUTING.md) and confirmed this PR addresses a real-world issue (not an extreme, contrived, or practically impossible edge case)
- [ ] This PR was manually confirmed before submission (not batch-submitted by an AI agent), locally self-reviewed line by line, and re-tested after the final edit
- [ ] `git diff --check origin/main...HEAD` passes
- [ ] Changed source files are formatted
- [ ] Targeted tests for the changed packages/components pass
- [ ] Diff-scoped lint passes where applicable (for Go: `golangci-lint run --new-from-rev=origin/main ./...`)
- [ ] Full-repository checks were run, or any unrelated/environment-dependent failures are documented above
- [ ] Added/updated tests covering the change
- [ ] Updated related documentation (README, `website-docs/`, Swagger annotations, etc.)
- [ ] Breaking changes are clearly called out in the description above

## Screenshots / Recordings
<!-- Required for user-visible UI changes -->
