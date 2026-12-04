# PDF repeated-image minimum page share

Upstream #5136: `3a42b5a0ac654c3f2fbe18452bd08abf4f88b037`. Both implementation and complete five-test module were inspected at final v0.9.1 `71c32af9273482e0dad013d0e3bea2f4d719516c`. Local functional baseline is `79daa1dbf439205008b51e5af159c70cd30dfd69`; candidate parent is documentation main `f601340747d74422eafc81b59416a2beb6a59d7d`.

## Source gap and decision

`docreader/parser/pdf_parser.py:_select_embedded_images` floors the configured fraction multiplied by the number of native-text pages. With five pages and a 50% threshold, an image on two pages is incorrectly rejected, although two out of five is below the threshold. Final upstream rounds the decimal product upward, keeping the existing minimum of two distinct pages. Decimal string arithmetic also respects exact configured fractional boundaries.

Decision: **MERGE** this bounded final fix into the existing selector. Preserve current raster extraction, soft-mask compositing, duplicate hashing, minimum dimensions/area, hard image cap, scanned-page routing and parser/source-locator behavior. No proto, schema, model, chunker, XLSX, Office guard or production configuration changes. Other upstream PDF streaming, numeric-table and glyph-height chains remain independently unaccepted; this is not a complete PDF parser replacement.

The upstream five-test module is imported unchanged. It tests odd page counts, decimal fractions, minimum two-page rule, same-page duplicates, real five-page PDF extraction, scanned pages and blank-page denominators. The native workflow reuses its existing locked environment and synthetic PDF generator; no model or external document is used.

## Validation and delivery state

Local Python syntax compilation and diff checks: PASS. Local full native PDF execution: **NOT_RUN**, because this host's default Python lacks PDFium; no replacement parser or dependency stub is treated as native success.

Existing DocReader CI now runs the same five tests on unchanged baseline and candidate using its installed real PDFium/Pillow environment. Baseline must exhibit the actual threshold and real-five-page parsing assertion failures with zero import/errors/skips; duplicate control must remain passing. Candidate runs all five three times with zero skips/failures, followed by the existing entire Python suite, Go gRPC/client tests and both DocReader image builds. Native cloud execution and exact-head full CI: pending at proposal creation; outcome is recorded by PR checks and uploaded evidence.

Test deployment, real authorized enterprise PDF/gallery/OCR acceptance, business quality/cost A/B and production: **NOT_RUN**. The fix neither reparses history nor rebuilds a production index. Historical images omitted by the old heuristic require targeted detection and separately authorized reparse; deploying the code alone cannot restore them.

Audit registration/count is pending accepted-source evidence and matrix refresh. No test-server operations or resource-admission change.
