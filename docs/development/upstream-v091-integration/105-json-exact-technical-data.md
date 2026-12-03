# JSON technical-data fidelity: final #4436 / #4933 chain

Accepted #428, main `4d3461feea6fcba1c1884de8a0d18bd4a74ddc18`, final head
`806578914d4059f9d55fefff9ec4fa80606ef3c0`. It follows the earlier functional
`04e75eb497dac29cbe358147bccc3555c5b5ee49` and documentation baseline
`9d5bd9636317cf97ff1f8ffb3234fb2dcef02f55`.

Actual source inspection found `json.Unmarshal` into `interface{}` still routes
numbers through float64. The converter therefore cannot preserve long numeric
IDs, decimal trailing zeroes or exponent spelling. Its formatter also applies
HTML escapes to literal technical comparisons, and `canSplitDict` only looks one
single-key level down. These are missing implementations, independent of the
local CSV safeguards and XLSX row-aware pipeline.

Reuse the complete final upstream converter changes:

| Upstream | Commit | Candidate action |
|---|---|---|
| #4436 | `e2a58ea3cbfa28f24b828ebc1a721a12fbcf41a1` | UseNumber and non-HTML-escaping JSON encoding consistently for sizing and output |
| #4933 | `67a19c685a86ab45459623c20f3ec7b7da2bfe54` | Iteratively look through single-key wrappers to a genuinely splittable dictionary |

The full v0.8.0–v0.9.1 converter history was checked: invalid-JSON admission
#3360 and removal of unused private helpers are earlier dependencies, and #4933
is the last converter change. No migration or configuration addition is needed.
`SimpleFormatReader.Read` retains its JSON path and the existing upload validation.
No XLSX/Office/CSV parser, chunker, source locator or embedding model is replaced.

The same four contracts run on frozen source and candidate. Three are the exact
final upstream behavior tests for long IDs/number spelling, recursive splitting
and `<`, `>` and `&`; one exercises a four-level wrapper with 40 distinct records,
path retention, valid JSON blocks and unchanged per-record numeric spelling.
Cloud validation requires all four baseline assertions to fail and three race
repetitions of the complete native converter package, including existing CSV
expansion and JSON-invalid-input controls. Skipped tests are recorded separately.

| Stage | Status |
|---|---|
| Local initial native attempt | FAIL: Windows stack-protector link dependency, no behavior evidence |
| Local unchanged-contract baseline with existing CGO link flag | Four actual assertion FAILs, no compilation failure |
| Candidate JSON contracts | All four x3 race PASS |
| Initial complete local converter regression | FAIL: two existing MinerU SSRF assertions inherit a test-only loopback whitelist in repetitions 2/3; 524 root PASS, three malformed-PDF fallback SKIP |
| Partial fixture cleanup attempt | FAIL: four Markdown-image fixtures still changed ENV without restoring the lazy cache |
| Complete regression after all six fixture sites use cache cleanup | Local and Linux each528rootPASS/3 malformed-PDF fallback SKIP, zero failures, three race repetitions |
| Cloud CI / merge | MERGED #428;11 SUCCESS/3 SKIP; exact seven changed-file blobs match tested and accepted source |
| Test deployment / real business parsing / production | NOT_RUN |

Semantic JSON paths remain protected, but the converter's 1536-byte target is an
approximation, not a model tokenizer guarantee. This does not claim that JSON
array-to-indexed-object formatting is byte-for-byte reproduction, nor that a
single intrinsically oversized scalar can always fit. Downstream complete-input
token budgets remain governed by the existing fidelity handling.

Historical quality checks should target JSON documents parsed before the fix
that contain integers above 2^53, precision-sensitive decimals/exponents,
comparison/markup text or deeply nested wrapped records. Identify the original
document and parser version, compare affected leaf values with the retained
source, and schedule only confirmed affected documents for authorized targeted
reparse. No bulk rebuild or production task has been dispatched.

The complete repeated parser run exposed a separate fixture isolation defect:
`allowLocalhost` and the keep-URL test reset and populate the lazy whitelist but
restore only ENV afterward. Add cache cleanup ordered after ENV restoration,
using the existing `ResetSSRFWhitelistForTest`. Keep every private-endpoint
rejection assertion and all production SSRF code unchanged. The original full
run remains a failed run, not a blanket PASS for the parser package.
The first cleanup fixed the two HTML sites but missed the four Markdown-image
sites; its unchanged two negative-test failures are also retained. Those four
now reuse the same cleanup-aware fixture. No rejection assertion is removed or
relaxed, and no production whitelist setting is modified.

The main-compatibility merge preserved both independent progress records; it had
no product-code conflict. Its final exact source completed native before/after,
full backend, native AnyDoc and applicable image/startup checks. Original failed
runs and all actual source/file hashes remain in [native proof](evidence/json-fidelity-native-before-after.json)
and [final-head CI receipt](evidence/pr-428-acceptance.json). None of the skipped
malformed-PDF fallback executions is recorded as passed.

The independently frozen5e809bc2 material/image jobs predate this merge and
exclude #428. A deployment containing JSON fixes requires a corresponding
accepted source and consistent APP/Worker version. No business document has been
reparsed or deployed as a result of source/CI acceptance.
