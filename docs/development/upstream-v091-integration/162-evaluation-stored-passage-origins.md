# Evaluation stored passage origins

The versioned JSONL library retains complete source records, but indexing previously projected only passage text. Per-question recall therefore could not bind an actual persisted chunk UUID back to its original passage ID, declared source and version. This change reuses the existing dataset library, knowledge creation, run lease and exact indexing receipt; it introduces no migration, new evaluation engine or provider retry.

For center-owned versioned datasets, validate the full corpus before indexing and attach namespaced origin metadata to each actual passage chunk. Retain a single manifest in the existing index(-1) receipt, binding run, tenant, isolated KB, document, immutable dataset reference, arbitrary passage ID, actual chunk UUID, declared citation and both input/stored content hashes. Existing passage trimming is reported explicitly as `trim-space-v1`; a stored hash is not described as original-byte fidelity. Include unrelated distractors as well as gold passages.

Each search/rerank/citation rank retains a resolution status and manifest-entry reference. Resolve only matching chunk/document/KB identities, body hash and actual chunk metadata. Expanded, rewritten, missing, foreign and unbound bodies remain explicitly unresolved. Copy results for receipt serialization and remove only the duplicated origin payload from that copy, preserving other raw JSON values. Physical chunk metadata and runtime search results remain unchanged. Bound source metadata before indexing under a 2MiB manifest budget; this does not remove the existing generic4MiB outcome ceiling or guarantee every possible pipeline result fits it.

The administrator analysis UI displays declared source/version/hash and binding status, preserving the rank slots. It checks dataset, tenant, run, question item, document and KB identities before using an entry. Manifest state survives same-run pagination and is cleared across run/authorization changes. Sources are escaped text, not automatically fetched links. Declared evidence is not a source-access grant, an original-system verification or an answer-citation accuracy score.

Restart uses confirmed index/question receipts. Old confirmed receipts without a manifest remain usable without fabricated origins or automatic rebuilding. Unknown indexing outcomes and mismatched retained manifests refuse replay. The corpus remains subject to #504 isolation and the existing physical-call governance.

Validation at candidate preparation:

- Changed-source Go lint: PASS,0 issues. Earlier timeout and three line-width findings were corrected; logs retained privately.
- Dataset package tests: PASS, three repetitions. Evaluation frontend analysis/center tests:40 PASS,0 FAIL,0 SKIP.
- Actual SQL corpus/chunk completion and restart contracts added for SQLite and isolated PostgreSQL under race detection; cloud runtime **NOT_RUN** until the new workflow completes. The index sink and returned search results are deterministic fixtures, so this is not native BM25 ranking, live model execution or business A/B.
- Contract covers complete distractor corpus, actual persisted metadata/UUID bindings, one-time manifest retention, confirmed restart reuse, unknown-result no replay, foreign manifest refusal and old-receipt compatibility. Helper tests cover duplicate text/different sources, honest whitespace transformation, changed/disabled rows, large metadata and precise raw JSON preservation.
- Test deployment, live UI/source output, private-business data, retrieval quality/cost changes and production acceptance: **NOT_RUN**. Existing real-business300, Wiki/MCP evaluation mode and answer-citation/permission grading gaps are not declared completed by this feature.

No test-server build, extra container/database, source-system request, model call, MySQL operation or production release was performed for this candidate.
