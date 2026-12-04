# Responses API: refusal, incomplete and terminal-call integrity

Baseline `d26a52a2d89a17259e2ada25c5cacf8bcaf71f67` loses refusal text, labels
truncated calls as executable tool completions, and misses calls emitted only in
the terminal response. Six identical public HTTP/SSE regression tests fail on
that exact source in a real local run, with no vendor calls or business data.

Selectively apply the complete final source chain:

| Upstream | Final behavior |
|---|---|
| #4766 / `f5b055319377` | Preserve ordered refusal parts and refusal deltas; done events do not duplicate streamed text. |
| #4834 / `b9c8e86ebc9a` | Incomplete max-token/filter reasons outrank tool calls. Incomplete stream without details remains length. |
| #5406 / `8b7c9d84dc94` | Reconcile call ID, item ID and output index, recover terminal-only/missing parallel calls, retain metadata and avoid duplicate arguments. |

Only the three source patches to `openairesponses/client.go` and their final
regressions are reused. The original two incomplete-call tests are moved into a
separate test file with unchanged assertions; refusal and terminal-call tests
match final v0.9.1. Unrelated response-body caps and runtime notice changes are
not included. Existing shared SSE/StreamAssembler and vendor metadata remain.

The local Agent's `executeToolCalls` already rejects `length` replies. Correct
finish reasons make that existing guard effective; this patch does not add tool
authorization, model retries or another execution framework. Preserve endpoint
validation, physical-call receipts, unknown-outcome review and model governance.
Malformed terminal item decoding returns an explicit incomplete/error outcome
instead of silently declaring success. This is limited wire-shape validation,
not complete tool argument schema validation or a response replay guarantee.

## Evidence and remaining acceptance

`evidence/responses-integrity-before-after.json` records actual local baseline
and candidate results, source and test hashes. Dedicated cloud CI reuses the
identical six tests, requires actual named baseline failures, then runs the full
Responses package three times with race detection, shared/other provider
regression and existing Agent truncation guards. No paid model calls are made.

Local baseline: six named behaviors FAIL. Candidate complete package: all 20
top-level tests PASS with race detection, three repetitions. Cloud CI remains NOT_RUN until its
actual workflow finishes. Real configured provider transport, enterprise
business A/B/cost impact, live web/Codex/Go MCP, test deployment and production
acceptance remain NOT_RUN. No test-server operations are required or performed.
