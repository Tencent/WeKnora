# Accepted parsing/recovery batch, Feishu reuse and release boundary

Accepted functional source: `0179a3ccfef7fb9df6082db83a2005ccecfd039f`. Documentation main #436 is `e3efd6ae88f3a6df3d7f679010d87cc4c7387fd5`. Previous source checkpoint113 intentionally preserves its earlier3afc snapshot; this record supersedes its candidate states.

| Function | Local PR / merge | Exact-head applicable CI | Native verification | Test deployment | Real business quality/cost A/B | Production |
|---|---|---|---|---|---|---|
| Retained evaluation Embedding selection | #432 `2261efe0` | 13 SUCCESS/3 SKIP |27groups x3race81PASS, required SQLite/PostgreSQL, exact receipts retained | NOT_RUN | NOT_RUN | NOT_RUN |
| Confluence failed full-refresh ownership | #433 `2d7c67e8` |10 SUCCESS/3 SKIP, initial failure retained | Same baseline ownership FAIL;114groups x3race342rootPASS0skip, later retry/deletion/source/table guards | NOT_RUN | NOT_RUN | NOT_RUN |
| PDF minimum repeated-image share | #434 `3afc16a0` |8 SUCCESS/3 SKIP | Same baseline4 actual failures; five native tests x3PASS; full441PASS13knownSKIP | NOT_RUN | NOT_RUN | NOT_RUN |
| PDF numeric rows/crop/glyph/filtering | #435 `0179a3cc` |9 SUCCESS/3 SKIP | Baseline9 assertion/subcase failures and ordinary-source positive control;8tests x3PASS; related71PASS3SKIP; full471PASS13SKIP and Go/client/both image jobsPASS | NOT_RUN | NOT_RUN | NOT_RUN |
| Source/evidence documentation | #436 `e3efd6ae` |5 SUCCESS/3 SKIP |143-review historical snapshot validated | NOT_RUN | NOT_RUN | NOT_RUN |

## What is preserved and what remains unproven

#433 preserves prior page deletion ownership with an explicitly unrefreshed version through the existing enterprise stream. It does not tombstone a document during repair or rebuild a cursor globally. Initial App47181062049 failed unchanged consumer-deadline test; exact same focused30-race local command passed, then the unchanged-head retry including startup smoke passed. Cause remains UNCONFIRMED; the original failure and both outcomes remain in [accepted native evidence](evidence/confluence-retained-ownership-native.json).

#435 imports the full folded numeric/geometry chain and adds an explicit refusal if layout fails after hidden/off-page text filtering. Same accepted head also reruns #434's five native threshold tests three times. The full native suite ran484 tests with471PASS/13 explicit skips, recorded individually with reasons in [accepted PDF proof](evidence/pdf-numeric-geometry-native.json). Native synthetic correctness does not prove arbitrary enterprise tables or alternate parsing engines. The additional glyph probe can increase CPU; real large-document latency/memory, actual source permissions and business A/B are NOT_RUN. Raw JPEG release #4562 and streaming/embedded-selection memory chains remain separate work.

## Semantic audit

Four newly reviewed Feishu commits: docx/bitable incomplete pagination is BETTER_LOCAL; Wiki/Drive missing-token and Wiki token-encoding paths are ALREADY_PRESENT. Preserve existing code rather than repeat it. Nine existing native HTTP/stream test groups x3race:27rootPASS/237totalPASS0skip. Exact sources, caller/cap/fallback/cursor checks and limits: [115](115-feishu-pagination-equivalence-review.md).

Combined inventory is147 REVIEWED/0 STALE/1095 PENDING at the accepted0179 functional pin; original853 queue has144 reviewed/709 remaining. Ten distinct new reviews were added across112/115; source revalidations and implementing previously reviewed features add zero counts. Relative to the user's earlier793-pending baseline, net remaining work decreases by84 across the ongoing project; the four-entry addition itself is not a50–100-review batch. An ancestry or patch-id match alone is never credited as a semantic review.

All four Confluence entries were revalidated for the precise body/conversion error branch; PAT and independent attachments remain ADAPT, table handling stays present. All five affected PDF entries were revalidated for actual numeric/geometry changes; #3228/#5222/#5149 now present, #5136 stays present, #4562 is still MERGE/pending. No interface/schema/migration, Personal MCP protocol, SID/OA, shared-source authorization, Feishu personal OAuth, Office/IRM guard, row-aware/PRESERVE_PARSER_CHUNKS, Wiki history/provenance, invocation receipt or model inheritance is replaced. Strict Wiki remains opt-in; true tokenizer and global physical-call/financial budgets remain incomplete.

## Fixed-source material and environment admission

Existing release workflows are building the stable earlier batch **`2d7c67e8114b58a427263edec15df71470604b44`**, via verified named branch `release/upstream-v091-2d7c67e81`. This source includes #428/#429/#432/#433/#434 and **excludes #435**. It must not be relabeled0179 or mixed with newer services. The initial SHA-only dispatch was rejected before runs were created (HTTP422); a named fixed-source branch corrected the invocation. No source or build recipe was weakened.

- Native material workflow47187845872: SUCCESS. Three actual downloaded artifacts independently verify every manifest hash, actual ELF CommitID/VCS/clean build, native inputs/AnyDoc, retained-selection/authority/retention markers and frontend revision. [Actual proof](evidence/release-2d7c67e8-artifact-verification.json).
- Matching APP/Worker-common and Frontend image workflow47187854153: SUCCESS; actual downloaded archives independently PASS every archive checksum, config image ID/source label, uncompressed layer diffID and runtime payload. [Image proof](evidence/release-2d7c67e8-image-verification.json).
- Matching DocReader image workflow47187861764: SUCCESS; only its named structured package is selected. An all-artifact download initially encountered auxiliary `.dockerbuild` data that gh cannot unzip; this is not evidence of a corrupt runtime image. Named package download and independent archive/layer/config/runtime-Python-input verification PASS; offline structured tests65PASS/2explicit missing-workbook SKIP, both case names/reasons retained in the image proof.

Native verification material uses Go1.26.7, the established APP image recipe Go1.26.8; they are distinct traceable artifact classes, not mixed running services. APP/Worker share an actual image; Go Personal MCP is the embedded APP implementation, with existing live protocol/security gates still required. No container is loaded/started locally or on the test host during archive verification. Preserve older verified5e material and valid rollback images; do not prune resources.

Recovery completion and resource admission are not established. No test-server build, extra DB/container, service switch, large evaluation, MySQL/recovery/data/backup/volume operation occurs. New uniform deployment, migrations003056+, real web/Codex/Go MCP, targeted parser/source/security and retrieval/prompt-cost A/B, enterprise300-case completion and production remain NOT_RUN. Independent Harness stays waived. Continue delegated Wiki lifecycle, evaluation modes/no-answer/permission/citation/global budgets, remaining709 source reviews and P1 without waiting for server deployment.
