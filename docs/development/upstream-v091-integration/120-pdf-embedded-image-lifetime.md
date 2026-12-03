# Embedded PDF image selection lifetime

Accepted [#441](https://github.com/suoak/WeKnora/pull/441), head
`59271f2c6a8102899f09588cacc467d707910de3`, merged main
`53b950ea5f0d48a58e925c65af04e115fb1a065f`:10CI SUCCESS/3 SKIP.
Native extraction baseline4 actual resource assertions fail/2 controls PASS;
candidate6x3=18PASS/0SKIP, related76PASS/3missing-PDF SKIP and full476PASS/
13 explicit SKIP. Actual tested source `38a5349dc0718fb5f4a5349b8b2e5d08b1334cfd`
matches all4 candidate file blobs. Accepted merge preserves the exact extractor
and3 other files; whole parser blob also includes439's independent unary fix.
Combined accepted main53b runs492 native tests:479PASS/13 explicit SKIP,
including both new memory contracts. [Candidate/source proof](evidence/pdf-embedded-image-lifetime-native.json),
[exact-head CI](evidence/pr-441-acceptance.json),
[combined main proof](evidence/pdf-memory-combined-main-native.json).
No deployment, real enterprise image/RSS/latency or production acceptance.

The candidate-creation snapshot below is retained as history.

Upstream [#4715](https://github.com/Tencent/WeKnora/pull/4715), commit
`14ca4824dd774c40208916cd51aad84ba24c1151`, is a separate resource fix from
#4562's unary raw JPEG encoding and #4664's lazy renderer/stream cleanup.
Baseline is accepted main `1c478caee431b34319bba7444718a045dc8eda4d`.

The current `_extract_embedded_images` accumulates decoded PIL images for
every candidate before selection; rejected images and error paths lack
explicit image closure. The candidate applies the exact upstream source and
test patch. Its final v0.9.1 extractor function and complete embedded-image
test module are identical. Source/call-chain review includes candidate
enumeration, area/hash/repetition selection, existing SMask composition and
PDFium bitmap lifetime, selected object lookup, conversion/resize/JPEG,
page/image finally blocks, top-to-bottom ordering and routing references.

Candidate metadata keeps `(page, object index, y)` rather than decoded pixels.
Each selection-pass image closes immediately; only selected figures reopen
for encoding, and images/pages close on hashing or JPEG failures. Existing
thresholds, figure names, y placement, raw fallback, SMask/gray behavior and
geometry filtering remain in place. It changes no protocol/schema/config,
Office or Excel path, tenant/source permissions, ingestion queue or models.

The unchanged final upstream six-test extraction class runs on baseline and
candidate. Four baseline resource assertions must fail while same-page
pixel/order and SMask controls pass. Candidate runs three times without skips,
then existing whole router/embedded-image/locator regressions run. Full native
DocReader and numeric/filtering CI remain applicable. No test-host load or
new provider call is added.

| Delivery layer | Status at candidate creation |
| --- | --- |
| Source | CANDIDATE; exact upstream/final function/test equality and syntax/diff checks PASS |
| Native cloud CI | NOT_RUN |
| Test deployment | NOT_RUN |
| Real business image fidelity/memory/latency | NOT_RUN |
| Production | NOT_RUN |

Metadata and base64 response size still grow with document size. Selected
images decode twice and large-document CPU/latency is not measured. This is
not all streamed-PDF memory work, a constant-RSS guarantee or a universal
image/geometry security claim. No current source-audit total is inflated:
the new semantic review will be registered with its frozen accepted-source
snapshot, source blobs and actual evidence after candidate validation.
