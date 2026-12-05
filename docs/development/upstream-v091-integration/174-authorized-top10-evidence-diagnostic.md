# Authorized nine-question evidence-cutoff diagnostic

## Actual execution

Running source13d6f019 completed one new BM25-only runa09adb80-e107-513c-9d66-4172ee64600b: dataset import200, start202, succeeded9/9 and all10 index/question steps retained. Immutable dataset version619126e18057e728dc7defbd4413b5b00f3be83aafd8e240a09038a1eed10f1e, all155 passages, models/configuration and question hashes were verified. TopK was deliberately10. No vector indexing, answer generation or backend model request was requested. [Execution receipt](evidence/13d6f019-nine-top10-execution.json).

Before execution,24 bounded read requests revalidated current Key authorization, metadata and first-chunk identity for the existing seven source documents. Production remaineddfcc585b. This is a frozen authorized indexed-document projection, not a full production corpus/file copy. Private source bodies, questions and credentials remain outside Git. All nine questions are source-derived and still require business-owner review; they are not described as nine approved real-user questions.

The initial attempt was stopped before creating a run when IO PSI full avg10/60/300 was63.05/63.15/63.99. Low-privilege attribution was incomplete; readable APP/Worker processes showed zero physical I/O during their sample, but this does not establish the host-wide cause. Noninteractive privileged metadata attribution was unavailable and not retried. No MySQL query, data/configuration change or process operation occurred. At17:24:24 UTC, the existing guard readmitted work: full PSI1.50/0.67/14.71 and two I/O-wait intervals1.85%/0.24%. One bounded nine-question task then ran. [Post-run resource proof](evidence/13d6f019-nine-top10-resource-after.json) shows admission still passed, eight containers and MySQL3306 listening. No extra environment/database or service switch was introduced.

## Evidence result and its meaning

The analysis independently verified every155 manifest/source/hash binding and90 ranked chunk/body bindings, then used the exact deployed `passageIdentityObservation` implementation to score declared Passage IDs. Both cutoffs use **one actual saved Top10 ranking**, with the first five entries as its prefix. This is a cutoff diagnostic; it is neither two independent TopK pipeline executions nor a baseline/candidate software-version A/B. [Per-question metrics and checks](evidence/13d6f019-nine-top10-evidence-analysis.json).

| Metric, mean across9 questions | First5 entries | All10 entries |
| --- | ---: | ---: |
| Declared Passage ID Precision |35.56% |21.11% |
| Declared Passage ID Recall |85.93% |91.48% |
| Reciprocal first relevant rank |0.9444 |0.9444 |
| Questions with every declared evidence passage |7/9 |7/9 |

Business-target-012 moves from2/6 to5/6 evidence passages; business-target-003 stays2/5. The larger cutoff recovers three additional declared passages in one case, while adding other results and reducing precision. It does not complete either remaining case. This evidence does not justify switching the entire platform to TopK10. Next distinguish essential/optional standard evidence and inspect missing-passage ranking before proposing a retrieval or query change. Existing distractors and duplicate corpus records were preserved.

Question pipeline median197ms/max672ms and index-step529ms are single-run measurements. No latency gain relative to historical runs is inferred. Backend model requests were0 by execution design; physical billed Token/cost comparison remains NOT_RUN, rather than a fabricated zero-cost measurement. Answer correctness, citation correctness, no-answer/permission question evaluation, business-owner review and complete300-question acceptance remain NOT_RUN/PENDING. Existing Viewer403/404 acceptance is a separate permission test, not evaluation of answer leakage. Production release and controlled software-version A/B remain NOT_RUN.

## Development and audit checkpoint

[#518](https://github.com/suoak/WeKnora/pull/518) merged the actual13d6 deployment receipts after6 SUCCESS/4 SKIP. [Receipt](evidence/pr-518-acceptance.json). [#520](https://github.com/suoak/WeKnora/pull/520) merged the eight-review source batch after6 SUCCESS/4 SKIP, advancing formal coverage to960/1242, pending282; original853 pending0. [Receipt](evidence/pr-520-acceptance.json). Those eight source reviews are not eight new enterprise implementations.

[#519](https://github.com/suoak/WeKnora/pull/519) fixes text-locator loss after newline normalization. Its exact-head Linux artifact has two actual baseline missing-location subcases and candidate race x3:93 locator and21 service test pass events,0 failures/skips. Actual artifact merge-checkout tree equals the reviewed head; digest verified. [Evidence](evidence/pr-519-text-newline-race.json). Final CI passed25 SUCCESS/3 SKIP and it merged asbde8701926707bf6c4618ff2d226d5ada0c7afc9. [Receipt](evidence/pr-519-acceptance.json). It is NOT_DEPLOYED. The next functional source is frozen at that merge on release/upstream-v091-bde87019; cloud material/image/DocReader runs47548543701/47548551537/47548559756 were accepted, with build/artifact verification pending. [Dispatch checkpoint](evidence/release-bde87019-cloud-started.json). It does not wait for independent #521 or the remaining282 source reviews. [#521](https://github.com/suoak/WeKnora/pull/521) separately protects managed models from retirement after incomplete YAML reconciliation. Its initial lint failure was retained and corrected; final behavior/CI/merge/deployment must not be inferred from this report.

Source-chain inspection also corrects the earlier RPC-only locator interpretation: Go `knowledge_process.go` invokes existing `attachStructureBlocks` for ordinary file uploads, which aligns Office structures and adds unchanged-text locators. DOCX/Markdown RPC source_blocks=0 therefore does not prove a missing end-to-end implementation. Actual complete ingestion-to-viewer/MCP locator acceptance is **NOT_RUN**. Newline normalization is the narrower independently reproduced gap addressed by #519. No historical reparse or global reindex was performed.
