# B2C-DINGTALK-SINK-ACCEPTANCE

PR: https://github.com/suoak/WeKnora/pull/562. Native acceptance evidence is bound to production code `f9b02986a08a98822d038e36d18cf008384e0c17`. GitHub records the current packaging/check/merge status.
Baseline: `5a666bb407a944be02c949bd3918b853f36ef269`; current main `c500ad9af0cf006d576e8da17db84421f997a191` was merged into the branch.
This is a source-discovered development follow-up, not a production incident report or additional upstream review accounting. The completed 1242 count is unchanged. PR555 connector validation/default-off uploads and PR561 GBK behavior already exist on main and are not reimplemented here.

## Behavior

Ordinary non-Feishu item admission reserves tenant/KB/source/external identity under the owning sync generation and source lock. The version-specific knowledge candidate, immutable processing outbox and accepted receipt commit together in the existing `task_pending_ops` table; no schema migration is required.
Mixed batches continue admitting siblings but retain the previous connector cursor if any write/deletion remains unaccepted. A retry reads each accepted receipt and never recreates or re-dispatches its model task. Unknown lookups stop admission.

Old accepted documents remain while replacements are queued, parsing or failed. An independent receipt recovery scan retires the exact old ID only after the candidate completes, then promotes the candidate metadata. This continuation survives the originating sync execution ending. Cleanup failure retains the accepted continuation.
Deletion journals persist the exact target before deletion, retry soft-deleted rows after hard-delete failure, and reconcile missing targets after lost acknowledgements. Every target is tenant/KB/source bound. DingTalk adds local sink ownership to its fetch baseline with an empty upstream revision, so admitted first-time documents remain discoverable for deletion even when a mixed batch never checkpointed. Existing incomplete-scope and cross-selection move guards still decide whether deletion is justified.

File bodies, URL and file-URL imports use durable admission. Feishu staged authority/receipts and its dispatch envelope checks remain separate. An ordinary worker left at `processing`, or returning an unconfirmed processing error, enters `attention`; a sync retry cannot replay an unknown physical model outcome.

## Validation

`validation.json` binds evidence to exact source, run and artifact hashes; `native-case-results.json` lists the individual native results. [Native run 47952828343](https://github.com/suoak/WeKnora/actions/runs/47952828343) passed completely: baseline regressions failed on both disposable SQLite and PostgreSQL as expected, candidate lifecycle/concurrency/unknown-outcome fixtures passed under race x3, and existing datasource/connector regressions passed. No candidate test was skipped. The candidate run contains 75 named test passes and the regression run 139.

Earlier jobs failed on obsolete fake contracts, a PG concurrent-delivery fixture that incorrectly expected lock-busy rejection to succeed immediately, and an unrelated Feishu test selection requiring vector. Those failures were corrected and are retained in history rather than presented as green. Final packaging also wraps one test assertion to satisfy the 120-column lint rule; it changes no production logic.

No test/production server or external model was used. Local package vet passed; Windows runtime tests could not complete through the installed DuckDB/MinGW linker, and slow follow-up linking was stopped. The Linux fixture workflow provides bounded native database/race evidence.

## Limits and release

Accepted sync work means durable processing ownership, not that model output is already complete. Candidates may appear alongside the old version before retirement; retirement is asynchronous. Terminal/unknown model outcomes require explicit per-document reconciliation and retain the old accepted version. URL-only identities without an upstream change stamp cannot detect a changed page at the same URL, matching the existing connector limitation. Ordinary `ReplacesSubtree` is held before mutation until child reconciliation is durable; source search confirms that only the existing Feishu connector currently sets that flag, and its behavior is unchanged. Receipts use existing JSON storage and source serialization; deployment should monitor pending/attention growth.

`development-queue.json` records these boundaries and the independent release queue. Gallery work remains in its prior separate queue. Nothing is deployed by this PR.
