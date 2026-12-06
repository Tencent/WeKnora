# preview

Frozen source: `bb8431d9c906371b325e2e71038877036375663b`. Source review only; no tests/server/model/deployment.

Only the following listed commits are counted. Consult coverage.json for other commits in this functional chain; they remain pending unless separately reviewed.

## 22. 80c7b2f2bd36db31dc81edfdcabc86d7b5cd9987 — ALREADY_PRESENT

fix(preview): support storage in sandboxed HTML artifacts

buildHtmlPreview inserts a standalone bootstrap before application scripts, preserving document prefix/source bytes; two per-frame Maps emulate localStorage/sessionStorage only when native access throws.

document-preview executes this rendered copy only for artifact source keys; knowledge/attachment HTML remains source text. The iframe has sandbox=allow-scripts without allow-same-origin. The in-memory storage is ephemeral and does not promise persistence or deny network egress.

Final source: `frontend/src/utils/htmlPreview.ts`, `frontend/src/components/document-preview.vue`.

Actual full diff: [22](../diffs/22-80c7b2f2bd36db31dc81edfdcabc86d7b5cd9987.diff).

## 23. eeaaa7f64cd27ef7b5ab64d44479b8ae71929819 — ALREADY_PRESENT

fix(preview): repair PptxGenJS slide masters so previews render

preparePptxPreview loads a JSZip copy, checks presentation slide count, and removes only missing and unreferenced slide-master overrides after scanning internal .rels with decoded OPC targets; referenced missing masters fail.

Caller checks source key/active state after asynchronous preparation, tracks expected slides, fails zero/partial rendered events, and clears state on cleanup. Stored/downloaded bytes are untouched. JSZip is a runtime dependency; xmldom is a test dependency. Package byte/decompression limits are not added by this fix.

Final source: `frontend/src/utils/pptxPreview.ts`, `frontend/src/components/document-preview.vue`, `frontend/package.json`.

Actual full diff: [23](../diffs/23-eeaaa7f64cd27ef7b5ab64d44479b8ae71929819.diff).
