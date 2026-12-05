# Candidate a06c65e6: uniform test release and observed A/B limits

The existing test environment was switched to `a06c65e6252eef6d275f526ad15d887acdbf3e3b` on 2026-12-05. This deploys #506 source provenance and #509 code-passage fidelity. Production remains the separately observed `dfcc585b`; this batch does not publish production.

| Delivery | Source | Cloud CI/build | Test environment | Real acceptance | Production |
|---|---|---|---|---|---|
| Stored passage origins and per-rank bindings | #506, merge126c18b3; #509, mergea06c65e6 | #506:40 SUCCESS/3 SKIP; #509:30 SUCCESS/3 SKIP | DEPLOYED a06c65e6 |240 public origins and15 returned bindings;155 business projection origins and45 returned bindings verified | NOT_RUN |
| Code passages admitted only within owned evaluation execution | #509 | PostgreSQL/SQLite frozen baseline and candidate contracts passed | DEPLOYED a06c65e6 | Fresh3/240 run succeeded; four script/iframe code passages retained | NOT_RUN |
| Existing Viewer and retained-run boundaries | Existing implementation | Previously merged applicable CI | DEPLOYED a06c65e6 | Authenticated Viewer403 diagnostics/404 ordinary evaluation KB; completed9 and unknown-run receipt identities preserved | NOT_RUN |
| Go Personal MCP client compatibility | Same APP binary | Same-source APP image | DEPLOYED a06c65e6 | Actual Codex CLI made exactly one successful list_knowledge_bases call; protocol lists14 tools | NOT_RUN |
| XLSX row-aware/auto/legacy | Existing implementation | DocReader65 PASS/2 SKIP | DEPLOYED a06c65e6 | Actual Read RPC fixture preserved leading zero/date/percentage/punctuation/source ranges | Original business-file fidelity NOT_RUN |
| A/B interpretation caution in UI/export | This PR, initial product commitb335344c9 | NOT_RUN at preparation | NOT_DEPLOYED | Local targeted59 PASS and vue-tsc PASS; not server acceptance | NOT_RUN |

The four application services use one source SHA; APP and Worker share one image. PostgreSQL, Redis and both ingress containers retain their original identities. The test environment remains one project with eight containers. No host/MySQL restart, server image build, additional database instance, bulk reparse/reindex or deletion of business data/volumes/backups was performed. Four existing application service containers were replaced during the release. Valid f3b569df rollback images remain available.

## Build, load and release evidence

Cloud builds [47497100302](https://github.com/suoak/WeKnora/actions/runs/47497100302), [47497107890](https://github.com/suoak/WeKnora/actions/runs/47497107890), and [47497115897](https://github.com/suoak/WeKnora/actions/runs/47497115897) succeeded at the same full source SHA. Downloaded ZIP digests, image archive/config/layer digests, actual APP binary commit, frontend revision and DocReader source/locked generated-stub derivation were independently verified.

[Deployment receipt](evidence/a06c65e6-test-deployment.json) records actual image/container identities and clean3061 schema. There are no migration changes from f3b569df. Candidate APP has migration enabled, Worker disabled, and both dirty-recovery flags disabled; rollback manifests disable automatic migrations and dirty recovery. No database down-migration or restore was executed or claimed.

Heavy operations were serial. APP/DocReader loading triggered pressure pauses; Frontend and DocReader initial requests were [blocked before dispatch](evidence/a06c65e6-load-admission-block.json), then read-only absence checks and fresh admission preceded new attempts. DocReader loaded successfully but its post-load admission check failed; the completed image was independently confirmed and never loaded twice. Service switching waited for sustained pressure reduction and repeated idle-task/schema checks. Final observation at09:03:19Z: one normal mysqld/3306,20.36GiB available memory,428.60GiB disk, IO wait0.28%/0.21%, full IO PSI0.48/2.10/2.41, eight running containers and no current admission blockers. These snapshots do not guarantee future admission.

The first browser version helper checked only entry scripts, while the commit marker is in a shared bundle. This helper assumption failed. [Corrected acceptance](evidence/a06c65e6-browser-served-material.json) verifies actual external HTML and the version bundle byte-for-byte against the cloud material, the container index and real rendered evaluation heading. No ingress, bind mount, static asset or service modification was needed to obtain that proof. Browser authenticated API access and MCP protocol probes are distinct from [actual Codex acceptance](evidence/a06c65e6-codex-acceptance.json).

## Actual pilot observations, without a quality-gain claim

The previously failed f3b569df3/240 run remains needs_review and was not resumed. The new [public3/240 run](evidence/a06c65e6-public-bm25-smoke.json) succeeded with all four steps completed. [Retained origin verification](evidence/a06c65e6-public-corpus-origin-receipt.json) checks all240 declared sources and original/stored hashes, including all four code passages. Public repository drafts are not real business questions.

The personal Key's existing authorized seven-document projection was rechecked using24 bounded read requests at08:29:51Z. The same nine source-derived, owner-unreviewed questions and all155 indexed-projection corpus records, including duplicate distractors, were used in both actual runs. Dataset bytes, question inputs, model hash, selected models, modeBM25, TopK5 and output bound32 matched.

| Retained observation | f3b569df | a06c65e6 |
|---|---:|---:|
| Successful questions |9/9|9/9|
| Literal standard-text Top5 hit |9/9|9/9|
| Mean reciprocal first literal match |0.9444|0.8889|
| Single-trial median latency |192ms|220ms|
| Single-trial maximum latency |712ms|318ms|
| Provenance manifest entries verified |Not part of old contract|155|
| Returned stored-chunk/source bindings verified |Not part of old contract|45/45|

One question's first literal match moved from rank1 to rank2; this is not a tie-only explanation. [Per-question comparison](evidence/a06c65e6-private-nine-ab-comparison.json) retains all observations and limitations. The two successful API executions and their observed metric difference are real, but **quality nonregression is NOT_PASSED and causal attribution is NOT_VERIFIED**. Shared retrieval-index statistics were not captured with the baseline. Equal per-run corpus bytes do not establish an identical global BM25 scoring environment. No historical index-statistics snapshot exists to prove that this was the cause of the change.

The existing finishEvaluationRun success path attempts to remove temporary index resources only after durable success/results. PostgreSQL metadata shows155 historical chunk rows and zero current embedding rows per completed pilot. A direct SQL diagnostic therefore returned empty corpora and cannot replay or explain historical ranking. The initial diagnostic assertions failed; its [explicit correction](evidence/a06c65e6-sql-diagnosis-correction.json) rejects any inference from equal empty results. This does not change retained question outcomes or authorize reconstruction/deletion/replay. Completed document404 checks alone cannot prove live-corpus privacy; the retained nonterminal unknown-KB and authenticated Viewer gates remain separate acceptance evidence.

These metrics use the legacy bidirectional literal passage-containment rule. They are not evidence-ID recall, owner-reviewed answer correctness or citation accuracy. The latency samples were single sequential trials with different cache/load/index conditions; no performance improvement is claimed. Enterprise model calls were not requested by these BM25 pilots, but physical billing/cost remains NOT_RUN. Original Office-file fidelity, a complete300-question real business benchmark, Wiki/MCP business quality and production acceptance remain NOT_RUN. Harness remains waived by the user.

## Next implementation and release boundary

The UI/export change preserves actual numerical observations while explicitly marking shared-index statistics NOT_RECORDED, retrieval-quality attribution NOT_VERIFIED and latency attribution NOT_VERIFIED. Its new contract failed against the previous report shape before the candidate change; the related frontend suites then passed59 tests,0 failures/skips, and vue-tsc passed. It adds no evaluation/model calls, permissions, migration or cleanup action. Cloud CI and deployment of this UI change are separate pending stages.

Controlled A/B needs a reusable, owned and confirmed corpus/experiment protocol or genuine isolated scoring statistics, plus persistent context evidence and bounded concurrency. Do not bypass evaluation-private access, reset an old run or replay unknown physical invocations to obtain comparability. Do not introduce production-wide copies/rebuilds. Preserve the current successful and unknown histories while implementing that capability separately.

Formal source coverage remains939/1242 REVIEWED,303 PENDING, original853 pending0. This turn adds three complete private original-purpose source notes (table-test consolidation, query-echo suppression, model-copy API documentation), extending the prepared private retrieval/model group from10 to13. They require canonical publication validation before any public count changes; no source-only finding is a deployed business improvement. Remaining P0/P1 development and module audits continue independently of this release checkpoint.
