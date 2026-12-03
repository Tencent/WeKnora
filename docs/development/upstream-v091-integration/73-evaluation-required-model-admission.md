# Evaluation center: required model admission

## Behavior and scope

Durable evaluation-center runs now require verified capacity at the existing
model governor before each native Chat, streaming Chat, Embedding, pooled
Embedding sub-batch, VLM and Rerank provider batch. Missing governor/client,
disabled effective limit, empty model ID, acquisition errors and canceled waits
stop the provider entry point. Errors exclude Redis endpoints and credentials.
Ordinary interactive requests and existing non-center background tasks retain
their existing policies. No database migration or second scheduling framework
is introduced.

The evaluator marks the existing context before isolated corpus indexing and
question execution. The same durable invocation receipts and ownership fences
remain authoritative. This change adds no automatic retry: a pipeline may have
completed earlier paid calls before a later admission failure. Failed or unknown
items must not be reset to successful or replayed on the assumption that the
whole pipeline was free.

## Verification

- Five model packages: local complete suites, race enabled, three repetitions
  PASS (139 top-level tests per repetition before adding the optional live Redis
  connection test). Seven new admission groups check rejected provider calls,
  FIFO cancellation cleanup, backend failure, safe errors and policy isolation.
- The optional live Redis test is NOT_RUN locally. Cloud CI requires isolated
  Redis, verifies successful acquisition, then rejects a closed client. It does
  not stop the Redis service or affect another task's data.
- Existing evaluation-center SQLite/PostgreSQL tests additionally assert policy
  propagation to corpus indexing and question execution, including retained
  results after runtime recreation. Linux service tests and applicable CI are
  required before merge; local Windows full-service linking remains BLOCKED by
  the existing DuckDB `-lrstrtmgr` dependency.
- The first local full-suite attempt exposed a pre-existing external-DNS fixture
  dependency: the signed-vendor identity test resolved its host to a restricted
  address. Its credential-validation-only fixture now uses test-authorized
  loopback; production SSRF checks are unchanged. The original FAIL log is kept.

See `evidence/evaluation-required-admission-local.json` for actual evidence and
source hashes. Cloud CI, deployment, real business A/B and production acceptance
are distinct states; no business quality or cost savings are inferred here.

## Remaining limitations

This is admission failure handling, not a hard money/token/call budget. The
existing governor remains keyed by model ID; independent IDs sharing one remote
account do not gain a common account-wide budget. Redis lease renewal loss after
a successful admission cannot revoke an already-sent provider request. Lite's
local limiter is process-local. Hard cross-model financial budgets, recorded
physical call costs and provider-unknown outcome reconciliation remain pending.

Operationally, a center run with model governance disabled now fails before a
model call instead of proceeding without a verified slot. Administrators must
enable a positive effective limit and a working limiter backend to run such
evaluations. No production settings are modified by this PR.
