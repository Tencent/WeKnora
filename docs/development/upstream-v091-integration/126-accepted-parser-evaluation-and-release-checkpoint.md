# Accepted parser, evaluation and release checkpoint

Frozen functional main: `39468b1033e0bc7daf9315b34b4f1a4c4ecac7d6`.
The accepted code and cloud checks below do not imply deployment or business acceptance.

| PR | Accepted main | Cloud CI | Test deployment | Real business | Production |
| --- | --- | --- | --- | --- | --- |
| #438 fixture readiness | `151837cb0ddc6a87ad60b82ab0f430731955b64c` |12SUCCESS/3SKIP | NOT_RUN | NOT_RUN | NOT_RUN |
| #439 raw JPEG lifetime / #4562 | `c68da90a4545d565362bcd213fb888e8bb3cb9d9` |10SUCCESS/3SKIP | NOT_RUN | NOT_RUN | NOT_RUN |
| #441 embedded image lifetime / #4715 | `53b950ea5f0d48a58e925c65af04e115fb1a065f` |10SUCCESS/3SKIP | NOT_RUN | NOT_RUN | NOT_RUN |
| #440 evaluation cancellation | `7a4eecaac024cf578c611e5a82cd37ae2e33dd39` |10SUCCESS/3SKIP | NOT_RUN | NOT_RUN | NOT_RUN |
| #442 saved per-item analysis UI | `9639c936a8de91eb00c96abd5d59dda532d2ba36` |13SUCCESS/3SKIP | NOT_RUN | NOT_RUN | NOT_RUN |
| #443 lazy PDF stream / #4664 | `3feb8932d7c5c84b4737b7c7f6aadded1af546f2` |12SUCCESS/3SKIP | NOT_RUN | NOT_RUN | NOT_RUN |
| #444 mixed PDF sources / #4972 | `39468b1033e0bc7daf9315b34b4f1a4c4ecac7d6` |24SUCCESS/3SKIP | NOT_RUN | NOT_RUN | NOT_RUN |

Exact heads, check IDs and receipts: `evidence/pr-438-acceptance.json` through
`evidence/pr-444-acceptance.json`. The separate summaries retain original
failed attempts; no skipped check is counted as passed.

## Evaluation MVP and actual evidence

#440 keeps an already committed cancel from becoming succeeded when the last
model response settles. Results and physical-call receipts remain intact;
no replay is added. The same four SQLite/PostgreSQL ordering assertions fail
on baseline; candidate store race48allPASS and service/API race354allPASS,
zero skips. Existing persisted datasets, runs, item results, history, pause,
resume, unknown-outcome fences and A/B report export are reused.

#442 adds a readable analysis view of stored question/reference/evidence,
actual rank/order/score, document/chunk/parent IDs, source locators, answers,
diagnostics and observed usage. No new API or model call. Both final frontend
jobs report1887PASS/1existing handoff SKIP, with type/build and applicable
browser guards successful. Initial style guard failure and Windows missing
POSIX-shell failures remain recorded; corrected tests keep the same thresholds.
Cloud UI regressions are not a real authorized evaluation-center browser test.

Evidence: [cancellation](evidence/evaluation-cancel-settlement-native.json),
[UI](evidence/evaluation-item-analysis-cloud.json). The existing300 questions
from54 repository documents remain an initial fixture dataset. Real NTOS,
software, historical bugs, specifications, tables, Wiki and cross-library
quality/cost A/B are NOT_RUN. No synthetic metric is a business improvement.

## Parser final chains and compatibility

#443 applies final #4664 to local protected request preparation: lazy scan
rendering after metadata,16-page renderer batches, bounded futures and owned
source cleanup, including actual gRPC client cancellation during first render.
Preserves parser-defined row chunks/segments, semantic max-chars, source blocks,
legacy/URL behavior, structured empty failures, numeric/geometry/threshold
fixes and unary pop-and-encode/image selection. Proto change is comment-only.
Baseline two lifetime/order failures and one positive control become9PASS
across three repetitions; related106PASS/3known missing-PDF SKIP.
Full native496PASS/13explicitSKIP. Initial full-run Go dependency download
failed at the external official proxy; one unchanged-source rerun passed the
real Go client tests and image builds. Both attempts remain in evidence.
This is bounded server rendering: Go still accumulates images, selected
embedded figures decode twice and native cancellation is cooperative.
End-to-end constant RSS or large enterprise latency has not been measured.

#444 adds exact per-image source metadata and adapts it to existing OCR/caption
fan-out. Parser7-line patch and four final unary/stream contracts are reused;
local tests adapt lifecycle and a self-contained PDF fixture. Go uses a
known-kind allowlist and preserves old/malformed/missing/unknown-kind fallback,
owner/tenant/KB/knowledge, attempts, task counts, locators and actual OCR prompts.
Baseline Python3 assertion failures/1controlPASS and Go2 failures/6controlsPASS
become12PythonPASS and48Go racePASS/18rootPASS, all zero skips. Related82PASS/
3known missing-PDF SKIP; full500PASS/13explicitSKIP and real Go clientPASS.
All6 changed blobs match tested `34c0d440bc94cb095faa8751e2c84ebbbf535c91`,
final head `1a01195ea3fa3743dbd90cd800567d66f96ddefb` and accepted main.
No real provider calls, migration, permission change, bulk reparse or reindex.

Source review reads the complete #4972 four-file patch, final source/tests,
metadata-key/test successor chain and final `indexImageVector` consumer.
Local OCR worker does not contain that image-vector path; do not copy its
nonexistent fixtures or claim multimodal vector indexing delivered. That pilot
still needs opt-in configuration, image-capable model adapters, dimensions,
source ownership, physical-call governance and measured retrieval quality.
Historical mixed PDFs lacking retained metadata require targeted authorized
original inspection; do not infer type from the old whole-document flag.

Evidence: [lazy streaming](evidence/pdf-lazy-stream-native.json),
[mixed sources](evidence/pdf-image-source-native.json).

## Full-source audit accounting

This snapshot has150REVIEWED/0STALE/1092PENDING of1242 non-merge commits.
Of the original853 UNRESOLVED queue,147 are reviewed and706 remain.
Compared with the previous published147-review snapshot, three distinct new
reviews cover #4715, #4664 and #4972; all seven PDF and eleven shared Go process
revalidations add ZERO completed entries. This is not the requested50-100
review milestone. No file-name match or patch-id difference proves absence.
Each review retains final upstream paths, local blob IDs, dependency/risk,
exact accepted PR/source and validation evidence in `semantic-reviews.json`.

The18 revalidations read the actual changed bodies: PDF adds deferred render
and metadata while protecting source/row/numeric contracts; Go changes only
`enqueueImageMultimodalTasks` source lookup/payload kind. Existing evaluation,
JSON, source mapping, character-budget, question-model and image-admission
functions are unchanged. Prior review decisions are not inferred from a new
file hash alone. #4664 advances PARTIAL to ALREADY_PRESENT for bounded server
rendering; #4972 is ALREADY_PRESENT for per-image identity, not image vectors.

## Same-source stable release material, no deployment

Independently verified stable source remains
`9639c936a8de91eb00c96abd5d59dda532d2ba36`, excluding later #443/#444.
All three cloud builds succeeded:47210599236 native APP/Worker+frontend and
regressions,47210607716 APP/runtime+frontend images,47210614304 DocReader image.
Full source labels and actual runtime payloads agree, regardless of legacy
artifact naming. Native Go1.26.7 and runtime Go1.26.8 are separately identified.

Independent offline verification checks all manifest/file/archive hashes,
Linux ELF VCS/CommitID, AnyDoc, actual frontend version and item-analysis
markers, image configs/every layer diffID/logical overlays, all runtime Python
and dependency lockfiles. All443 packaged migration SQL files match source,
including PostgreSQL/SQLite003056/003057 up/down; this does not apply migrations
to a server. Structured offline suite65PASS/2explicit missing-workbook SKIP.
No Docker load/start, deployment credentials, provider or server build used.

Receipts: [native](evidence/release-9639c936-artifact-verification.json),
[images](evidence/release-9639c936-image-verification.json). Retain valid rollback
artifacts and backups. Never relabel this batch as39468b10 or mix its services
with newer parser containers. Newer functionality needs its own qualified
same-source material and corresponding acceptance, not a full-project wait.

## Server resource boundary and remaining work

Latest bounded unprivileged read-only observation UTC2026-12-03T22:32:55:
MySQL active and3306 listening; one visible mysqld, no force-recovery argument
visible, recovery-referenced copy still visible. This does not establish
recovery completion, copy progress, another operator or the historical cause.
The0.8-second CPU I/O-wait sample is0.31%, but IO full avg10 is13.3% and
five-minute full pressure46.76%. The existing resource guard blocks at10%
full avg10. Deployment is BLOCKED_EXISTING_IO_PRESSURE_GATE, recovery completion
NOT_PROVEN. No extra approval or new risk gate is introduced.
[Sanitized observation](evidence/test-host-readonly-after-9639-images.json).
No further server build, switch, container, DB, MySQL, cleanup or bulk evaluation.
Harness client remains waived; own scripts are not that client acceptance.

Continue scoped Wiki administrator delegation/lifecycle/retained terminal retry,
existing strict-cell policy, evaluation extra Wiki/Wiki+RAG/MCP/no-answer/
permission/citation modes and cross-model hard financial budgets, actual model
tokenizer, and final-chain module audit/P1. Existing Wiki claim/queue/provenance/
model receipts and unknown-result replay fences must be reused. Final project,
real300-question evaluation, knowledge-quality/cost report and production
acceptance remain incomplete; five delivery states above remain separate.
