# Evaluation item analysis UI

The existing evaluation center already supports dataset import/versioning,
durable task history, controls, pagination and retained A/B reports. This
candidate improves the existing item panel rather than building another
evaluator or history store. Baseline accepted source: `c68da90a`.

Administrators can compare saved standard question/answer/evidence with initial
recall, saved ranking and independent citation bodies in readable tables.
Each entry retains its original position, document/Chunk/parent identities,
reported score/type, body and source locators. Failure and rerank diagnostics,
generation flags and observed usage remain explicit. Raw inputs and complete
original outcomes remain available, including corpus-indexing receipts.

No field is fetched again. Absent lists are distinguished from saved empty
lists, malformed entries keep their positions, zero/negative scores remain
visible, and missing usage is not presented as zero cost. Question/reference
parsing supports both current `standard_evidence`/`qa` and historical Go QA
fields. Text is escaped by Vue; untrusted Markdown/HTML/URLs are not rendered
or navigated. This displays evidence and does not invent automated answer,
citation or permission correctness judgments.

The pure child component has no asynchronous state or API dependency. It uses
the existing parent workspace/role invalidation and item pagination. Existing
scope-switch, permission-revocation, stale-response, retained idempotency and
bounded A/B export tests remain unchanged apart from the import fixture.

Local focused tests:40PASS/0FAIL/0SKIP, including four actual compiled Vue
render-to-HTML checks for exact order, numbers/identifiers, source versions,
escaping, missing observations, malformed positions, failure details and
corpus receipts. This is native component rendering, not real authenticated
browser acceptance. Native type/build and applicable cloud CI statuses are
recorded separately before merge.

| Delivery layer | Status at candidate creation |
| --- | --- |
| Source/local tests | CANDIDATE;40 targeted tests PASS; vue-tsc type-check PASS; production bundle build running |
| Cloud CI | NOT_RUN |
| Test environment deployment | NOT_RUN |
| Real authorized administrator/browser use | NOT_RUN |
| Production | NOT_RUN |

No backend/migration, provider/model call, retrieval rerun, server load,
source-permission change or source-audit count. Missing Wiki/MCP/negative-case
evaluation modes, total physical-call/monetary budgets and genuine business
A/B remain separate outstanding work.
