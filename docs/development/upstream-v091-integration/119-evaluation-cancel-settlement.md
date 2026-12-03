# Preserve administrator cancellation at evaluation settlement

Accepted [#440](https://github.com/suoak/WeKnora/pull/440), final head
`c855b121a0d5eb9caa6e8d709d4c5cf1c7545bb5`, merged main
`7a4eecaac024cf578c611e5a82cd37ae2e33dd39`:10CI SUCCESS/3 SKIP.
Required real PostgreSQL/SQLite baseline4 ordering assertions FAIL; candidate
store race12root/48allPASS, existing evaluator/API race81root/354allPASS,
zero skips. Actual tested source `3f9d3669d9958b0c7312edefd2bcaddb4a3eca50`
matches all6 changed blobs in final head and accepted merge.
[Native/source proof](evidence/evaluation-cancel-settlement-native.json),
[exact-head CI](evidence/pr-440-acceptance.json). Deployment, real administrator/
business and production acceptance NOT_RUN. Candidate-creation history follows.

Baseline accepted main `1c478caee431b34319bba7444718a045dc8eda4d` has a real
transactional ordering defect: `Store.Finish` first derives `canceled` from
the committed control, then overwrites it with `succeeded` when the last
response completes successfully. A cancel immediately before or after that
response can therefore disappear from the administrator's task history.

The candidate changes the existing successful-settlement condition to honor
committed cancellation. It keeps the same admission row, transaction/lease,
original invocation receipts and unknown-outcome precedence. Successful late
answers remain retained and exact receipt settlement remains idempotent;
canceled tasks cannot resume or admit another invocation. If successful
settlement commits first, the existing cancel conflict remains unchanged.
No new execution framework, schema, automatic replay or model call is added.

The same new contract ran against unchanged baseline source and candidate.
Local SQLite baseline has two actual behavior assertion failures (both response
orderings), expected `canceled`, actual `succeeded`. Candidate whole-store
race suite repeated three times: 4 root groups x3 =12 root PASS,33 total test
PASS.15 skip events are five PostgreSQL leaves x3 because no local isolated
DSN is configured; these are not claimed passes. See the hash-checked
[local evidence](evidence/evaluation-cancel-settlement-local.json).

Cloud CI uses the existing isolated ParadeDB/PostgreSQL17 service, unchanged
semantic migration003057 and independent fixture schemas. It requires the
same four actual baseline failures across SQLite/PostgreSQL, then candidate
whole-store race repetitions with no skips and all four ordering leaves
passing three times. Existing native evaluator/API/RBAC and receipt/restart
regressions remain required. No test-server database or container is started.

| Delivery layer | Status at candidate creation |
| --- | --- |
| Source | CANDIDATE; local SQLite/race regression PASS; baseline failures retained |
| Cloud native PostgreSQL and applicable CI | NOT_RUN |
| Test deployment | NOT_RUN |
| Real administrator/business acceptance | NOT_RUN |
| Production | NOT_RUN |

This corrects a lifecycle result; it does not complete Wiki/MCP/no-answer or
permission evaluation modes, global monetary/physical-call budgets, true
enterprise300 questions, real quality/cost A/B or production acceptance.
No source-audit completion count is added for this local fix.
