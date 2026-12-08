Wiki directory quality mitigation
================================

This change refreshes loaded directory metadata during generation without
resetting reader content or navigation state. Folder and statistics failures
are represented as unavailable, rather than a fabricated zero. Polling counts
continues if the heavier statistics request fails temporarily.

Taxonomy now plans paths without creating folders. New-page persistence creates
the directory chain inside the page transaction. Failed persistence rolls back
the new chain; concurrent writers reuse the unique sibling. Existing page
placement, including intentional root placement, is retained.

Migration 3062 records `origin` and `retain_empty`. Existing folders remain
`unknown` with retention enabled. Manual creation, renaming, moving directories,
and explicit page placement preserve retention intent. Automatic retract-chain
pruning skips unknown, manual, and retained folders, and preserves archived pages.
Recursive counts use the parent graph and reject corrupted references or cycles.
Link statistics aggregate in SQL instead of hydrating every page body on each poll.

Validation
----------

Run `python scripts/ops/wiki_quality_validate.py` for persistent local receipts.
Its Windows compiler adjustment is scoped to validation; an older MinGW without
DuckDB's required Windows libraries still needs Linux verification. The native
PostgreSQL concurrency test uses `WIKI_FOLDER_POSTGRES_DSN` against a disposable
test database, with a unique schema. Never point that test at production.

`wiki_quality_plan.py --audit audit.json --output inventory` exports an offline
dry-run inventory. It deliberately produces no deletion plan from empty counts
or inferred historical provenance. It does not implement production apply.

Incident connection adapters, business taxonomy, browser screenshots, detailed
receipts and the incident report remain in the internal evidence package. They
are excluded from public Git history.

Outstanding qualification
-------------------------

This mitigation does not change generation-source proof semantics. A separate
investigation found broad source proofs and automatic historical-page isolation;
shrinking those proofs requires complete tracing of actual model inputs and
transitive page dependencies. Historical proofs must not be narrowed by copying
only current `source_refs`, nor should source authorization be disabled.

Ordinary document refresh now uses the existing preserving-generation path:
unverified pages remain in the browser while generation reads exclude them.
Verified replacements retain page identity, placement and revision history.
Source changes and concurrent human edits still reject the replacement. This
prevents refresh admission from isolating a large set of published pages before
replacement succeeds; it does not narrow the actual dependency closure.

Automatic folder pruning rechecks origin and retention under a row lock shared
with generated folder materialization. A committed concurrent page write or
human retention change prevents pruning. Explicit folder deletion continues to
permit an empty folder to be removed by the user.

Full worker restart/cancellation, provider failure, prune/generation concurrency,
production data repair, deployment and full Personal MCP retrieval acceptance
remain separate release gates. This document does not claim those gates passed.
