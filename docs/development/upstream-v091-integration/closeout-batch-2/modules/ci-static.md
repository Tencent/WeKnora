# ci-static

Frozen source: `bb8431d9c906371b325e2e71038877036375663b`. Source review only; no tests/server/model/deployment.

Only the following listed commits are counted. Consult coverage.json for other commits in this functional chain; they remain pending unless separately reviewed.

## 88. 75d2c1b58343b2872051a24b78185298fb8b88f3 — ALREADY_PRESENT

fix(frontend): normalize style guard paths

Style guard normalizes relative Windows backslashes to forward slashes before exemption checks and reporting.

Final EXEMPT_FILES uses assets/theme/theme.css and countMatches uses the normalized path. This makes the existing scanner portable; it neither broadens exemptions nor proves visual style quality. Static test was not executed.

Final source: `frontend/src/assets/theme/styleGuard.test.mjs`.

Actual full diff: [88](../diffs/88-75d2c1b58343b2872051a24b78185298fb8b88f3.diff).

## 90. 4746d97d8410d204c7b635a75759016a1581891e — ALREADY_PRESENT

fix(ci): pin DocReader tests to Ubuntu 24.04 (#5536)

DocReader verify job explicitly uses ubuntu-24.04, replacing ubuntu-latest.

Read final workflow: Python version/uv locked sync, native fixtures, Playwright dependencies, Python suite and Go client tests remain in the job. Pinned image selection is present; no CI result or package-install success is inferred and no server was started.

Final source: `.github/workflows/docreader.yml`.

Actual full diff: [90](../diffs/90-4746d97d8410d204c7b635a75759016a1581891e.diff).
