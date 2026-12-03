# Lazy PDF streaming adaptation

Accepted as #443. Exact final head, native before/after, full CI, accepted main and open deployment/business risks: [current checkpoint](126-accepted-parser-evaluation-and-release-checkpoint.md). Candidate-creation statements below are retained historical evidence.

Upstream #4664 `9688748b73ffc34f507cdb20aeaff4e4377aa37c` is already reviewed
PARTIAL; this candidate adds no new source-review count. Baseline main53b950ea
already contains final unary raw-JPEG and embedded-image selection fixes.

Reuse upstream lazy parser result/owned-source cleanup,16-page renderer
batches and2x-worker future window. Apply targeted facade/PDF/stream/test
changes, retaining local numeric/geometry/filtering and Decimal share fixes.
The three-way patch only conflicts at imports; retain both local Decimal and
upstream Iterator. Do not replace local service or parser wholesale.

Local ReadStream reuses `_parse_request` with an optional streamed file
facade, preserving semantic max-chars/override forwarding, URL/legacy facade
behavior, structured empty-document errors, UTF-safe wire content, preserved
chunks, segments and source blocks. Its outer finally closes the owned lazy
result on success, invalid preserved chunks, empty result, early generator
close or iteration failure. Unary protocol/behavior, Office/IRM/row-aware,
Go Personal MCP/source authorization and model/queue mechanisms are retained.
Proto changes are comments only, with no new wire fields or client change.

All upstream source assertions remain; service tests adapt only constructor/
cleanup calls to the existing local lifecycle. Identical new public tests use
real PDFs and no new streaming imports, allowing actual baseline assertions:
automatic/forced metadata must precede rendering, with unchanged unary output
as a positive control. Isolated cloud runs these on unchanged53b and candidate
three times, rejecting errors/skips. Existing stream/router/embedded/source,
parser-defined chunks, empty-result and facade tests remain applicable.

Four additional local wire contracts check exact row identity, leading zeros,
percentage, Unicode/source offsets and semantic-budget forwarding, plus
invalid/empty cleanup and legacy facade behavior. A real local gRPC server/
client cancellation contract gates the first native render, cancels and
observes server cancellation, then requires the owned temp PDF to disappear
without rendering remaining pages. This exercises RPC cancellation rather
than treating a synthetic executor as a live client. All are NOT_RUN until
native cloud results exist; local managed Python lacks PDFium.

| Delivery layer | Candidate creation status |
| --- | --- |
| Source | CANDIDATE; local syntax/diff PASS |
| Native cloud before/after, wire, cancellation, full CI | NOT_RUN |
| Test deployment | NOT_RUN |
| Enterprise PDF fidelity/RSS/latency | NOT_RUN |
| Production | NOT_RUN |

The server still prepares text/selected figures and retains original request
bytes during preparation. Metadata/base64 results are not constant-size; Go
still accumulates received images. Cancellation is cooperative with active
native renders and worker shutdown; this does not promise a hard deadline
for a stuck PDFium process. Temporary disk and process limits require genuine
large-document admission/benchmarking after server recovery. No model/provider
call, reparse/reindex, test-host container/build/service/data operation or
measured end-to-end memory claim occurs here. Mixed-PDF per-image source kinds
#4972 remains a separate source/Go pipeline dependency.
