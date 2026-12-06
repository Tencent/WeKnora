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

### Worker resumed: transaction authority boundary

Pushed `c160776e9` and `91d151e7b9320af7ad32dfd70dfc2a2e46d316fa` on PR #532. Dynamic target authority checks now run before acquiring and after releasing the page transaction. The transaction uses an unexported request-local boundary binding target, tenant, KB, principal, caller and credential, while retaining canonical page/seal/current-KB/generated-input checks. All bounded page, exact, search, linked and pattern selectors converge on the guarded candidate transaction; final page revalidation has its own boundary. Missing manual authority continues to fail closed. No connection-pool size was increased.

Added candidate and final-output regressions that revoke a Key on the same transaction connection after a page query: returned candidates must be empty/error and output revalidation must fail after commit. Existing single-connection SQLite manual cases, history/backlink and generated restrictions remain intact. Exact-head Wiki run `47621705119` and lint `47621705239` are IN_PROGRESS at this checkpoint; release provenance run `47621705324` passed. These are pending source-validation results, not real deployed Wiki acceptance.

Deployment sequence remains: exact-head CI, merge necessary fix to main, freeze merge SHA, dispatch the existing three cloud build workflows against that exact ref, verify artifacts and source/layers, resource admission and the existing single test environment switch, controlled legacy manual save plus real browser/Codex checks and #530 preview. Production first needs a new private full DB/config/image backup with verified archive listing, isolated restore and 3055-to-3061 migration validation, and retained-schema old-app compatibility; only then unified service deployment and actual post-release identity/Portal/MCP monitoring. Backup and deployment have not yet started.

### Coordinator continuation after worker provider errors

PR #532 remains OPEN and unmerged. Coordinator pushed `e5fb0eba2` to correct the 18 reported lint findings (gofumpt, line length, context-first signature and both callers). The exact-head lint run `47619339487` passed. Local release-provenance tests ran 8 cases and passed. This does not establish product acceptance.

Exact-head Wiki regression `47619339377` FAILED: `TestWikiManualProvenance` SQLite read cases returned `kb_access: forbidden` before mutation assertions, typically after about 15 seconds per case. Real PostgreSQL exact-file proof/race `47619339441` passed, but does not override this failure. Investigate `wikiManualReadProof -> CheckPortalWikiAuthority -> target.Revalidate` while `RevalidatePages` owns a transaction and the SQLite fixture pool has one connection. Connection starvation is a source-backed hypothesis, not a confirmed fix. Preserve current authority revalidation and generated-document proof. Do not merge, deploy, remove assertions, or widen access to bypass this failure.

The production schema window was read in full: migrations 3056/3057 add persisted evaluation material/receipts and deliberately retain them in down scripts; 3058 adds enterprise profiles/audits/failure records and its down scripts DELETE those tables; 3059 widens actor identity and deliberately retains schema on rollback; 3060 seeds content-clock baselines and adds three triggers, with destructive clock-table down scripts; 3061 changes five OAuth columns using explicit UTC semantics and has an operator-controlled UTC down conversion. No down script has been executed. An application rollback must retain new business/evaluation/profile data; generic `down 6` is unsuitable. Existing cloud governance covers 3000 -> 3061 and fresh-schema convergence, not a demonstrated production-3055 backup restore or old-application rollback.

No production backup, isolated production restore/migration/rollback exercise, candidate service switch, #530 actual browser acceptance or manual-Wiki real Codex acceptance has been completed by this continuation. Candidate stays at frozen base `bb8431d9`, pending necessary fixes merged to main. Worker provider usage/routing failures have interrupted independent work; latest notifications say automatic continuation is not scheduled. Do not report workers as running solely because a Dispatch is open.

Audit evidence integration is independent: coordinator branch `suoak/kh-closeout-coordination` commit `cc1755eb9` appends the formally delivered 41 batch-2 reviews after frozen bindings, evidence paths, raw-diff checksums, disjointness and unchanged prior-972 validation. Local consolidated count is 1013/1242, 229 pending; this branch is not merged into main. Third-batch 49-item provisional fragment and first-batch notes remain excluded pending proper delivery/review. No audit completion is a production release gate.

Started 2026-12-06 in `kh-closeout-release`. Persistent evidence will be linked here as checks complete. Candidate remains frozen while necessary source fixes are prepared.

- [Test resource admission at 06:15 UTC](evidence/closeout-test-admission-20261206T061549Z.json): eight containers, 20.34 GiB available RAM, 374.63 GiB data-disk free, IO full avg10 0.45, MySQL 3306 reachable, existing admission allows stage/start. No service/config/MySQL mutations.
- [Test runtime at 06:16 UTC](evidence/closeout-test-runtime-20261206T061642Z.json): APP/Worker/Frontend/DocReader exact `a6da18d90417dd0d3768ab97fcf20e2f8e560193`, schema 3061 clean, original eight container identities preserved.
- [Production runtime at 06:16 UTC](evidence/closeout-production-runtime-20261206T061615Z.json): APP/Frontend exact `dfcc585b0a3f647f958bc27b9ae4cc29322bb1de`, schema 3055 clean, seven containers running. DocReader is `6047feab2f09db44eea25425b9138973416d340e`, MCP `854f3b956ae3600e12a3ffd2fc40d4fe624ced74`; complete same-source replacement is not already present. Root free 12.56 GiB / data free 52.21 GiB; load 6.35 on 8 CPUs is an observation, not mutation admission.
- Read-only helper first test-runtime attempt failed on a null optional Docker image label map before any SQL/service action; corrected null handling and reran only the read-only observation. Production observation was unaffected.
