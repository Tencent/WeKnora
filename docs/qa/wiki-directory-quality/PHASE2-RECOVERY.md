# Source compensation and MCP coverage

This document describes the recovery implementation, not a claim that production
compensation or acceptance has finished. Private source inventories, model request
identifiers, bodies and backups remain outside Git.

## Source recovery

`cmd/wiki-recovery-audit` takes a PostgreSQL read-only, repeatable-read snapshot of
the canonical eligible sources, page provenance and generation receipts. Generation
validity and published/completed-source readiness are separate from caller access.
A generated receipt is reusable only when its actual inputs, source fence, page
snapshot and saved result all still match. Direct citations alone are insufficient.

`cmd/wiki-source-recover` previews one existing, unclaimed ingest operation and its
original source/attempt. Apply requires the exact preview snapshot and an absolute
private backup directory. It writes an exclusive, synced backup before persisting a
plan or enqueuing a delivery. It never directly completes a source, decrements its
counter, removes the original operation or grants access.

The default model admission budget is zero. A reviewed budget of at most 16 calls
is enforced by a database row lock and durable physical-call admissions. Unresolved
admissions consume budget across worker restarts. Increasing the cap of an existing
stage shares its existing consumption. Changed page/proof/source stages require a
fresh review; they are not an automatic grant for more calls.

Recoveries run one source at a time, retain their identity through contention waits,
and do not fan out into a whole-library follow-up. They preserve native finalize
work for a separately observed convergence pass. Task acknowledgement does not
establish source completion: inspect original operation, source state/counter,
finalize work, checkpoints and physical-call outcomes together.

Reused results still pass ordinary generation guards:

- An unchanged pipeline summary can be reused only with its complete current proof
  and default content instructions, preserving protected table content.
- An already committed contribution can be acknowledged only when the saved page
  and actual model inputs match and its current complete proof verifies. This does
  not restore old text or re-sign a proof.
- A complete recovered Map plan records the actual transitive inputs and model,
  prompt, instructions and manual intent. It is saved before Reduce, so a budget
  stop or worker restart need not repeat successful extraction. Changed inputs or
  manual edits invalidate reuse.
- An uncertain identical physical request remains blocked even after an unrelated
  source epoch changes. Inspect the original provider request and persisted result
  before considering a genuinely changed request.

Per-delivery audit receipts distinguish applied ingest, budget deferral, unresolved
model result and unfinished work. They record reuse and durable call/token counts;
unknown usage stays unknown. They explicitly do not assert MCP coverage.

When a source Map attempt stops before a model call, its private audit also keeps
bounded stage/reason codes for model identity, plan identity, manual intent and
saved-plan lookup. These diagnostics exclude error bodies and provider responses;
they do not change retry eligibility, budgets or business completion.

## Bounded MCP traversal

Index and literal search support an optional cursor for one explicit knowledge
base (`knowledge_base_id`, or one entry in search's `knowledge_base_ids`). A cursor
request uses offset zero. Each request examines at most 200 candidates; the existing
20,000-page scope bound remains. SQLite and unsupported compositions retain their
previous bounded behavior.

Cursors are authenticated and encrypted, expire after 15 minutes, and bind to the
current semantic caller authority, selected sources, query and library. Continuation
also requires unchanged document/Wiki epochs, proof rows and connector bindings.
Normal API-key last-used writes do not invalidate semantic authority. A changed
snapshot requires restarting without the cursor. A first request racing generation
may return individually verified results with `restart_required`, without claiming
stable or complete coverage.

`partial_reasons` reports coarse verification failures without unavailable source
identifiers or candidate counts. Verification omissions survive to the end of a
cursor chain; finishing traversal cannot turn an unverifiable historical page into
a verified one. Read retains its complete source-version, access and body guards.
Failed output revalidation does not return an assembled body.

## Operator sequence and rollback

1. Freeze and deduplicate the source/attempt cohort. Record production/main versions,
   SQL/Redis/worker/checkpoint state and provider outcomes. Back up reusable caches
   without changing their TTL or keys.
2. Run the native read-only audit. Classify each source and retain all unresolved
   evidence. Do not substitute an identically titled source for a deleted source.
3. Deploy the tested application before enqueuing a recovery-plan payload. The old
   application does not understand its durable budget protocol.
4. Preview one source, inspect its snapshot, and apply a zero-budget reuse pass when
   useful. Reconcile its durable receipt and actual postconditions before increasing
   a cap or proceeding to another source. Never blindly repeat an unknown enqueue
   acknowledgement; inspect its stable task ID first.

   After a diagnosed fix, `-rearm-archived-task` can restore one exact archived
   delivery only when its existing plan still has a zero model-call budget and
   no physical-call records. Preview binds the source snapshot and complete
   archived task, and apply backs up both before using native Asynq recovery.
   Active tasks, paid plans, changed snapshots and mismatched payloads are
   rejected. The source operation, counters and plan budget remain unchanged;
   an unknown Redis acknowledgement requires inspection rather than replay.

   If SQL committed a plan but Redis never accepted its stable trigger,
   `-rearm-missing-trigger` previews and repairs that exact missing delivery.
   It requires an unchanged existing plan and budget, the original unclaimed
   source operation, the same reviewed snapshot, confirmed Redis absence and
   zero physical-call records for the plan. It rechecks under the plan lock
   and enqueues the same stable ID with no automatic retry. It cannot repair
   an uninspectable queue, replay a paid or uncertain call, or increase a cap.
5. Converge native finalize/retract work, then audit every original cohort member and
   reconcile SQL, Redis, workers and physical calls. Verify MCP index, search and read
   through both protocol and real clients; retain partial where proof is unavailable.
6. Repeat all-library directory dry-run using the current safety predicate. Unknown
   origin and conservatively migrated retention flags are not proof of AI origin or
   explicit user intent. No zero-count-only deletion is allowed.

Before rolling back the application, stop new recovery admissions and quiesce the
relevant queues using the existing release drain procedure. Reconcile active workers
and unknown physical requests. Preserve and isolate outstanding recovery-plan
deliveries, including contention successors, so the older application cannot consume
payloads whose budget it does not enforce. Retain their SQL plans and audit records;
do not delete business work or mark it completed. Restore the prior image/configuration
only after this is verified. Keep the additive ledger indexes on rollback.
Indexes introduced in migrations 3063/3064 use separate concurrent statements to
keep the physical ledger writable. Verify both indexes are valid and the schema is
3064/clean before enabling recovery deliveries. An interrupted build requires
inspection; never force a dirty migration successful. The previous application can
retain these additive indexes on rollback; avoid a reverse migration during recovery.

Backups support inspection and a separately verified restoration, not blind replacement
of newer source bodies, pages, revisions or provenance.
