# PDF memory chain semantic review

Current revalidation: accepted main `53b950ea5f0d48a58e925c65af04e115fb1a065f`.
#439/#441 are accepted; #4562/#4715 are ALREADY_PRESENT in the matrix. Seven
changed source reviews were revalidated against actual unary/selection changes,
not counted again. Full inventory149REVIEWED/0STALE/1093PENDING; original853
queue146reviewed/707remaining. Combined main native492=479PASS/13 explicit
SKIP; no live large-document or production claim. #4664 remains PARTIAL and
requires enterprise adaptation. The frozen pre-candidate decisions follow.

Frozen accepted review source: `1c478caee431b34319bba7444718a045dc8eda4d`.
Final upstream: `71c32af9273482e0dad013d0e3bea2f4d719516c`.
This adds exactly two distinct semantic reviews, not a50–100 batch. Implementing
already-reviewed #4562 or revalidating changed parser blobs adds zero reviews.

| Upstream | Decision at frozen source | Actual gap and final dependency |
| --- | --- | --- |
| #4715 `14ca4824dd774c40208916cd51aad84ba24c1151` | MERGE; candidate #441 | Local selector retains heavy PIL candidates. Final metadata-only selection/redecode and explicit closure patch applies cleanly; extractor and complete upstream test module match final v0.9.1. SMask/gray/bitmap guards, size/share filtering, JPEG/source names and vertical order remain. Selected figures decode twice; CPU/real RSS NOT_RUN. |
| #4664 `9688748b73ffc34f507cdb20aeaff4e4377aa37c` | PARTIAL; ADAPT implementation required | Local ReadStream already sends one meta plus image frames, but parsing/rasterization materializes images before meta. Final adds parser-owned lazy images/temp-file cleanup,16-page PDFium batches,2x-worker bounded futures, cancellation/shutdown cleanup and nonstreaming parser fallback. Those paths are absent locally; transport streaming alone is not incremental rendering. |

Review consumed both full patches, final extractor/stream/service/facade and
test source, same-path successors, local facade/base parser/service/wire,
Go transport consumer and parser-defined chunk tests. Neither patch includes
a database migration or new runtime configuration. #4715's native candidate
six extraction tests have four baseline resource assertion failures and two
pixel/order/SMask controls;18 candidate passes across three repetitions,
related76PASS/3missing-reference-PDF SKIP and full476PASS/13 explicit SKIP.
Remaining applicable CI/acceptance status belongs to #441, not this review.

The final #4664 implementation cannot replace local ReadStream verbatim:
local `_parse_request` forwards `parser_semantic_chunk_max_chars`; wire
preparation preserves row-aware/PRESERVE_PARSER_CHUNKS and parsed segments,
UTF-safe content/offsets, source blocks and structured empty-parse metadata.
Final upstream's direct streamed file setup and header do not carry these
enterprise additions. URL/nonstreaming fallback must use the same protected
path; Office/IRM guards and Go parsed-chunk transport must survive adaptation.

The final resource design closes the iterator before deleting its owned temp
file, shuts workers down before releasing the render limiter, and allows
serial fallback only before any image has been emitted. Existing upstream
tests cover metadata-before-render, partial/unconsumed closure, real40-page
serial batching, bounded synthetic executor futures and unary compatibility.
Native execution of that streaming implementation here is NOT_RUN: no claim
that these tests or cancellation/temporary-file behavior passed locally.

Same-path later #3228/#5222/#5149 preserve text/geometry and #5136 modifies
selection share; reuse their accepted final behavior. #4972 adds per-image
source kinds for mixed PDFs and crosses Go knowledge processing, so it is a
separate end-to-end source-kind dependency, not automatically credited as
reviewed by reading its diff here. Current Go consumer retains every image
payload in `ReadResult.ImageRefs`; lazy server rendering alone cannot promise
bounded end-to-end resident memory. Transport count/order/malformed-frame
and partial-delivery checks must be part of any future streaming acceptance.

No new source discovery/OAuth/model call, replay/reparse/reindex, server
operation or production change occurred. Business fidelity/large-document
memory/latency, test deployment and production remain NOT_RUN. The requested
Wiki lifecycle, remaining evaluation modes/budgets and other source modules
continue independently; this memory chain does not complete those tracks.
