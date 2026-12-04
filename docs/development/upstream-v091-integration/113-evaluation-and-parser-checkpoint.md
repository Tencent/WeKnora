# Evaluation recovery and PDF/Confluence checkpoint

Frozen accepted functional main: `3afc16a0dc6ecc133c0aa74ff1b8fd122d0fcc6c`. This includes #432 retained evaluation Embedding selection and #434 minimum PDF repeated-image share, plus earlier accepted JSON/CSV, independent question model and runtime identity work. It is a source checkpoint, not a deployed service revision.

| Delivery | Source | Exact-head CI | Native evidence | Test deployment | Real business quality/cost A/B | Production |
|---|---|---|---|---|---|---|
| #431 parser/image evidence | MERGED `f6013407` | 5 SUCCESS/3 SKIP | Prior native/image records retained | NOT_RUN | NOT_RUN | NOT_RUN |
| #432 retained Embedding selection | MERGED `2261efe0` | 13 SUCCESS/3 SKIP | Baseline two DB leaf failures plus root, two positive root controls; candidate27groups x3race81PASS0skip, real PG/SQLite and durable9rootPASS | NOT_RUN | NOT_RUN | NOT_RUN |
| #433 failed Confluence full refresh | Candidate `cf47fc414` | Retry running | Baseline ownership assertion FAIL; candidate114groups x3race342rootPASS0skip; prior permission/source/table/checkpoint controls retained | NOT_RUN | NOT_RUN | NOT_RUN |
| #434 PDF repeated-image minimum share | MERGED `3afc16a0` | 8 SUCCESS/3 SKIP | Same baseline4 actual assertion failures; unchanged five native tests x3=15PASS0skip; full441PASS13SKIP | NOT_RUN | NOT_RUN | NOT_RUN |
| #435 PDF numeric/geometry chain | Candidate `fd043895f` includes #434 | Running | Same baseline9 actual assertion/subcase failures with ordinary-source positive control; candidate8tests x3=24PASS0skip; related71PASS3knownSKIP | NOT_RUN | NOT_RUN | NOT_RUN |

## Limits and retained failures

Accepted #432 changes only resume's server-stored Embedding selection, retaining current model/hash and template checks, receipts, task ownership and admission. It does not snapshot immutable remote weights or complete global physical-call/Token/fee budgets. No unknown invocation is replayed or hash silently upgraded.

Accepted #434 changes only minimum page-share rounding. Its full native DocReader suite runs454 tests, with441 passing and13 explicit environment/fixture skips; every skipped case/reason is preserved in [native proof](evidence/pdf-repeat-threshold-native.json). Missing reference PDFs/workbooks, legacy Office fixtures and LibreOffice remain untested in that environment. Native isolated tests do not constitute enterprise PDF/gallery/OCR acceptance or historical image recovery.

Candidate #435 adapts the complete numeric cleanup/table-hint/filtering/crop/glyph chain, preserving current source wire and parser boundaries. Its additional filtered-layout failure refuses an unsafe raw plain fallback explicitly, keeping the source available for diagnosis. Alternate parser engines and first-generation Wiki coverage are separate guarantees. The additional glyph probe can increase CPU work; real large-document latency/memory and production business effects are NOT_RUN. See candidate document114 in its branch; no new audit completion is counted for implementing a reviewed chain.

#433 first generic App run47181062049 failed unchanged `TestConsumerProbeDoesNotBorrowAnUnrelatedControllerDeadline` with `consumer probe failed` (1.22s). Its original500ms inspection budget and source were inspected; root cause is **UNCONFIRMED**. The same unchanged focused test passed30local race repetitions. One failed-job retry uses the identical head and assertions; no production timeout or test assertion was relaxed. Original log hash and action remain in [native evidence](evidence/confluence-retained-ownership-native.json); a future success must not erase the failure.

## Source inventory and compatibility

Six new semantic reviews cover #5431/#3228/#5222/#5149/#5136/#4562. Existing PAT/table/attachment reviews were not counted twice; streaming/selection boundaries alone were not counted as full reviews. Frozen79daa inventory after registration was143 REVIEWED/0 STALE/1099 PENDING; original853 queue has140 reviewed and713 remaining. This is not the requested50–100-review milestone. Six existing entries are actually revalidated for #432/#434; they add zero completion. Full inventory regeneration for3afc PASS:143 REVIEWED/0 STALE/1099 PENDING; original853 queue713 remaining. Same semantic registration and actual changed-path revalidation were used, without inflating counts.

Strict Wiki source/CI already exist in accepted #384 and are **opt-in**. Document52 is corrected to reference implemented scope in60; default row_identity remains the legacy20% identity rule, and strict protection does not prove first-generation source completeness. Do not rebuild that framework or change production policy globally.

No SID/OA, portal/public-private authorization, Personal MCP protocol/keys, Feishu OAuth/checkpoints, enterprise model inheritance, directory persistence, submitter identity, Office/IRM guard, Wiki history/provenance/recovery, physical invocation receipts, row-aware XLSX or migration/data framework is replaced. No new model/provider call or test-server operation occurred in this source/CI batch.

## Release boundary

Verified native payload and APP/Worker-common, Frontend, DocReader image material at5e809bc2 remain valid rollback/preparation artifacts; they **exclude** newer parser/evaluation fixes. See108 and its source/layer/payload receipts. Current native CI image builds are not a newly deployed unified bundle. A newer accepted functional pin must be frozen and uniformly built before an admitted test deployment; no image is relabeled as another source version.

Recovery completion/resource admission is not established by the prior brief0%iowait sample. Test-server builds, service switches, extra databases/containers, large evaluations, MySQL/recovery/data/backup/volume operations remain prohibited. No independent Harness blocker is reintroduced. Test deployment, real web/Codex/Go Personal MCP, source/permission checks, targeted retrieval/prompt-cost A/B, enterprise300-case completion and production remain **NOT_RUN**. Wiki management, extra evaluation modes/no-answer/permission/citation scoring, global budgets, remaining713 source reviews and P1 continue independently.
