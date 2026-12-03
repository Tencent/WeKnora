# PDF numeric rows, crop geometry and layout adaptation

Subsequent acceptance: merged with exact-head applicable CI and native before/after evidence. The candidate-time status below is retained as history; current delivery/explicit skips and NOT_RUN boundaries are recorded in [116](116-confluence-and-feishu-accepted-checkpoint.md).

Candidate implements the source gaps documented in review112: upstream #3228 `735eeb1f2db4a9fe7fec34aa0a961cbcc8da9f71`, #5222 `755669619637c2c2912320b12dff67ce0fa2a2a4` and #5149 `f124adc54742be8106348a7b12640aaff1f2b8c1`, checked against final v0.9.1. Functional baseline is `79daa1dbf439205008b51e5af159c70cd30dfd69`; candidate parent main is `2261efe036defc0c7a702113614c3e5a5f613776`.

## Resulting behavior

Adapt the complete folded numeric-row repair, not only its initial cleanup tweak: preserve ambiguous numeric body/edge values, table tails before captions, label/value rows and numeric kerning; use geometry table hints when selecting plain versus layout text. Retain the existing numeric multiset comparison and source-locator/protobuf path. Once hidden/off-page glyphs are proven filtered, do not select unfiltered plain content. Normalize crop corners and consistently combine tight horizontal word spacing with loose vertical font extents.

The final upstream layout exception path could still return raw plain text after `filtered=True`. This candidate fails that exceptional parse explicitly with `PDF layout failed after hidden/off-page text filtering`, preserving the source file for diagnosis; it does not publish a successful partial or unsafe fallback. Native regression injects a layout failure after actual PDFium filtering. General unfiltered layout failures retain the existing plain fallback. No page content is copied into the failure message. Alternative parser engines remain separate configurations and require their own validation; this is not a universal document-security guarantee.

Changes reuse the existing PDF parser and source blocks. No PDF streaming protocol, parser registry, model, chunker, XLSX row-aware mode, PRESERVE_PARSER_CHUNKS, Office encryption/IRM guard or database migration is replaced. #5136 image-threshold selection is a separate PR434; scanning/raw-image memory work remains separate. No historical reparse or production index rebuild is triggered.

## Evidence contract

Import the upstream router/source fixture regressions alongside the final source chain. Additionally run the exact same eight-test contract on unchanged baseline and candidate using real PDFium and generated PDF bytes. Require actual numeric/body, hidden/off-crop and mixed-height assertion failures on baseline, with ordinary source/locator positive control; errors/import failures/skips cannot count as reproduction. Candidate runs the eight tests three times and existing router/source-wire/embedded-image regressions. Existing full DocReader suite, Go client and both image builds also apply.

Local syntax compilation/diff checks: PASS. Native/cloud verification: NOT_RUN at proposal creation, requires uploaded exact-source CI evidence. Default local Python lacks PDFium, so no stubs are counted as a real parser run. Test deployment, authorized enterprise PDF/Wiki/Go MCP per-value/source acceptance, business quality/cost A/B and production: NOT_RUN. Source implementation is a candidate, not published business quality improvement; review counts are not incremented again for developing previously registered chains.
