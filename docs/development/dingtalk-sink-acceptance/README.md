# B2C-DINGTALK-SINK-ACCEPTANCE

Implementation in progress against main `5a666bb407a944be02c949bd3918b853f36ef269`.
This is a development follow-up, not additional upstream review accounting or a runtime incident report.
The accepted 1242 review total is unchanged; PR555 connector validation/default-off upload fixes are already present and are not repeated here.

Ordinary source admission uses datasource-generation-fenced per-document receipts in the existing task_pending_ops table, committed atomically with a version-specific knowledge candidate and immutable dispatch.
A failed write/deletion retains the prior connector cursor while successful sibling admission survives restart without re-creating or re-dispatching it.
Old content is retired only after the candidate finishes parsing, by an independently recoverable receipt continuation.
DingTalk supplements deletion ownership from local source-bound rows, including candidates admitted before a mixed batch failed to checkpoint; this supplies no accepted upstream revision and preserves the connector's incomplete-scan/move guards.
Feishu staged admission and its authority protocol remain separate.

Validation is pending. Local Windows compilation reached linking but the installed MinGW lacks the DuckDB dependency `librstrtmgr`; this is not a test pass or a runtime baseline failure.
The bounded Linux workflow uses disposable PostgreSQL/SQLite and synthetic processing, without application servers or external models.
No deployment is part of this PR; Gallery follow-ups stay in the independent development queue.
