# Uniform test deployment and acceptance checkpoint

All timestamps below are UTC. This checkpoint records actual deployment and bounded acceptance, not production release or a measured business-quality gain.

## Delivered test version

The existing eight-container test environment was upgraded from a06c65e6 to **fc59286a71b99ac6b9abd9b43bf0c7463c8229ed** at 2026-12-05 15:57–15:58. APP and Worker use the same verified image; Frontend and DocReader come from that exact source. PostgreSQL, Redis and both entry containers retain their identities. APP, Worker and DocReader health checks passed. Actual served HTML/version-asset bytes match the downloaded cloud Frontend material. [Deployment](evidence/fc59286a-test-deployment.json), [cloud image verification](evidence/fc59286a-image-verification.json), [served bytes and browser](evidence/fc59286a-browser-material.json).

Cloud runs47514627515,47514633972,47514640461 succeeded. Actual artifact digests, image configs, every rootfs layer, runtime payloads and all459 migration files were checked against the frozen source. Generated DocReader gRPC stub differs from the checked-in stub only in the documented ReadStream docstring. Native and image Go toolchain versions differ, so their binaries are not claimed byte-identical. Schema3061 remains clean; three content-clock triggers and five OAuth timezone columns remain intact. There are no SQL migration changes from a06 to fc592. [Running schema proof](evidence/fc59286a-post-switch-schema-proof.json).

Resource guards interrupted archive staging and refused additional load after two confirmed image loads. Completed loads were inspected and not repeated. Acknowledged partial upload prefixes were SHA256-checked before continuation. Fresh admission passed before the controlled switch. Heavy operations were serial; there was no host build, additional environment/database, host reboot, MySQL operation, backup/volume deletion or index rebuild. Old effective images/manifests are retained. Rollback execution and database downgrade are NOT_RUN.

At16:15:36, two five-second intervals observed I/O wait0.16%/0.80%; IO PSI full avg10/60/300=0.55/0.21/0.56, memory available20.32GiB, disk415.76GiB. Existing stage/start admission passed. One MySQL process was listening on3306 without detected recovery arguments. This observation does not establish the absence of every recovery job; guards continue during added load.

## Actual acceptance and limits

| Capability | Actual result | Remaining scope |
| --- | --- | --- |
| Evaluation UI and APIs | Actual browser authenticated me/datasets/runs200; nine saved question Passage ID metrics rendered correctly | No new quality run or answer generation |
| Evaluation persistence | Completed9-question run and retained unknown run preserve exact states, item hashes and invocation identities across cohort replacement | Interrupted physical-call recovery/billing NOT_RUN |
| Viewer boundary | Existing Viewer: management endpoints403, ordinary evaluation corpus KB404 | Broader SID/OA, portal and cross-space matrix NOT_RUN |
| Actual Codex client | One bounded real Codex CLI MCP list_knowledge_bases completed | Business retrieval and answer quality NOT_RUN |
| MCP compatibility/write | Existing14-tool protocol; one draft add_document plus processing-status read passed | Published-document processing and idempotent write replay NOT_RUN |
| Draft retrieval exclusion | Keyword search_knowledge and grep_chunks each return0 for the dedicated draft | Other retrieval modes NOT_RUN |
| XLSX RPC | Row-aware/auto/legacy preserve tested date, leading zero, displayed percentage and technical punctuation | Original business files and broad formats NOT_RUN |
| DOCX RPC | Nested-table fields/order and numeric identifiers preserved | Returned source_blocks=0: end-to-end locator acceptance NOT_PASSED |
| Markdown RPC | Table fields and code fence preserved | Returned source_blocks=0: end-to-end locator acceptance NOT_PASSED |
| PDF RPC | Two original-page locators and numeric fidelity passed | Original business PDF corpus NOT_RUN |
| Image RPC | Original PNG bytes/reference preserved | OCR recognition NOT_RUN; a raw image is not an OCR test |

Receipts: [UI correction](evidence/fc59286a-browser-passage-metrics-v2.json), [initial NOT_VERIFIED observation](evidence/fc59286a-browser-passage-metrics.json), [retention](evidence/fc59286a-evaluation-retention.json), [Viewer](evidence/fc59286a-authenticated-viewer-boundary-v2.json), [Codex](evidence/fc59286a-codex-acceptance.json), [draft write](evidence/fc59286a-mcp-draft-write.json), [draft exclusion](evidence/fc59286a-mcp-draft-retrieval-boundary.json), [XLSX](evidence/fc59286a-docreader-rpc-fixture.json), [other formats](evidence/fc59286a-docreader-multi-format-rpc.json).

The initial UI helper incorrectly expected nine analysis components. Actual API indices[-1,0..8] establish one corpus step and nine questions; the corrected helper verifies all nine displayed Precision/Recall pairs. The initial NOT_VERIFIED receipt is retained. No product code or stored result was changed to obtain this pass.

The old draft-write target was outside the fixture Key owner's member space. Read-only diagnosis found no writable ordinary KB in that space. A single empty test-only document KB was created using the existing test administrator; the same existing Key then completed publish:false write/status acceptance. Roles, Key permissions and business permissions were unchanged. The first browser timeout and target mismatch occurred before any document write. No published indexing/model call was requested; no write was replayed.

## Quality evidence and release decision

The saved nine-question/155-record pilot remains source-derived and needs business review. Text Top5 hits9/9 do not measure answer correctness. Prior f3b→a06 first-text MRR0.9444→0.8889 is a regression observation, not a measured gain. Global BM25 statistics were not pinned and successful-run indexes were cleaned, so controlled algorithm attribution/nonregression remains NOT_VERIFIED/NOT_PASSED. The deployed UI exposes lower evidence recall, including2/5 and2/6. For the latter, TopK5 alone caps recall below1; review essential versus optional evidence before a controlled TopK5/10 comparison. Answer/citation correctness, complete300 real-business questions, model cost and production acceptance remain NOT_RUN.

Production was last observed at dfcc585b at08:29Z; no production deployment was performed here. Applicable retrieval A/B, business-file fidelity and permission/security acceptance remain release requirements. Neither all290 source reviews nor the full300-question benchmark is a universal release gate. Independent Harness remains waived.

## Next frozen cohort and audit

[#515](https://github.com/suoak/WeKnora/pull/515) merged as13d6f01915d398b007589166619a4be2a2ae28a5 after exact headb3817d3 passed26 SUCCESS/3 SKIP; its dedicated usage-trailer race test also passed. [Exact receipt](evidence/pr-515-acceptance.json). This preserves completed stream usage trailers and existing model-call accounting without a migration or additional model call. It is not included in the running fc592 version.

[#516](https://github.com/suoak/WeKnora/pull/516) merged documentation as e0e2928a6a89a7ec7b406ae36d28aa6bd54f04a8 after7 SUCCESS/3 SKIP. [Exact receipt](evidence/pr-516-acceptance.json). The next functional release is frozen at13d6f019; documentation-only main advancement does not require relabeling its artifacts.

All three13d6 cloud runs47536356827/47536364536/47536372457 succeeded. Native/Frontend materials and all three actual image archives/configs/layers/runtime payloads passed independent verification. DocReader structured tests65 PASS/2 SKIP. [Image proof](evidence/13d6f019-image-verification.json). Limited, resource-guarded archive staging has started; service switching, live usage-trailer acceptance and production remain NOT_RUN for this cohort. APP/Worker/Frontend/DocReader must switch uniformly.

Formal audit remains952/1242, remaining290; original853 queue remaining0. Nine additional private source notes are prepared but not added to public counts. No review-count increase is claimed in this deployment checkpoint. Later final-chain gaps, DOCX/Markdown locator gaps and the incomplete ParadeDB upgrade-test migration adaptation remain separate development work.
