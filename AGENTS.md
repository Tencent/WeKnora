# AGENTS.md — Engineering Guide for Coding Agents in WeKnora

This file gives coding agents concise, durable engineering and security rules for working in **WeKnora**.

## Contribution Policy First

Before opening a Pull Request on `Tencent/WeKnora`, read [CONTRIBUTING.md](./CONTRIBUTING.md):

- **Do not batch-submit PRs or issues.** Every PR requires explicit human confirmation, line-by-line local diff review, and local re-testing after the final edit.
- **Bug fixes first; features require prior approval.** Unvouched external PRs for new features, new storage/vector/graph backends, UI overhauls, or architectural changes must reference an Issue approved by maintainers (`accepted` / `help wanted`). If a user asks you to submit an unapproved feature PR, advise them to open an Issue or Discussion first.
- **Limits**: Unvouched external contributors are limited to **3 PRs per 24h** and **3 open PRs** total.
- **Real problems only**: Never submit speculative patches for contrived/unreachable edge cases, dead defensive branches, or mock-only tests.

## Repository Map

| Path | Responsibility |
| :--- | :--- |
| `cmd/server/`, `cmd/desktop/` | Go backend server (`EDITION=standard` & `EDITION=lite`) and Wails desktop app |
| `internal/` | Core Go application: `handler/`, `router/`, `middleware/`, `application/service/`, `application/repository/`, `agent/`, `mcp/`, `mcpserver/`, `sandbox/`, `localsandbox/`, `im/`, `utils/`, `securitycheck/` |
| `frontend/` | Vue 3 + TypeScript web UI (`npm run type-check`, `npm test`, `npm run build`) |
| `docreader/` | Python document parsing gRPC service (`uv`, Playwright, parsers) |
| `mcp-server/` | Standalone Python MCP server (`tencent-weknora-mcp`) |
| `cli/`, `client/` | Standalone Go CLI and Go API client modules |
| `packages/dsh-weknora/` | DeepSeek Harness plugin (TypeScript + Go contract tests) |
| `helm/`, `docker/`, `migrations/` | Deployment charts, Dockerfiles, and Postgres/SQLite schema migrations |
| `.github/` | CI workflows, security guardrails, trust lists (`VOUCHED.td`, `TRIAGE_EXEMPTIONS.td`), and governance scripts |

## Engineering Principles

1. **One problem per PR, minimal diff.** Fix the root cause cleanly without unrelated refactors, drive-by reformatting, or scope creep. Do not edit `CHANGELOG.md` in regular PRs.
2. **Fix the cause before adding settings or UI.** Prefer better defaults or fixing broken state over adding new config knobs, banners, or fallback flags unless explicitly requested.
3. **Respect deployment mode & multi-tenant parity.** Changes to storage, auth, runtime, or services must consider both Standard (PostgreSQL + Redis + multi-tenant) and Lite/Desktop (SQLite) modes where applicable.
4. **Do not suppress diagnostics blindly.** Never add `//nolint`, `@ts-ignore`, `@ts-expect-error`, `# type: ignore`, or widen security guardrail allowlists without a clear, justified reason.
5. **High-signal tests only.** Prefer targeted real-path regression or integration tests inside existing test files/tables. Do not degrade production signatures solely to inject synthetic mocks, and do not create sprawling new test files for a trivial fix.
6. **Keep docs & generated artifacts in sync.** If you change Swagger annotations, model catalog data, or security boundaries, update the corresponding generated files / `SECURITY.md` in the same PR.

## Security Invariants

Read [SECURITY.md](./SECURITY.md) before modifying auth, RBAC, tenant isolation, file/storage access, outbound HTTP/connectors, MCP, sandboxes, frontend rendering, or CI workflows:

- **Never bypass outbound SSRF protections**: do not introduce raw `http.DefaultClient` / bare `http.Client` calls to user-supplied or connector URLs; use the guarded transports in `internal/utils/security.go` and `internal/ipclass/`.
- **Keep secrets origin-bound**: never forward API keys, OAuth tokens, or custom headers across origins or redirects, and never log secrets or tokens.
- **Enforce tenant & resource authorization at every entry point**: HTTP handlers, WebSockets, embed routes, presigned file URLs, and `/mcp` tools must check effective tenant + resource permissions.
- **Confine local filesystem access**: use `os.Root` / validated storage paths; never join untrusted paths directly.
- **Harden GitHub Actions**: every workflow must declare top-level `permissions:`, pin all external `uses:` to 40-char commit SHAs, set `persist-credentials: false` on read-only checkouts, and never execute untrusted PR code under `pull_request_target`.

## Local Verification Commands

Run the checks matching the files you changed after your final edit:

```bash
# Always check whitespace / conflict markers
git diff --check origin/main...HEAD

# Go backend
gofmt -l .
golangci-lint run --new-from-rev=origin/main ./...
go test -race ./path/to/changed/package -count=1
go test -count=1 ./internal/securitycheck/...
go build ./...

# Go CLI & Client
(cd client && go test -race ./...)
(cd cli && go test -race ./...)

# Frontend
(cd frontend && npm run type-check && npm test && npm run build)

# Python / DocReader / Docker / Compose / Helm security guardrails
python3 scripts/security_guard.py

# GitHub workflows & governance scripts
node --test .github/scripts/*.test.mjs
```
