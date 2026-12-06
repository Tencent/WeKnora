# Production release state

Candidate: `bb8431d9c906371b325e2e71038877036375663b` (frozen base; only necessary release fixes may replace it after merging to main).

Production release: **NOT_RUN**. No production or test mutations performed by this release task yet. Fresh read-only observations confirm production `dfcc585b` / schema 3055 clean and test `a6da18d9` / schema 3061 clean.

## Refreshed source observations

- `git fetch origin main` confirms candidate equals origin/main.
- Explicit `suoak/WeKnora` PR queries confirm #530 merged as `9462e10c70d05773916d94c51f546abc07752f97` and #531 as candidate.
- Candidate Portal Final Gate run `47614760998` and MCP usage accounting `47614761018` succeeded. Default Docker build `47614761028` skipped; this is not candidate artifact evidence.
- Source workspace is independent and started clean; no uncommitted OA/SID changes from `E:/code/WeKnora` are included.

## Release blockers and pending gates

1. Manual Wiki Personal Go MCP source proof: investigate and implement authenticated manual provenance and version identity without relaxing generated-source, permission, history, backlink or final-output checks. Real PostgreSQL/race/browser/Codex acceptance pending.
2. Freeze final main commit and verify complete same-source APP/Worker/Frontend/DocReader/MCP artifacts.
3. Refresh read-only production runtime/schema/model/task/disk and test resource admission/runtime state.
4. Review all migrations from production, perform backups and isolated migration/rollback validation before deployment; retain DB engine/extensions/images.
5. Candidate deployment and focused identity/authorization/revocation/MCP/#530 browser/business-source acceptance pending. Prior evidence remains qualified in checkpoint 183; true XLSX 28/28 values and 27/28 ranges are PARTIAL, not answer accuracy.

The 300-question evaluation target and independent Harness do not block this release. Missing real business review, OCR, full identity acceptance and specific retry runtime tests remain NOT_RUN until observed. No provider request with unknown outcome will be replayed.

## Evidence and operation journal

Started 2026-12-06 in `kh-closeout-release`. Persistent evidence will be linked here as checks complete. Candidate remains frozen while necessary source fixes are prepared.

- [Test resource admission at 06:15 UTC](evidence/closeout-test-admission-20261206T061549Z.json): eight containers, 20.34 GiB available RAM, 374.63 GiB data-disk free, IO full avg10 0.45, MySQL 3306 reachable, existing admission allows stage/start. No service/config/MySQL mutations.
- [Test runtime at 06:16 UTC](evidence/closeout-test-runtime-20261206T061642Z.json): APP/Worker/Frontend/DocReader exact `a6da18d90417dd0d3768ab97fcf20e2f8e560193`, schema 3061 clean, original eight container identities preserved.
- [Production runtime at 06:16 UTC](evidence/closeout-production-runtime-20261206T061615Z.json): APP/Frontend exact `dfcc585b0a3f647f958bc27b9ae4cc29322bb1de`, schema 3055 clean, seven containers running. DocReader is `6047feab2f09db44eea25425b9138973416d340e`, MCP `854f3b956ae3600e12a3ffd2fc40d4fe624ced74`; complete same-source replacement is not already present. Root free 12.56 GiB / data free 52.21 GiB; load 6.35 on 8 CPUs is an observation, not mutation admission.
- Read-only helper first test-runtime attempt failed on a null optional Docker image label map before any SQL/service action; corrected null handling and reran only the read-only observation. Production observation was unaffected.
