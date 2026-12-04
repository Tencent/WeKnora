# PDF and Confluence source-chain review

Frozen functional source: `79daa1dbf439205008b51e5af159c70cd30dfd69`. Final upstream: `71c32af9273482e0dad013d0e3bea2f4d719516c`. Six newly registered semantic decisions cover actual implementation, callers, native tests and absence of migrations; they do not mean six shipped features. Per-commit SHA, local/final blobs, paths, dependency/risk/test status and candidate PR are retained in `semantic-reviews.json` and regenerated matrix.

Follow-up at accepted3afc: #434 now implements #5136, so its current registry decision is ALREADY_PRESENT. #435 develops the three existing PARTIAL numeric/geometry reviews, with native evidence but pending full CI/merge. The table below preserves the original79daa source-review decisions, not a claim that those candidates were already accepted at that pin. See113 for delivery states.

| Upstream | Decision at frozen main | Verified difference and disposition |
|---|---|---|
| #5431 `ff016ebf3` | ADAPT | Failed full refresh loses page ownership. Candidate #433 retains prior ownership with an unrefreshed version through the existing stream; old assertion actually fails, local114 connector groups x3 race pass; cloud native also passed, full CI pending. |
| #3228 `735eeb1f2` | PARTIAL | Existing numeric multiset guard is useful but does not protect all table row identity or numeric cleanup. Adapt final table hints/kerning/row fallback together with hidden/off-page filtering metadata; implementation NOT_RUN. |
| #5222 `755669619` | PARTIAL | Existing PageGeometry normalizes crop bounds; glyph extraction does not. Preserve displayed locator geometry and adapt router filtering with #3228; four lines alone do not prove full PDF fidelity. Implementation NOT_RUN. |
| #5149 `f124adc54` | PARTIAL | Existing locator line grouping uses loose boxes, layout does not. Final tight-horizontal/loose-vertical rule must retain word gaps, source offsets and older PDFium fallback. Implementation NOT_RUN. |
| #5136 `3a42b5a0a` | MERGE | Minimum repeated-image fraction needs decimal ceiling. Candidate #434 imports unchanged native five-test module and bounded arithmetic fix; native/cloud CI pending. |
| #4562 `b581f9521` | MERGE | Both scanned encoding paths retain raw JPEG mappings while copying to base64. Final destructive pop helper releases each raw page and preserves sorted page names; native/memory verification and implementation NOT_RUN. |

Final `_page_chars`, `_page_line_boxes`, `_extract_layout_text`, `_should_prefer_plain`, table hints, numeric row helpers, render/encode paths, image selector and related native fixtures were inspected against current code. #3228 already contains later repair commits folded into its upstream PR; its final semantics matter more than a matching title. Geometry must not silently restore hidden text, reorder numeric cells, join separate values, or treat a multiset equality as complete table fidelity.

Upstream Confluence #4549 PAT, #4795 tables and #4953 attachments were also re-read against current code and the existing registry: these were already reviewed. They add **zero** completion counts. Existing table preservation stays; missing PAT/independent attachments still need enterprise adaptation preserving builtin-account redirects, source scope, lineage, Office guards and fenced acknowledgement. #5431 does not silently import the later attachment or per-item-ingest frameworks.

PDF streaming/proto #4664 and bounded embedded-image selection #4715 were inspected for dependency boundaries but are **not** registered as completed semantic reviews in this batch: their full transport/selection/test chains still need review. No count is credited merely for seeing their filenames.

This batch adds six reviews, not the requested50–100 milestone. Original queue remains incomplete. Source development, CI, test deployment, real business acceptance and production must remain separate. No model calls, test-server changes, history reparsing or index rebuild occurred; actual knowledge quality/cost improvements remain NOT_RUN until business validation.
