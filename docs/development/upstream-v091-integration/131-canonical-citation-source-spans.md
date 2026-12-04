# Preserve canonical Unicode citation source spans

Upstream #4560 ec6325313fc078c936d93e0d2e6f258147c68725, finalv0.9.1.
Python source-locator improvements do not imply the webpage matches composed
and decomposed text. Current sourceLocator/tableSource lose combining marks
or fail canonical accent/Hangul matches. Reuse all five final source/test files
without changing their blobs: grapheme/canonical normalization plus original
UTF-16 start/end spans, with the final no-Intl.Segmenter normalization fallback.
Accented text remains distinct from its unaccented form; duplicate/numerical
ambiguity remains rejected. Existing callers keep norm/pos, additive endPos
preserves complete marks in tables and paragraph highlights.

Read actual document-preview callers and table matching consumers; source
locator schema, backend extraction, permissions, original files, stored chunks
and Go Personal MCP protocol are unchanged. This only repairs webpage quote
matching; live end-to-end original/MCP navigation still needs acceptance.
No migration, model inference, reparse/reindex or test-server operation.

Same29 source/table/compatibility contracts before/after: baseline22PASS and
7 actual assertions FAIL, candidate29PASS0skip. The7 failures are canonical
accent equivalence, original UTF-16 ranges, canonical and table matching with
and without Intl.Segmenter, and table-cell combining-mark spans. Six new VM
compatibility tests execute the actual transpiled modules under both API
conditions without mutating global Intl. Five candidate source/test blobs
match finalv0.9.1 exactly; no weaker local substitute for upstream contracts.

Local type check PASS; full frontend suite and cloud CI pending at candidate
creation. Initial unpatched20-test control run is retained separately and is
not substituted for the same-contract baseline. Test deployment, true webpage/
business source fidelity and production remain NOT_RUN. This is not a claim
that frontend UTF-16 offsets and backend rune offsets are interchangeable.
Source-audit registration follows evidence and counts #4560 once; #4544 Go
alignment indexing and #5409 display-math citation block handling are separate
observed source gaps, not included or claimed completed by this PR.
