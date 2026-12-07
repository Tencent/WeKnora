# CSV GBK fidelity follow-up

The `019b117a7` production acceptance retained a real failure: the controlled GBK CSV preserved four ASCII-oriented checks but lost Chinese text. The builtin Go CSV converter passed raw bytes directly to `encoding/csv`, so successful parsing did not establish valid Unicode.

The converter now prefers valid UTF-8, strips a UTF-8 BOM, and otherwise streams GBK decoding through both CSV passes. It rejects malformed GBK instead of persisting decoder replacement characters. A UTF-8 BOM with invalid UTF-8, and UTF-16/UTF-32 BOMs, fail explicitly; these formats are not claimed supported. This fallback supports UTF-8 and GBK, not arbitrary encoding detection. Source bytes are unchanged. The existing Markdown budget counts decoded UTF-8 output, and cancellation, multiline rows, escaping and ragged-row limits remain in force.

Encoding failures use the existing durable terminal-failure policy: retain the original, persist failed state, and stop deterministic retries only after the save succeeds. Unknown/transient parser failures retain their existing retry policy.

Focused converter tests pass locally, including equality of UTF-8/GBK Chinese headers and values, identifiers, leading zeroes, percentages, multiline content and escaping; malformed/declaration-conflicting input; decoded-output budgets; and streaming cancellation. Full package validation requires CGO: disabling it cannot compile the existing `pg_query` dependency. The CSV cloud gate reproduces actual GBK corruption on the frozen deployed converter before testing the candidate and native terminal-state contracts. Runtime ingestion, PostgreSQL, web/MCP acceptance and any subsequent deployment must be recorded separately; source tests alone do not repair old corrupted chunks or establish production acceptance.

The previous 300-case repository-document draft is unchanged and remains unreviewed. The user has no separate question set or reviewer. Further business evaluation must use independently frozen authorized source material and evidence identities, disclose generated-question selection and review limitations, and distinguish source-verifiable retrieval measurements from answer quality. Rephrasing duplicate questions, synthetic development-document results, or model judgment cannot silently become 300 reviewed business cases.

The required native parser audit also reported newly published `RUSTSEC-2026-0649` and `RUSTSEC-2026-0650` against the retained `serde_json` 1.0.151 dependency. Cargo resolved the targeted patched version 1.0.157; only that package version and checksum changed in the native lockfile. The gate remains enabled and must validate the updated archive before release.

## 2026-12-08 frozen main and resource gate

PR [#561](https://github.com/suoak/WeKnora/pull/561) merged only after all 34 checks on `f3a797e4ad53641a3a688676ec03872c09c011cc` completed: 31 SUCCESS and three explicit SKIPPED. The frozen main candidate is **`c500ad9af0cf006d576e8da17db84421f997a191`**. Its complete Git tree equals the tested PR head; later unrelated main commits are excluded. Native CSV fidelity, decoded budgets/cancellation, durable encoding failure, transient retry contracts, PostgreSQL/SQLite and race checks are source/CI evidence, separate from runtime acceptance.

The existing cloud image workflows were dispatched once at this frozen main source: [APP/Frontend](https://github.com/suoak/WeKnora/actions/runs/47920073251), [DocReader](https://github.com/suoak/WeKnora/actions/runs/47920084693), and [MCP](https://github.com/suoak/WeKnora/actions/runs/47920096100). Artifact hashes, image configuration, every rootfs layer, actual APP binary metadata/hash, frontend bundle and packaged source bytes are recorded in the [patch state](evidence/gbk-patch-c500ad9af-state.json). OCI revision labels alone are insufficient evidence.

Runtime acceptance is **BLOCKED_RESOURCE_ADMISSION**. The sole existing eight-container test environment failed repeated fresh admission checks; host IO full avg10 rose from 38 to above 70, with the data disk near 98% busy. Existing service health and available memory do not override the IO gate. A bounded unprivileged observation did not identify the other-user workload, and existing noninteractive sudo was unavailable; attribution remains unknown. No other user's process, MySQL recovery, backup or business service was changed.

The previous UTF-8 and GBK control originals were downloaded read-only and exactly match their retained SHA256 hashes (`e05f5044…` / 75 bytes and `8071dfe1…` / 64 bytes). No candidate transfer, image load, queue fence, service replacement, targeted reparse or new fixture upload has started. Prepared scripts are not runtime passes. The required same-original CSV parsing/chunk/PostgreSQL/web/MCP/Codex checks, additional date/identifier/multiline/escaping controls, malformed-byte terminal state and candidate release remain unexecuted. Only recyclable authorized fixtures may be reparsed; no production-wide repair is authorized by these scripts.

Production remains **`019b117a7a91e8fa9c841be3f7c55c57de7f842e`**, Schema **3061 clean**, seven services running with zero restart/OOM at the fresh observation. GBK support is in main and is **not deployed or accepted in production**. There is no new migration or restore. Rollback must preserve new business data and must never restore an old database snapshot merely to revert this code-only patch. Formal source-review counts remain 1242 REVIEWED / 0 PENDING.

The [300-question and original-file report](business300-and-originals-progress.md) records separate `019b117a7` baseline observations. Its generated source-fact questions lack business adjudication; Hybrid/Rerank preserve their unknown physical calls, and document-format coverage remains partial. Those results are neither answer accuracy nor new GBK runtime acceptance.

Continuation starts by inspecting the saved journals and running the existing bounded admission check once:

```powershell
python E:/code/WeKnora/.git/check-test-host-readmission-current.py
python E:/AIData/Codex/knowhub-gbk-business-20261207/unified-c500ad9af/stage-status.py test
```

Only after admission actually recovers, reuse the already qualified local artifacts; no merge, cloud rebuild or artifact redownload is needed. Revalidate backup/configuration/rollback identities, stage and load each image once under admission, apply an owned-token queue pause and natural drain, and switch the existing test services. Then execute `csv-runtime-acceptance.py` and `csv-postgres-proof.py` from `E:/AIData/Codex/knowhub-gbk-business-20261207`, complete actual browser original-preview and Codex tool-body checks, and assess production release gates. Inspect every existing request journal before continuing; an unknown operation is never replayed. Production cutover and its Portal/Wiki/Codex/8443 checks remain conditional on the complete test result and all existing protections.
