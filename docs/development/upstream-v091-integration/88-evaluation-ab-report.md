# Evaluation center: export a retained A/B report

This increment reuses the existing EvaluationService, PostgreSQL receipts,
administrator API, JSONL versions, comparison eligibility checks and evaluation
center. It adds a downloadable JSON report, not another evaluation engine.

The report contains both frozen run configurations and revisions, existing
retrieval metric deltas, every corpus/question receipt, and aligned per-question
standard evidence, observed retrieval/ranking/citation/answer bodies and latency.
It preserves observed usage without presenting it as a complete billing ledger.
It does not compute or assert new answer/citation correctness or business quality.

Exports require two distinct successful comparable runs with strict search and,
where applicable, rerank contracts. Only existing authorized read APIs are used.
At most 16 serial pages per run cover 300 questions plus the corpus receipt;
the existing 20-row and offset-300 API limits remain unchanged. Aggregate UTF-8
page reads are capped at 16 MiB across both runs to bound browser memory. Missing,
duplicate, cross-run, unresolved or changed receipts abort the export, as do
changed immutable configuration, standard question/evidence or snapshot revision.

Workspace/role changes, including A -> B -> A, invalidate the export ticket and
stop the next page or file download. No task is started/resumed/replayed, no model
is invoked and no source authorization is bypassed. Files contain private
evaluation material and remain for use within the administrator's authorized
scope; nothing is uploaded to this public repository by the feature.

## Verification and delivery

Local 29 native frontend utility/component tests PASS, zero skips/failures.
They include real retained-page assembly, all 300 questions, config/evidence
drift, old unverified contracts, unknown outcomes, API bounds, missing provenance,
workspace changes and successful current-scope download without a start call.
Existing evaluation-center permission, cancellation/idempotency and comparison
tests also pass. Local TypeScript check and Vite build are recorded separately
in the validation receipt; final-head cloud CI passed in accepted #412.
See [local check receipt](evidence/evaluation-ab-report-local.json) and
[sanitized private pilot manifest](evidence/private-business-pilot-v2-sanitized-manifest.json).

| State | Result |
|---|---|
| Source development | MERGED #412 at 8400a696 |
| Cloud CI | PASS, final head 13 SUCCESS / 3 SKIPPED |
| Test deployment | NOT_RUN |
| Real web/Codex/Go MCP/business A/B | NOT_RUN |
| Production | NOT_RUN |

These fixture tests do not constitute a real business comparison. Wiki/Wiki+RAG/
Go MCP, no-answer/permission evaluation, wider call/token/fee budgets, corpus
visibility isolation and full enterprise acceptance remain separate work.

The private 13-case source-derived pilot was frozen as v2 with capture/window
hashes, timestamps and explicit chunk IDs, preserving v1 and all existing
questions/answers. No remote or model calls were made. Business-owner review,
current authorization revalidation and application-format import are NOT_RUN.
It contains zero permission-denial cases and is not a completed real 300-case
dataset. Only its sanitized manifest is committed with this delivery.
