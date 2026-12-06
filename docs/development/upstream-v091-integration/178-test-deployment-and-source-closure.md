# Test deployment, manual Wiki acceptance and two source reviews

## Actual release checkpoint, 2026-12-06

GitHub main was refreshed to9f2f3189f285644751d33217f7c8386c11f26c21. #525 is merged; its final headb4fc8fc5 has23 SUCCESS/3 SKIPPED checks. Identical native contracts reproduce three baseline retry-root failures; candidate has147 passing test events with race x3, no failures/skips. This does not establish deployment of#525. See[merge receipt](evidence/pr-525-acceptance.json).

The existing eight-container test environment was actually upgraded tobde8701926707bf6c4618ff2d226d5ada0c7afc9 at00:05–00:07 UTC (08:05–08:07 China). APP, Worker, Frontend and DocReader use that same source. PostgreSQL, Redis and both entry containers retain their identities. The served application reports the full compiled commit and clean schema3061; actual browser HTML/JS match the verified cloud build. Previous rollback images/configuration, databases, data and histories remain. No host builds, extra environment, MySQL action, force kill or data deletion occurred.

Before switching, two bounded metadata samples showed no active queue work, fresh Wiki claims, unsettled physical model operations or sync leases. Completed nine-question results and the existing unknown809 outcome retained exactly the same IDs/hashes after the switch. Unknown outcomes were not replayed or marked successful.

Earlier high-I/O admission failures remain valid historical observations. Transfer paused at the guard and resumed only after prefix verification and fresh admission. Image-load postchecks also temporarily failed pressure admission after successfully verified loads; images were inspected instead of loaded again. Two sustained samples at00:53 UTC show full I/O PSI avg10/60/3000.14/0.03/0.15, approximately20.34GiB available memory,393.4GiB free data disk, one sleeping mysqld and3306 listening. A single low CPU I/O-wait value was not used as the recovery criterion.

## Executed acceptance and limits

| Area | Actual result | Limit |
|---|---|---|
| Browser evaluation centre | PASS: real Orca page reload; auth/dataset/run APIs200; served bytes match cloud build | No claim of completed business evaluation |
| Viewer boundary | PASS: three management403 responses; isolated evaluation KB404 | Existing viewer only; full SID/OA/portal regression NOT_RUN |
| Codex | PASS: actual CLI exit0 and MCP list_knowledge_bases completes | One client inference; answer quality and enterprise cost NOT_RUN |
| MCP draft | PASS: retained existing draft,14-tool protocol, search/grep exclude draft | No repeated write or provider request |
| XLSX RPC | PASS: row-aware/auto/legacy retain date,00123,12.50%, technical punctuation and source ranges | Controlled fixture; original enterprise workbook acceptance NOT_RUN |
| Other DocReader RPC | PASS: nested Word table order/values, Markdown table/code, two-page PDF original locator, PNG bytes | OCR recognition and full ingestion→MCP locator chain NOT_RUN |
| Retained evaluation | PASS: completed nine-question run and unknown809 unchanged | No model replay; not a new quality A/B |
| Manual Wiki API | PASS: create/edit/history/stale-version409/revert/new-version3; backlink add/remove/restore; existing viewer write403 | Controlled fixture; automatic generation quality NOT_RUN |
| Manual Wiki MCP | FAIL: wiki_search returns partial with zero pages; wiki_read_page denied | Same Key can read the new KB; source-proof gate rejects document-free manual pages |
| Production | NOT_RUN | Last verified production remainsdfcc585b; no quality gain claimed |

Initial parser acceptance helpers refused outdated container/image pins before issuing any RPC. Both preflight failures and corrected pins are retained; the later PASS refers to RPCs executed only after both checks were corrected. This was an acceptance-helper error, not a document parser failure.

Manual Wiki testing creates only one new empty controlled KB with vector/graph/tag/question generation disabled and two synthetic pages. Versions1/2 and restored3 are preserved. No source document processing, queue reset, fake success state, automatic Wiki generation or model request was used. The failed MCP result is reproducible and recorded separately from successful browser/API management. The fix must use explicit manual-page provenance and appropriate KB authority; it must not accept all unsealed/no-source generated pages. Source ACL, final-output revalidation, partial diagnostics and existing histories remain mandatory.

## Next frozen release

5cb0ed1dec736dc539ec08da9d600f749b93da5b is frozen independently of later development. All three cloud workflows succeeded. All three image archives, config IDs, every layer, compiled/source revision,459 migration files and DocReader payload were verified locally;65 DocReader tests passed and2 were explicitly skipped. Native Linux/APP materials and frontend archive/checksums were also verified. These are build/material proofs, not execution of every native test on the host.

This candidate includes#521 managed-model retention and#523 ordinary-document keyword/vector indexing isolation, but not#525 retry-root adaptation. APP/frontend archives reached verified staging; DocReader transfer stopped at738197504/1693975994 bytes when the guard rejected pressure. At01:01 UTC full I/O PSI avg10/60/300 was13.23/9.32/3.60 and start/stage were both blocked. A separate5-second read-only /proc sample after transfer stopped observed mysqld writing593670144 bytes out of593788928 process write bytes; this establishes dominant observed writes, not their SQL or recovery cause. No MySQL query, tuning or service action followed. Loading, switching and candidate acceptance remain NOT_RUN until separately journaled; continuation requires fresh admission and exact partial-prefix verification. Existing bde87019 test deployment is not relabeled as5cb0ed1d. A keyword-only, Wiki-disabled controlled KB can subsequently exercise full ingestion without intentionally enabling embedding or enrichment calls.

## Source coverage: two additional originals

The frozen audit baseline221065525c6b3f67de36816db59d1f97eaf30b7a is preserved. All prior964 review records are unchanged. Two complete original-purpose reviews add132 parent/original/local/final path bindings across33 path instances, with original patch hashes and independently inspected tests, call paths, policy and configuration. The full inventory becomes966 REVIEWED/1242,276 pending; the initial853 queue remains0 pending. This adds no new enterprise feature by counting alone. See[coverage evidence](evidence/batch178-source-coverage.json).

| Upstream original | Decision | Evidence and remaining final chain |
|---|---|---|
|105c177b8007, optional document summary | PARTIAL | All18 changed paths and native fixtures read: omitted summary defaults true, explicit false survives UI/metadata/reparse, independent enrichment remains independent, conditional zero-subtask completion is idempotent. #525 subsequently fixes three postprocess retry-root branches; reader/file/index retry settlement and#4707 manual-only Wiki gating remain separate gaps. Summary off is not a zero-cost switch. |
|9842e51d40a5,#3830 server model copy | ALREADY_PRESENT | All15 original changed paths read: stored credentials/provider name retained, deep copy/default reset, admin/manage-model gates, tenant repository predicate and response redaction. Complete CopyModel function is identical original/local/final. Reviewed native repository fake alone does not establish cross-space runtime isolation; inactive-local download branch and live model mutation are NOT_RUN. |

The optional-summary source note records its historical e95567aa checkpoint;#525's narrower subsequent implementation must not be mistaken for the complete#4357 chain. The model-copy freshness check found14 original path blobs identical at5cb0ed1d; routes_infra differs only by an evaluation-admin route middleware import/use, independently read and unrelated to model-copy authority. No migration, model pull, credential copy or provider request was executed for these reviews.

## Release gates still open

Controlled same-corpus/index-statistics baseline/candidate business A/B, original enterprise document fidelity, full SID/OA/public/private-source regression, real provider usage/billing and production release remain NOT_RUN. The existing9-question/155-passage Top10 diagnostic is neither controlled software A/B nor answer correctness; complete evidence remains incomplete for two questions. Independent Harness remains waived. No unreviewed300-question dataset or remaining source audit is made a blanket blocker for separately accepted stable batches.
