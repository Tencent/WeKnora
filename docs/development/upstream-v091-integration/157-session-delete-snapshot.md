# Owner-scoped session deletion snapshot

Frozen baseline: `221065525c6b3f67de36816db59d1f97eaf30b7a`. Adapt the conservative deletion seam from upstream #4510 without importing its shared-machine or root execution architecture.

The existing delete-all service continued into a broad owner/tenant soft delete even when enumeration failed. It also cleaned resources for an enumerated list, then deleted every currently matching row, including a conversation created after that list.

The candidate returns the enumeration error before cleanup or deletion, treats an empty list as no work, and passes only the captured IDs to the existing owner-and-tenant-scoped BatchDelete repository method. Existing history cleanup, retained artifact policy, host-directory protection, suggestions and provider snapshot reference checks remain in place. No repository framework, API protocol, model invocation or migration is added.

## Verification

The same test is copied onto frozen baseline and candidate. It uses actual SQLite and isolated PostgreSQL/ParadeDB repository SQL, with deterministic insertion immediately after enumeration. It covers list failure, a new conversation after a nonempty list, and a new conversation after an empty list. Other owners and tenants must survive, and a retained fork must keep its shared provider snapshot. The cloud workflow requires actual baseline row-loss failures and three candidate race passes for every case/backend; compilation failures or skipped PostgreSQL tests cannot satisfy it.

Independent review additionally identified a new capacity boundary: forwarding an unbounded snapshot to a single `IN` statement exceeds PostgreSQL's extended-protocol parameter limit. The repository now uses 500-ID windows inside one transaction, reapplying tenant and owner filters in every window and reporting zero committed rows after rollback. New actual database contracts supply 65,536 IDs with only four fixture rows, and inject a second-window failure to verify complete rollback. The identical frozen-baseline probe must reproduce both failures on SQLite and PostgreSQL before candidate race passes count. Earlier six-case evidence belongs to the original head and does not prove this later revision passed; exact new-head CI is required.

Windows native service-package execution is NOT_RUN because the existing DuckDB/MinGW ABI cannot link on this workstation. Final head `4f63cd49` passed all19 applicable CI checks (3 skipped) and merged as `4d437805`. [Exact-head CI](evidence/pr-499-acceptance.json) and [independently checked new database artifact](evidence/pr-499-window-database-artifact.json) prove all10 concrete baseline failures and three candidate passes per case; the earlier7b six-case receipt remains separate. Test deployment, actual user-flow acceptance and production deployment of this candidate are NOT_RUN. Existing test environment 1b811524 does not contain this change.

Cleanup remains best effort and is not a database/resource transaction. The existing browser-skill ForgetAll behavior after successful deletion remains unchanged; this patch promises the database snapshot boundary, not a redesign of all concurrent client caches or provider lifecycle operations. No live deletion request is used for acceptance.
