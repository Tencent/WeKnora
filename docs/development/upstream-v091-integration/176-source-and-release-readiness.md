# Source and release readiness checkpoint

Source review now covers964 of1242 original non-merge commits, with278 pending. The original853 unresolved queue remains complete. This batch adds four original-purpose semantic reviews; it implements no new product capability. All prior960 registry records and the frozen inventory baseline22106552 remain unchanged. Full notes, dependencies, four-reference blob/null maps, original patch digests and136 checked bindings are retained in [batch evidence](evidence/batch176-source-coverage.json).

| Original commit / PR | Decision | Actual implementation and remaining boundary |
|---|---|---|
| e39043f34b22 / literal keyword escape | ALREADY_PRESENT | Parameterized LIKE/ILIKE predicates escape backslash, percent and underscore. Count/data and native SQLite literal/decoy cases were inspected. Later session batch-delete transaction changes are independent and preserved. This does not certify every PostgreSQL-only organization/user search site. |
| c57766cc7606 / #3602 | ALREADY_PRESENT | Wiki enqueue and startup recovery require live tenant/KB; consumer liveness guards precede model-backed work. Existing claim/finalization and physical-call receipts remain. Lookup-error fail-open and deletion after a liveness check remain limitations; final atomic batch enqueue is a separate chain. |
| cf079b8dcd33 / provider Retry-After | ALREADY_PRESENT | HTTP headers survive typed errors; Agent waits for bounded provider delay or linear backoff, with cancellation. The30-second cap and unsaturated pathological duration inputs are explicit limits. Actual vendor throttling and replay safety are not established by source equivalence. |
| 5db13a131e10 / #3157 | ALREADY_PRESENT | FAQ management preserves absent/true/false through frontend, handler, service and shared SQL count/data filter; three generated schemas and native fixtures agree. Local source/tenant checks and intentional document-ACL HOLD remain. This is not an enabled-only guarantee for all Agent/MCP retrieval. Original deleted API/design documents are null-bound rather than copied back. |

All four reviews are SOURCE_ONLY_RUNTIME_NOT_RUN. Original implementations and final v0.9.1 counterparts were inspected together with actual caller/native-test seams. Patch IDs, matching filenames and blob identities are evidence bindings rather than substitutes for semantic review. No upstream file replacement, migration, queue cleanup, model request or business-data write is performed by this batch.

## Model retention is merged, with deployment still separate

[#521](https://github.com/suoak/WeKnora/pull/521) merged asb405f55f1c7b8f5ce09c4fc845fc724c1af7b523 after final head9e61e034 completed20 successful and3 skipped checks. [Exact-head acceptance](evidence/pr-521-acceptance.json) and [native race evidence](evidence/pr-521-model-retention-race.json) retain the actual four baseline failure groups and81 candidate test-pass events across three runs. Existing complete/empty/manual/resurrection lifecycle cases are included. The initial unchecked-AddError lint failure was fixed with an explicit injected-error assertion; no behavior assertion was relaxed.

This prevents retirement after incomplete configuration or failed reconciliation; it does not make preceding successful updates globally atomic. Test deployment, actual enterprise model-configuration acceptance and production remain NOT_RUN. The frozenbde87019 candidate predates#521 and does not contain this change.

## Frozen release material is verified, not deployed

Frozenbde8701926707bf6c4618ff2d226d5ada0c7afc9 has successful native/frontend, APP/frontend-image and DocReader cloud workflows47548543701,47548551537 and47548559756. Independent verification checked downloaded ZIP digests, actual image configuration and every layer, source payloads,459 migration files, compiled APP revision and embedded frontend revision. Native and image APP builds use different Go patch versions and are not claimed byte-identical. See [material proof](evidence/bde87019-release-material-verification.json) and [image proof](evidence/bde87019-release-image-verification.json).

The test environment continues to run the uniformly deployed13d6f019 cohort. The latest bounded read-only observation in [resource evidence](evidence/batch176-deployment-admission.json) reports high sustained IO PSI; both existing stage/start guards reject added load. Memory and disk space are sufficient, MySQL3306 and the existing eight-container environment remain available. The source of physical disk pressure has not been conclusively attributed. No MySQL operation, new server build, candidate archive transfer, image load or service switch was performed for this candidate. Deployment is BLOCKED_HOST_IO_PRESSURE; production is NOT_RUN.

## Business quality remains bounded

The actual authorized nine-question/155-passage Top10 diagnostic is recorded in [174](174-authorized-top10-evidence-diagnostic.md). Comparing one saved ranking's first five and all ten results improves macro evidence recall0.8593 to0.9148 while reducing precision0.3556 to0.2111; complete-evidence questions remain7/9. This is a cutoff diagnostic, not a software-version A/B or answer-accuracy result. Two incomplete-evidence cases require further investigation. Business-owner question review, controlled version A/B, generated-answer/citation grades, actual provider costs and production acceptance remain NOT_RUN.

Ordinary document indexing strategy#523 is a separate candidate. Its baseline failures and candidate service/retriever race results have been verified privately, but final full CI and merge are not asserted at this checkpoint. Keyword-only indexing must not be described as globally zero-model-cost: summary, Wiki, question generation, tags and graph calls have separate controls. Existing cleanup must retain the full owned index-engine scope even when the write view is narrowed.
