# Shared KB chat models: owner scope without caller impersonation

## Upstream source and local adaptation

Upstream #4557 (`4af13fadc1eff3d3adf08531c4c1ad3635134dc3`) carries the selected
KB model's execution tenant through QA, AgentQA, query understanding, completion
and fallback. Its implementation, native tests and final ownership-related paths
through v0.9.1 were inspected. Local main still resolves shared private chat
models in the caller's tenant; middleware TenantInfo can also supply another
tenant's signed-provider credentials after an execution-tenant switch.

The candidate reuses the native selector, KB read permissions, model repository,
ChatManage and model factories. It does not add another model catalog or change
the public API/MCP tool protocol:

- Authorize a KB for the original caller before looking up its private model.
  Trusted KB grants still reapply current Personal/API-key scope.
- Carry a server-only `ChatModelTenantID`, retain it through parallel clones and
  scope only model initialization/metadata. JSON cannot set or expose that owner.
  Retrieval, message/session tenancy, caller identity and source grants stay in
  their existing scope.
- Preserve local explicit request/configured-agent precedence, shared-agent
  read-only overrides, unavailable configured-model errors and enterprise default
  inheritance for unconfigured agents. Upstream's stricter agent setup policy is
  not substituted. Existing ID-only helper signatures remain compatible wrappers.
- Independent query-understanding/VLM overrides stay in their request scope;
  failure falls back to the selected KB owner's model, including equal model IDs
  that refer to different lookup scopes.
- Cached tenant credentials are used only when their ID matches the execution
  tenant. Otherwise load exactly that owner; missing or mismatched identities
  cannot borrow cached credentials. Original TenantInfo is not rewritten.

Physical usage/fingerprint recording, unknown-outcome protection, source-input
guards, streaming withdrawal checks, model governor and Wiki source proofs remain
the existing factory wrappers. No physical model retry, queue reset, provider
switch, embedding rebuild or permission grant is introduced.

## Reviewable validation

Local types and actual query-understanding/common-plugin tests: three top-level
groups x3 race PASS, covering owner-preserving clones, caller identity, JSON
injection refusal, independent rewrite/vision models and their fallback scopes.
Local full service/type/plugin `go vet` including test type checking PASS. An
initial unused import after moving the selector was corrected before publication;
it is not a runtime baseline failure.

Full local service runtime remains NOT_RUN because of the existing Windows native
test linker dependency. The dedicated cloud workflow must demonstrate actual
failures on accepted 358fd1cc with the same native public KnowledgeQA stream test
and credential scope test, plus a successful caller-override positive control.
The candidate suite uses the real streaming plugin, existing source-input guards
and actual SQLite/PostgreSQL model/KB repositories. Its SQL test keeps private
models inaccessible to caller-scope lookup, proves remote-model selection through
the owner scope, and rejects an otherwise trusted KB grant outside key scope.
PostgreSQL parent tests must pass three times and cannot be skipped.

Source-input guard code was read and remains unchanged: legacy checks use actual
read dependencies; exact personal messages and Wiki generation proofs retain
their own tenant/digest/live validation. No owner-model context weakens those
capabilities or promotes the original caller.

## Remaining states

Accepted in #408 at `09d812f37e59840672b7d499500e551c2cab0e6c`.
Final-head CI: 16 SUCCESS / 3 SKIPPED. Identical native baseline behavior fails;
candidate 28 groups x3 race = 84 PASS, including mandatory PostgreSQL and SQLite.
See [accepted checkpoint](86-shared-owner-accepted-checkpoint.md) for evidence.
Controlled factories/streams are not live enterprise answers, model account-cost
measurements or proof of complete cross-account resource budgets. Live shared-KB
QA, administrator UI, web/Codex/Go Personal MCP, business A/B, test deployment and
production remain NOT_RUN. Existing enterprise dataset/mode/budget work remains
separate. No paid provider request or test-server operation is performed.
