# auth-registration

Frozen source: `bb8431d9c906371b325e2e71038877036375663b`. Source review only; no tests/server/model/deployment.

Only the following listed commits are counted. Consult coverage.json for other commits in this functional chain; they remain pending unless separately reviewed.

## 89. 5225edc0f746ae68e15dc4bd6fde9343efde1142 — ALREADY_PRESENT

feat(auth): 新增仅限邀请注册档位 (#3900)

Password registration has three modes: self_serve permits public/invited registration, invite_register only invited registration, and invite_only blocks both. Both handlers resolve the system setting per request. Frontend hides registration until valid config and applies invitation-aware canRegister.

RegisterByInvite validates active invitation, password policy, creates tenantless user then sets invited tenant, accepts token again and repairs to tenantless/delete on failure. LookupByToken checks active/expiry; existing-account acceptance remains independent. DB settings override config/legacy DISABLE_REGISTRATION mapping. OIDC first-login and system-admin creation remain independent. Membership and account changes are compensating operations, not one atomic transaction; token revocation races are mitigated by repeat lookup, not a universal transaction lock.

Final source: `internal/handler/auth.go`, `internal/handler/auth_register_by_invite.go`, `internal/application/service/tenant_invitation.go`, `internal/application/service/system_setting.go`, `internal/config/config.go`, `frontend/src/views/auth/Login.vue`, `frontend/src/views/auth/registrationPolicy.ts`, `frontend/src/api/auth/index.ts`.

Actual full diff: [89](../diffs/89-5225edc0f746ae68e15dc4bd6fde9343efde1142.diff).
