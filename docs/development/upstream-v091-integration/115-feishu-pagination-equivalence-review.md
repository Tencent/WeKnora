# Feishu pagination equivalence and stronger local preservation

Frozen accepted source: `2d7c67e8114b58a427263edec15df71470604b44`. Final upstream: v0.9.1 `71c32af9273482e0dad013d0e3bea2f4d719516c`. This batch reviews four distinct commits through actual final source, tests and callers. No product code is changed or reimplemented.

| Upstream | Decision | Actual existing behavior |
|---|---|---|
| `d93888dcd94c88698189c869ae0fc94e83ea74a7` docx/bitable pagination | BETTER_LOCAL | Typed errors reject missing/repeated tokens and empty non-final content pages. Caps explicitly mark truncation; incomplete blocks do not fall back to export and incomplete tables do not publish. Upstream still silently terminates an empty non-final content page. |
| #5553 `8361597b6` Wiki continuation | ALREADY_PRESENT | Space/node readers reject missing/repeated continuation and discard the partial prefix on errors. No gain from copying different error wording. |
| #5554 `f120e8f22` Drive continuation | ALREADY_PRESENT | AllPages enforces a fresh next token and nil prefix on error; has_more=false is authoritative. Recursive partial discovery remains a separate contract. |
| #5555 `28a85a56e` Wiki token encoding | ALREADY_PRESENT | Existing QueryEscape preserves reserved page-token characters; parent-node encoding is present too. Actual HTTP decoding checks exact token identity. |

Reviewed existing `core/client.go`, `blocks.go`, `pagination.go`, `markdown.go: inlineTable`, `shared.go: FetchDocxWithBlocks` and native HTTP/stream fixtures. Existing implementation originates in local `ffc4854a4` rather than the final upstream patches. Typed completeness/truncation failures stay on the preservation path, with no acknowledgement, replacement or deletion. This does not change personal OAuth, daily synchronization permissions or source lineage.

Actual unchanged native validation: nine root groups, each three race repetitions,27 root PASS/237 total PASS events, zero failures/skips. Coverage includes six reader types, valid/final-empty/missing/repeated/empty continuations,403/429/500/timeout, escaped page/parent tokens, exact500-row boundary, content caps, incomplete table refusal and stream no-delete/no-checkpoint/old-cursor preservation. Another independent healthy source continues. [Receipt and original log hash](evidence/feishu-pagination-source-review-local.json).

The two public Wiki/Drive loops are not claimed to have a separately verified global hop cap for arbitrary fresh-token empty sequences. Personal-resource pagination, recursive partial enumeration, final deleted-resource error mapping, attachment sweeping and nested Drive shortcut fixes need their own evidence. Seeing those same-file successors does not count as completing their review.

No database migration or configuration is introduced by these four patches. No live Feishu request, model call, synchronization, task/cursor/data change or test-server operation was performed. Existing local/source tests are not business quality or live OAuth/permission acceptance; test deployment, real business and production remain NOT_RUN. Four new reviews add to the inventory only after registration/regeneration; no50–100 milestone is claimed.
