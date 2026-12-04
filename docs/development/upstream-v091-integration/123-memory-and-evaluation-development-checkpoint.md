# Accepted PDF memory and continuing evaluation delivery

Historical53b snapshot;440/442/443/444 have since merged. Current source, evidence and status: [126](126-accepted-parser-evaluation-and-release-checkpoint.md).

Frozen accepted main: `53b950ea5f0d48a58e925c65af04e115fb1a065f`.
This checkpoint distinguishes accepted code/CI from deployment and business
effects. It does not complete the upstream project.

| Local PR | Source / main | Cloud CI | Test deployment | Real business | Production |
| --- | --- | --- | --- | --- | --- |
| #438 consumer fixture | MERGED `151837cb0ddc6a87ad60b82ab0f430731955b64c` |12SUCCESS/3SKIP | NOT_RUN | NOT_RUN | NOT_RUN |
| #439 raw JPEG release / upstream #4562 | MERGED `c68da90a4545d565362bcd213fb888e8bb3cb9d9` |10SUCCESS/3SKIP | NOT_RUN | NOT_RUN | NOT_RUN |
| #441 decoded image selection / upstream #4715 | MERGED `53b950ea5f0d48a58e925c65af04e115fb1a065f` |10SUCCESS/3SKIP | NOT_RUN | NOT_RUN | NOT_RUN |
| #440 evaluation cancel settlement | PR final head `c855b121a0d5eb9caa6e8d709d4c5cf1c7545bb5` | Native PG/race PASS; remaining applicable CI PENDING | NOT_RUN | NOT_RUN | NOT_RUN |
| #442 evaluation item analysis | PR corrected head `91f6c55fc395c78e0c2b87d80affb5ac829553e2` | Initial style FAIL retained; corrected CI PENDING | NOT_RUN | NOT_RUN | NOT_RUN |

Native #439 same real-PDF lifetime contract: baseline2 actual assertion
failures, candidate2x3=6PASS/0SKIP, related72PASS/3missing-PDF SKIP, full474PASS/
13 explicit SKIP. #441 unchanged final extraction class: baseline4 actual
resource failures and2 pixel/order/SMask controls PASS, candidate6x3=18PASS/
0SKIP, related76PASS/3missing-PDF SKIP, full476PASS/13 explicit SKIP. The
actual tested merge sources are recorded separately from branch heads;439
matches all6 changed blobs,441 matches all4 candidate blobs. Accepted441's
whole parser legitimately differs by independent439; exact extractor and
three other blobs match. No false full-blob equality is asserted.

Combined accepted main53b full native Python/Go job PASS:492 total,479PASS/
13 explicit known skips, including both memory contracts plus existing
numeric/geometry/source/threshold behavior. Image-build jobs were still
pending when its native proof was captured. No benchmark or real enterprise
RSS/latency/quality improvement is inferred. Unary raw release still retains
all rendered pages initially and all encoded pages in the response; embedded
selection decodes selected figures twice. Details/proofs/skips: [118](118-pdf-raw-image-lifetime.md),
[120](120-pdf-embedded-image-lifetime.md),
[combined source](evidence/pdf-memory-combined-main-native.json).

Two new semantic reviews (#4715 and #4664) raise the frozen inventory to
149REVIEWED/0STALE/1093PENDING. Original853 unresolved queue:146reviewed/
707remaining. Seven changed parser reviews were actually revalidated, adding
zero counts; implementing already-reviewed #4562 adds zero. This is not a
50–100-review milestone. [Final chain](121-pdf-memory-final-chain-review.md)
keeps #4664 PARTIAL: transport streaming exists, lazy rendering/temp-file/
batch/future cleanup requires adaptation preserving row-aware/semantic
max-chars/chunk segments/source wire/structured errors. Go still retains
received images; bounded end-to-end RSS is not established.

#440 reproduces canceled tasks turning succeeded after the final response.
Same SQLite/real PostgreSQL ordering contracts fail on unchanged baseline;
candidate whole-store race12root/48allPASS, existing evaluator/API race81root/
354allPASS, zero skips. Original receipts remain, unknown results never replay.
Original format-only head and main-document merge conflict are retained as
history; only final-head CI counts for acceptance. [119](119-evaluation-cancel-settlement.md).

#442 makes retained question/answer/evidence, rank/source/body/diagnostic and
usage information readable while preserving raw records and existing scope
invalidation. Local40 targeted tests/type-check/initial bundle PASS. Initial
cloud font literal guard failure is fixed with existing theme tokens, without
changing guard thresholds. Corrected complete local frontend1887PASS/1existing
human-handoff SKIP; an earlier Windows missing-shell failure is retained and
fixed through supported test environment variables. Corrected cloud type/
build/browser checks remain required. No new model or backend call; no invented
answer/citation/permission judgments. [122](122-evaluation-item-analysis-ui.md).

The last bounded test-host observation is UTC2026-12-03T20:17:47, not current
continuous monitoring:MySQL active/3306 listening, recovery-referenced copy
visible,5-minute IO pressure48.89%some/48.65%full. Completion NOT_PROVEN,
deployment admission NOT_GRANTED. Process visibility does not establish state
or cause. [Sanitized historical observation](evidence/test-host-readonly-before-readmission.json).
No additional server build/container/database/deploy/service/data/backup/volume
or recovery operation follows from a short idle sample. Existing independent
Harness waiver remains; no new approval barrier is introduced.

Earlier2d7c67e8 APP/Worker/Frontend/DocReader/native materials remain independently
verified and retained; they exclude #435 and all later fixes. PR image builds
are not deployed releases or archived unified candidates. Freeze the next
admitted candidate, build all components at one full source revision, retain
rollback material and verify migrations before later deployment. No mixed
source services, broad corpus rebuild, production copy or provider calls here.

Wiki delegated administration/document lifecycle/retained terminal recovery,
remaining evaluation Wiki/MCP/no-answer/permission/citation execution, global
cross-model physical-call/token/monetary budgets, true tokenizer, source/
multimodal/tag/model/user P1 and707 source reviews remain. Existing evaluator,
manual Wiki basics, strict table guard and token adaptation are reused. Initial
repository-derived300 questions and private13 pilot remain initial data, not
completed enterprise300. Real fixed-corpus A/B, cost changes, authenticated
web/Codex/Go MCP, test deployment and production remain NOT_RUN.
