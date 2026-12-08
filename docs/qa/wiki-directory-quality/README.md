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
or inferred historical provenance.

`go build ./cmd/wiki-folder-quality` builds the PostgreSQL governance tool.
Supply its connection through `PGURL`, never a password in process arguments.
`-mode audit -output plan.json` records only proven AI leaf candidates.
`-mode apply -plan plan.json -output backup.json` rechecks exact row snapshots,
retention, all non-deleted pages (including archived pages), children, current
tenant/KB state, persistent operations and unfinished generation checkpoints.
The tool takes the folder row locks used by ordinary generation and writes and
fsyncs a private backup before soft deletion. Sources, pages and revisions are
never changed. Reapplying the same plan is a no-op. Directory chains require a
new audit after each leaf pass; a parent is never inferred safe from a count.
`-mode restore -plan backup.json -output before-restore.json` restores only the
exact tombstones created by that operation, with unchanged row fields and a
valid parent. Concurrent edits and sibling conflicts fail closed. Restoring
again is a no-op. Retain backup files even if a commit acknowledgement is lost.

Incident connection adapters, business taxonomy, browser screenshots, detailed
receipts and the incident report remain in the internal evidence package. They
are excluded from public Git history.

Outstanding qualification
-------------------------

Generation now records a server-owned input closure per map and reduce operation.
It includes original document inputs and the full sealed source closure of every
read page, including lightweight title/alias and summary projections. Projections
are checked against the sealed full row before use. Reductions merge all map
closures. Link maintenance starts a separate closure per page, while derived
backlinks retain the exact content seal. Shared title, summary and identity
caches carry the input snapshot together with the cached value, so cache hits
inherit that closure too. Untraced legacy paths keep the conservative full
selection. The full authority and input-change fence remains
unchanged. Historical proofs are never narrowed by copying `source_refs` or
re-signing old text; only newly generated verified outputs receive a traced seal.

Ordinary document refresh now uses the existing preserving-generation path:
unverified pages remain in the browser while generation reads exclude them.
Verified replacements retain page identity, placement and revision history.
Source changes and concurrent human edits still reject the replacement. This
prevents refresh admission from isolating a large set of published pages before
replacement succeeds. Persisted output proofs use their traced closure while
unrelated documents remain part of the in-flight conservative authority fence.

Ordinary batches exclude old single-source page inputs that also depend on
another batch's finalizing source. Completed documents and the batch's own
verified source IDs remain available. Shared pages keep their complete proofs
and co-source contributions; source reads retain their original authority.
Excluded old pages remain available in the browser but do not enter the new
prompt. This input isolation does not enqueue unrelated historical contributors.
Completed transitive inputs retain their proofs, and the full write fence still
rejects concurrent source changes.

Map's previous-slug and identity projections additionally use an intersected
page scope, retaining the original proof guard. Broad shared-page metadata
cannot contaminate an entire document's extraction; Reduce still reads the
original shared page and inherits its full proof when actually merging it.

Automatic folder pruning rechecks origin and retention under a row lock shared
with generated folder materialization. A committed concurrent page write or
human retention change prevents pruning. Explicit folder deletion continues to
permit an empty folder to be removed by the user.

Full worker restart/cancellation, provider failure, prune/generation concurrency,
production data repair, deployment and full Personal MCP retrieval acceptance
remain separate release gates. This document does not claim those gates passed.
