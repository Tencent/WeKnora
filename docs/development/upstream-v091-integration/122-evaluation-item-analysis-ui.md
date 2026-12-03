# Evaluation item analysis UI

Accepted [#442](https://github.com/suoak/WeKnora/pull/442), final corrected head
`91f6c55fc395c78e0c2b87d80affb5ac829553e2`, merged main
`9639c936a8de91eb00c96abd5d59dda532d2ba36`:13CI SUCCESS/3 SKIP. Both actual
push/pull frontend jobs run1888 tests:1887PASS/1existing handoff SKIP, with
type-check, production build and existing folder/Office/Portal/upload browser
regression steps SUCCESS. All6 changed blobs in actual tested sources match
head and accepted merge. [Cloud/source proof](evidence/evaluation-item-analysis-cloud.json),
[exact-head CI](evidence/pr-442-acceptance.json). This is not real authorized
evaluation-center browser/business or deployment/production acceptance; those
remain NOT_RUN. Initial failures below are retained and are not called flakes.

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
browser acceptance. Local vue-tsc and initial production bundle build passed;
the bundle retained its size warnings and is not a release artifact.

Initial cloud source `c382ec4645a86fab25fc5dc7d071cd284e1c0e29` failed the
existing font-size style guard in both push/PR workflows:256 literals versus
baseline253. This was a real introduced style defect, not a flaky test.
Candidate replaces all new font sizes and radius with existing theme tokens;
the guard and its baseline remain unchanged. Local complete suite then ran
1888 tests:1887PASS/0FAIL/1 existing explicit human-handoff SKIP. A preceding
Windows run had two missing-POSIX-shell failures (1885PASS/2FAIL/1SKIP);
the corrected run uses existing Git Bash through supported test environment
variables, without editing tests. Both failure evidence sets remain retained.
Final-head cloud frontend/browser/type/build checks are still required.

| Delivery layer | Status at candidate creation |
| --- | --- |
| Source/local tests | CANDIDATE;40 targeted PASS; final style-adjusted full suite1887PASS/1 known SKIP; type-check and initial bundle PASS |
| Cloud CI | Initial frontend style guard FAIL retained; corrected head PENDING |
| Test environment deployment | NOT_RUN |
| Real authorized administrator/browser use | NOT_RUN |
| Production | NOT_RUN |

No backend/migration, provider/model call, retrieval rerun, server load,
source-permission change or source-audit count. Missing Wiki/MCP/negative-case
evaluation modes, total physical-call/monetary budgets and genuine business
A/B remain separate outstanding work.
