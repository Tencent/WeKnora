# ui-revert-chain

Frozen source: `bb8431d9c906371b325e2e71038877036375663b`. Source review only; no tests/server/model/deployment.

Only the following listed commits are counted. Consult coverage.json for other commits in this functional chain; they remain pending unless separately reviewed.

## 29. 42aceb17fba067aab7987a7a150f1da5024c4dfd — REJECT

fix(ui): distinguish file types and enlarge chat resource chips

The initial colored file badges and enlarged removable chat resource chips were explicitly reverted by 6f98ff80, including removal of file-type-colors.less and reversion of the remove button to a span.

Read both full opposing diffs and final affected sources: the extra getFileIcon/data-file-icon bindings and color mixin are absent; final Input-field still uses the span. Do not reapply the superseded presentation change just because its commit is ancestral.

Final source: `frontend/src/components/Input-field.vue`, `frontend/src/views/knowledge/components/DocumentCardView.vue`, `frontend/src/views/knowledge/components/DocumentListView.vue`.

Actual full diff: [29](../diffs/29-42aceb17fba067aab7987a7a150f1da5024c4dfd.diff).

## 30. 6f98ff80c3185679cc16f834faf42fc662770e68 — ALREADY_PRESENT

Revert "fix(ui): distinguish file types and enlarge chat resource chips"

The revert removes the colored badge stylesheet, icon bindings, chip size changes, and button-specific focus styles introduced by 42aceb17.

Final card/list components no longer import file-type-colors or use its data attribute; Input-field has the restored span remove control. Accessibility improvements in the reverted button are not delivered and should not be represented as present.

Final source: `frontend/src/components/Input-field.vue`, `frontend/src/views/knowledge/components/DocumentCardView.vue`, `frontend/src/views/knowledge/components/DocumentListView.vue`.

Actual full diff: [30](../diffs/30-6f98ff80c3185679cc16f834faf42fc662770e68.diff).
