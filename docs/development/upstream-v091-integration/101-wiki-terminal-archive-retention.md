# Retain terminal Wiki failures when archiving is unavailable

Baseline functional source: `839d26839ae0e451ede1dda6e5ed7933bc307f2a`.
Local prerequisite for the existing #4732 task-management/retained-recovery work;
not a new claim, queue or retry framework.

The ordinary terminal failure path settled an ingest subtask before archiving
and continued deleting its pending row after a dead-letter Insert error. Only
first-add personal documents retained the row in that case. A missing archive
repository also allowed ordinary pending work to disappear without history.

The candidate requires a durable failure archive before finalizing an ingest
slot or deleting a persisted pending operation. Archive errors and missing archive
repositories return an explicit settlement error and retain the pending row and
slot. Original payload, attempt, fail count and source-generation read fence
remain in the existing path; retracts never drain an ingest slot. Within-budget
failures still increment/release for existing retries. No model call or Wiki
page mutation is added; no failure history is deleted or rewritten as success.

The unchanged service tests inject unavailable/missing archives for ingest and
retract, then recover archive availability and check archive/settle/delete order,
original attempt and accumulated fail count. Existing release/delete error
controls are included. Cloud Linux must reproduce actual baseline assertion
failures with a passing within-budget control, then pass three race repetitions
and existing real PostgreSQL/ParadeDB selected-document/queue/progress contracts.

| Stage | Status |
| --- | --- |
| Candidate source | MERGED #424; main04e75eb4; final-head CI14 SUCCESS/3 SKIP |
| First local test compilation | FAIL: test used an incorrect interface name; corrected; not product evidence |
| Local unchanged-baseline native behavior | BLOCKED by existing Windows `-lrstrtmgr` link dependency; build FAIL retained, no behavior result claimed |
| Cloud same-test before/after, race, PostgreSQL | PASS: same baseline3 assertion FAIL/3controls PASS; candidate7 groups x3race=21PASS0skip; required isolated PostgreSQL/ParadeDB PASS |
| Test deployment / business retry / production | NOT_RUN |

This does not implement administrator terminal-retry controls, pause/cancel,
delegation or a new budget. It does not claim archive/settlement/delete are one
atomic transaction, solve a later DeleteByIDs failure, or prove all repeated
terminal settlement is idempotent. Existing claim ownership, generation/source
proofs, retained model results and unknown-outcome protections remain unchanged.
No production data, history, queue clearing, server or provider operation occurs.


Accepted source, material, retained first App CI failure /unchanged30 local race passes /full retry PASS and unconfirmed root cause are recorded in [102](102-wiki-archive-accepted-checkpoint.md).
