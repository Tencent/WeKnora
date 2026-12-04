# Accepted PDF raw JPEG release

Accepted [#439](https://github.com/suoak/WeKnora/pull/439), head
`0bb9722ffa1fc1320331f52242aed3da3c5cee4a`, merged main
`c68da90a4545d565362bcd213fb888e8bb3cb9d9`:10 CI SUCCESS/3 SKIP.
Same native baseline contract2 actual assertion failures; candidate2x3=6PASS,
zero errors/skips. Existing native router/image/locator regression72PASS/3
missing-PDF SKIP; full DocReader474PASS/13 explicit SKIP and Go client PASS.
Actual tested source `90702664cfbda9b565fc527bbb9cf3b5e046e400` matches all6
changed file blobs in head and accepted merge.
[Native logs/source/skips proof](evidence/pdf-raw-image-lifetime-native.json),
[exact-head CI receipt](evidence/pr-439-acceptance.json). Test deployment,
real large-document RSS/fidelity/latency, business and production NOT_RUN.

The following candidate-creation snapshot is retained as history.

Upstream [#4562](https://github.com/Tencent/WeKnora/pull/4562),
commit `b581f95217364241be4690db3e28d54c2895dc91`, is already semantically reviewed.
This implementation adds no completed source-review count. Baseline is accepted
main `1c478caee431b34319bba7444718a045dc8eda4d` (functional PDF source #435).

The exact upstream parser/test patch applies to the existing two unary scanned
encoding paths. Its helper is unchanged in final v0.9.1 `71c32af`; #4664's lazy
streaming path and #4715's embedded-image selection remain independent work,
not claimed implemented by this patch. It does not replace the local parser,
change routing/geometry/source blocks, modify the protocol or trigger reparse.

The lifetime contract uses real three-page image-only PDFs and real JPEG
rendering, replacing only the returned byte buffers with weak-referenceable
bytearrays. It checks exact decoded JPEG hashes, ordering, Markdown references,
page count and source page locators, then checks that a previous raw JPEG is
dead before the next page is encoded. Plain function replacements intentionally
avoid mocks retaining image arguments. Both automatic and forced-scanned public
entry points run the same assertions on baseline and candidate; errors/skips
cannot count as the expected baseline assertion failures.

| Delivery layer | Status at candidate creation |
| --- | --- |
| Source | CANDIDATE; exact upstream patch, local syntax/diff checks PASS |
| Native/cloud CI | NOT_RUN at candidate creation; required before merge |
| Test deployment | NOT_RUN; server resource admission not granted |
| Real large-document/business memory and fidelity | NOT_RUN |
| Production | NOT_RUN |

Local managed Python3.10 lacks PDFium; syntax compilation is not native
verification. The new isolated cloud workflow retains identical baseline and
candidate logs plus structured results and the actual tested source SHA; it
also runs existing router/embedded-image/locator regressions. Full DocReader
and existing numeric/filtering CI remain applicable. Any absent reference
fixture skips must remain explicit.

This removes redundant raw references progressively during unary response
encoding. It does not make a whole-document unary response constant-memory:
all rendered pages still exist before encoding and all base64 images remain
in the final response. No measured RSS/latency/enterprise quality improvement
is claimed. No model calls, schema migration, server change, data deletion,
index rebuild, source-permission or Wiki recovery change occurs.
