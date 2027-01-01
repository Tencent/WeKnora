# Security Policy & Threat Model

## Reporting a Vulnerability

The WeKnora team takes security vulnerabilities seriously and appreciates responsible disclosure.

⚠️ **Please do NOT report security vulnerabilities through public GitHub issues or pull requests.**

### Preferred reporting method

Report vulnerabilities privately using GitHub Security Advisories:

1. Go to the **Security** tab of `Tencent/WeKnora`
2. Click **"Report a vulnerability"**
3. Fill in the details and submit the report

If you cannot use GitHub Security Advisories, contact the repository owners through private channels without publishing exploit details.

### What to include

- A clear description of the vulnerability and **which trust boundary below it crosses**
- Preconditions (actor role, deployment mode, required configuration)
- Minimal proof-of-concept or failing test reproducing the issue on current `main`
- Affected version(s) / commit SHA and concrete security impact

### Response timeline

- Acknowledge receipt within **48 hours**
- Provide status updates during investigation and coordinate disclosure before any public advisory

---

## Threat Model (for Security Auditors, Agents, and Maintainers)

The remainder of this document defines WeKnora's security model, which trust boundaries a real vulnerability crosses, and which behaviors are intentional. Please read this before filing a security report or triaging one.

### Deployment Modes

1. **Standard / Multi-Tenant Server Mode** (`cmd/server` with PostgreSQL/Redis): serves multiple isolated tenants, users, roles (RBAC), API keys, embed widgets, IM integrations, and MCP endpoints. Tenant isolation, RBAC enforcement, SSRF protection, and credential scoping are strict security boundaries.
2. **Lite / Desktop Local Mode** (`EDITION=lite` / `cmd/desktop` with SQLite): runs locally as a single-user application on the user's own machine. Local OS-user capabilities configured by the machine owner are intentional; network-exposed endpoints, XSS/webview isolation, and cross-origin boundaries remain in scope.

### Principals & Trust Boundaries

| Principal | How it enters | Intended authority |
| :--- | :--- | :--- |
| Unauthenticated network caller | Public HTTP/WS routes | Public health/auth/login/embed-bootstrap endpoints only (audited by pre-auth route guards). Never tenant data, files, or admin APIs. |
| Authenticated tenant user | JWT / session / refresh token | Resources within their own tenant and RBAC role ceiling, respecting KB/agent/resource share grants. Revoked or refreshed tokens must not remain valid. |
| Tenant / Platform API Key | `X-API-Key` / Bearer header | Scoped strictly to its bound tenant/resource grant and API key gate rules. Must never escalate to another tenant or bypass RBAC/resource checks. |
| Embed visitor | Scoped embed token + origin policy | Public chat/embed widget actions strictly within the configured embed agent, allowed origins (`internal/embedpolicy`), and visitor isolation boundary. |
| Built-in `/mcp` & Python `mcp-server` client | Authenticated MCP endpoint / API key | Only declared MCP tools within the caller's tenant and KB scope (`internal/mcpserver/scope.go`). Resource IDs and wiki/file paths must be validated and encoded. |
| Agent / Sandbox / LocalSandbox | Tool execution during chat/agent runs | Constrained to the active tenant's authorized tools, sandbox container/process limits, and workspace path confinement (`os.Root` / path validation). |
| DocReader & Document Parsers | Internal gRPC (`GRPC_AUTH_TOKEN`) + untrusted uploaded files/URLs | Parses untrusted user documents/web pages. Must not allow path traversal, arbitrary local file read, SSRF to private networks, or unauthenticated gRPC access. |
| External Connectors / RSS / Webhooks / IM Bots | Outbound HTTP fetchers & inbound IM callbacks | Inbound webhooks must verify signatures/secrets; outbound requests must validate resolved IPs and pin connections against SSRF/DNS rebinding; secrets must stay bound to their configured origins. |
| Instance Administrator | Server `.env`, `config/`, DB, Helm/Docker | Trusted operator of the deployment. Choosing model endpoints, storage allowlists, or `AllowPrivateEndpoints` is an operator decision. |
| Untrusted document / Markdown / preview content | Rendered in web UI / desktop webview | Untrusted data. Must never execute scripts in the app origin, bypass iframe sandboxing, or leak session credentials. |

### What Counts as a Real Vulnerability

A real finding crosses at least one of these boundaries:

1. **Authentication bypass or session/revocation failure**: Accessing a protected route without valid credentials, bypassing pre-auth route rules, or reusing a revoked/rotated refresh token or expired grant.
2. **Cross-tenant or resource isolation break**: Reading, modifying, transferring, or searching another tenant's knowledge bases, documents, chunks, graphs, files, presigned URLs, chat sessions, or shared agents.
3. **RBAC / scope / embed escalation**: A lower-privileged user, API key, embed visitor, or MCP client invoking an operation or accessing a resource outside its effective scope.
4. **Outbound SSRF, DNS rebinding, or redirect bypass**: Reaching private/loopback/link-local/cloud-metadata IP ranges from web fetchers, connectors, RSS, DocReader, or Weaviate/parser probes when private endpoints are not explicitly allowed by the administrator.
5. **Credential exposure or origin-bound secret redirection**: Leaking API keys, JWT secrets, OAuth/parser tokens, or RSS auth headers into logs, errors, responses, or forwarding them to a different origin/host on redirect or misconfiguration.
6. **Filesystem / storage / sandbox escape**: Path traversal escaping local storage roots (`os.Root`), MCP/wiki path injection, or container/sandbox escape breaking configured workspace or host isolation.
7. **Client-side code execution (XSS / iframe sandbox escape)**: Untrusted document content, citations, Markdown, or HTML previews running JavaScript in the WeKnora origin or escaping iframe/Nginx security headers.
8. **Inbound IM / webhook spoofing**: Forging WeCom/Feishu/DingTalk/webhook callbacks without passing required signature or token verification.
9. **CI / supply-chain boundary violation**: Untrusted fork PRs executing code with write tokens or deployment secrets, unpinned mutable third-party Actions in privileged workflows, or bypassing `pull_request_target` isolation.

### Intended Behavior — Not Vulnerabilities

Reports describing only the following are **not** security vulnerabilities (though they may occasionally be ordinary bugs):

- **Administrator-configured endpoints, binaries, or secrets**: An operator with server config, environment variable, or admin console access intentionally configuring a custom LLM/Weaviate/DocReader/webhook endpoint, storage allowlist, or `AllowPrivateEndpoints=true`.
- **Single-user Lite / Desktop local privileges**: Actions a local OS user can already perform directly on their own machine in `EDITION=lite` or desktop mode, unless a remote/untrusted input escalates beyond local user intent (e.g., XSS or SSRF from untrusted content).
- **Authorized access within the caller's own tenant/role**: A tenant admin or authorized user reading or deleting their own tenant's documents, files, or settings via documented APIs.
- **Prompt injection staying within the agent's already-granted ceiling**: Model outputs or tool calls that stay strictly within the active user's tenant, KB scope, and allowed tool permissions are a model-safety limitation unless they bypass a WeKnora access/scope/sandbox check.
- **Missing security headers or TLS when deployed behind HTTP on a private LAN**: Operators are responsible for TLS termination and reverse-proxy hardening in production; report only misconfigurations shipped in WeKnora's own Nginx/Helm/Docker configs.
- **Theoretical DoS requiring already-authenticated heavy queries or missing upstream rate limits**: Unless an unauthenticated route triggers unbounded memory/CPU amplification or bypasses explicit auth rate limits.
- **Issues already fixed on `main` or speculative static-analysis alerts without a reachable call path**.

### Where Security Enforcement & Guardrails Live

- **Auth, RBAC, API keys, embed & MCP auth**: `internal/middleware/auth.go`, `internal/middleware/rbac.go`, `internal/middleware/api_key_gate.go`, `internal/middleware/kb_access.go`, `internal/middleware/embed_auth.go`, `internal/middleware/mcp_endpoint_auth.go`, `internal/middleware/auth_public_ratelimit.go`
- **Outbound SSRF & origin-bound credentials**: `internal/utils/security.go`, `internal/ipclass/ipclass.go`, `internal/infrastructure/web_fetch/fetcher.go`
- **Storage, file access & presigned URLs**: `internal/application/access/files.go`, `internal/storageallowlist/allowlist.go`, `internal/storageurl/`
- **Embed origin policy**: `internal/embedpolicy/origin.go`
- **MCP server scoping & path validation**: `internal/mcpserver/scope.go`, `internal/mcpserver/resource_urls.go`, `mcp-server/weknora_mcp_server.py`
- **Sandbox & local sandbox isolation**: `internal/sandbox/`, `internal/localsandbox/`
- **Automated CI security guardrails** (run on every PR via `.github/workflows/security.yml`):
  - Go security invariants: `internal/securitycheck/` (`auth_boundary_guard_test.go`, `credential_redirection_guard_test.go`, `outbound_ssrf_guard_test.go`)
  - Python / DocReader / Docker / Compose / Helm guardrails: `scripts/security_guard.py`
  - Frontend XSS / iframe / Nginx guardrails: `frontend/src/security/securityGuard.test.ts`
  - GitHub Actions workflow supply-chain guardrails: `.github/scripts/workflow-security.test.mjs`

### How to Audit and Triage Security Reports

1. **Verify the precondition and actor first**: State what credential or role the attacker must already hold. If no trust boundary above is crossed, close as out-of-scope or reclassify as a regular bug.
2. **Check `main` before reporting or triaging**: Security fixes land continuously; verify against current `HEAD`.
3. **Trace callers and guards end-to-end**: Middleware, origin checks, allowlists, or `os.Root` confinement often prevent a sink from being reachable as claimed.
4. **Prove findings with a minimal failing test**: Prefer a focused unit/integration test under the lowest affected package or `internal/securitycheck/`.
5. **Treat PoC attachments as untrusted**: Inspect scripts/documents in an isolated directory before running anything, and keep exploit details out of public PRs/commit messages until a fix is ready.
6. **Keep guardrails ratcheted**: When fixing a confirmed vulnerability or changing a trust boundary, update this file and add/extend the corresponding automated guardrail test in the same PR.
