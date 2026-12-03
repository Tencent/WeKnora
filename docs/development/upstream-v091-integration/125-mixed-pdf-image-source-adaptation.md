# Mixed PDF image source adaptation

Accepted as #444. Exact final head, native before/after, full CI, accepted main and open deployment/business risks: [current checkpoint](126-accepted-parser-evaluation-and-release-checkpoint.md). Candidate-creation statements below are retained historical evidence.

Upstream #4972 `2bc713be516a4d89348fa4a56d7c286fd72b5f06` adds an exact
reference-to-source mapping across PDF parsing and Go image tasks. The current
document-wide `scanned_pdf` fallback misclassifies native figures when the
same document also contains a scanned page. Keep the fallback for old parsers,
while forwarding known per-image `pdf_text_layer`/`scanned_pdf` kinds.

The candidate reuses the targeted final PDF metadata patch and all four
upstream real-PDF unary/stream RPC assertions. Tests adapt only local service
lifecycle and an independent generated scan fixture. JPEG hashes, Markdown
and source blocks must remain identical across unary/stream, while mixed,
native-only, forced-scan and vector-clip source identity remains visible.

Go adapts to the existing OCR/caption/attribute worker. Eight cases exercise
the real fan-out, exact Unicode OriginalRef lookup, partial/missing/empty/
malformed metadata and unknown-kind fallback, owner/tenant/knowledge/KB/
locator/index preservation, unchanged task count and the actual OCR prompt
consumer. Unknown mapping kinds retain the document-wide source rather than
changing prompts. Existing caption/custom-instruction, orphan and chunk-owner
controls remain required. No real model call is performed by these fixtures.

Local source review confirms upstream image-vector worker/test fixtures are
absent here. Do not import tests that rely on nonexistent `indexImageVector`
or claim image-vector embedding completed. This fixes existing OCR source
identity without adding tasks, changing model/dimension or enabling new
knowledge-base vector settings. Physical-call/unknown-result behavior and
existing enqueue/counter/policy/attempt handling remain unchanged.

The isolated cloud workflow requires identical baseline9639 contracts:
Python four tests with three actual metadata failures and a forced-scan
positive control; Go two actual mixed/missing-entry failures with six fallback
controls. Candidate Python repeats three times, Go source/control tests repeat
three times with race detection; errors/skips cannot count as baseline
behavior. Existing full DocReader/native image and backend CI remain applicable.

| Delivery layer | Candidate creation status |
| --- | --- |
| Source | CANDIDATE; syntax/diff, Go vet and120-column checks PASS |
| Native behavior/cloud CI | NOT_RUN |
| Test deployment | NOT_RUN |
| Real business OCR/quality/cost | NOT_RUN |
| Production | NOT_RUN |

No migration, protocol, permission, model catalog, reparse/reindex, test-server
or business-source operation. Existing historical documents are not silently
rewritten. Later quality inspection should target verified mixed PDFs with
native figures/vector clips and scan pages; if original per-image metadata
was not retained, mark NEEDS_SOURCE_REVIEW and inspect the authorized original.
Do not infer correct per-image type from the old document-wide flag or launch
a full-library rebuild. Source audit registration and its single distinct
upstream count follow the frozen accepted source/evidence, not this candidate.
Earlier stable9639 release materials exclude this change and unmerged lazy
streaming; keep separate source identities until later qualified releases.
