# pipeline-errors

Frozen source: `bb8431d9c906371b325e2e71038877036375663b`. Source review only; no tests/server/model/deployment.

Only the following listed commits are counted. Consult coverage.json for other commits in this functional chain; they remain pending unless separately reviewed.

## 58. d951cb78d1329085f877dd256869b45a36aa6b7f — BETTER_LOCAL

fix(knowledge): stop pipeline errors from stranding rows in processing

Final handoff errors return for retry and mark a retryable span. Abort checks distinguish actual missing/deleting, cancellation, interrupted context and unreadable state; unreadable now stops for retry instead of continuing with a stale row. Vector store resolves before old chunk deletion and returns a retryable unavailable error.

Asynq RecoverMiddleware remains inside dead-letter callback middleware; Lite logic moved to sync_task_executor and calls CallRecovered before retry/final-failure hook. failKnowledgeAtEmbedding returns persistence failures instead of swallowing them. Reviewed the successor behavior for this commit; separate #3696 and the entire task-admission/source-ACL design remain unaudited here.

Final source: `internal/application/service/knowledge.go`, `internal/application/service/knowledge_post_process.go`, `internal/application/service/knowledge_process.go`, `internal/middleware/asynqdl/recover.go`, `internal/router/task.go`, `internal/router/sync_task_executor.go`.

Actual full diff: [58](../diffs/58-d951cb78d1329085f877dd256869b45a36aa6b7f.diff).
