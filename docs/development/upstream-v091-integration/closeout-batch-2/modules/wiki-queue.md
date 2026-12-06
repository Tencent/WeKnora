# wiki-queue

Frozen source: `bb8431d9c906371b325e2e71038877036375663b`. Source review only; no tests/server/model/deployment.

Only the following listed commits are counted. Consult coverage.json for other commits in this functional chain; they remain pending unless separately reviewed.

## 53. 13d0b9f94a7e92971e22925d6d51a6ac7030ec81 — ALREADY_PRESENT

fix(queue): order ClaimBatch by fail_count so retries cannot starve new work (#3444)

PeekBatch and ClaimBatch retain fail_count-then-id priority. Postgres chooses a per-key anchor via ROW_NUMBER then SKIP LOCKED; SQLite groups eligible keys by MIN(fail_count), MIN(id). Existing fresh-claim exclusion remains whole-key.

Final claimBatch adds explicit knowledge selection and still claims exact eligible IDs. requeueFailedOps increments and releases without resetting fail_count. Least-failed priority prevents retry heads blocking new work; it does not guarantee finite retry delay under endless fresh arrivals, and the SQLite aggregate tie-break is not an identical lexicographic anchor construction.

Final source: `internal/application/repository/task_queue.go`, `internal/application/service/wiki_ingest.go`.

Actual full diff: [53](../diffs/53-13d0b9f94a7e92971e22925d6d51a6ac7030ec81.diff).

## 57. af3ac25bc1370c6cbfdef92917cd6d713bdfa527 — BETTER_LOCAL

fix(wiki): release documents a stranded wiki queue holds in finalizing

Unavailable Wiki handling now calls DrainUnclaimedAndRelease: delete pending ingest and decrement/promote document finalizing slots occur in one DB transaction; failed settlement rolls the deletion back. Freshly claimed sibling keys are excluded whole and retract ops remain.

ProcessWikiIngest calls release for disabled Wiki/missing synthesis model/terminal model resolution. Housekeeping re-arms held KB triggers with per-KB threshold and preserves pending language. finalizeSubtask decrements under count>0 and promotes only finalizing with count=0. This fixes the original delete-then-independent-settlement gap; it is not a blanket certification of all later pipeline commits.

Final source: `internal/application/repository/task_queue.go`, `internal/application/repository/knowledge.go`, `internal/application/service/wiki_ingest.go`, `internal/application/service/wiki_ingest_batch.go`, `internal/application/service/knowledge_housekeeping.go`.

Actual full diff: [57](../diffs/57-af3ac25bc1370c6cbfdef92917cd6d713bdfa527.diff).
