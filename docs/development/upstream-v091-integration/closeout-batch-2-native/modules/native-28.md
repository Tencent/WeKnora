# Native continuation 28

Frozen source: bb8431d9c906371b325e2e71038877036375663b

9d67a0eb4d8375e32cd7b936f479cfc09d2394db — ALREADY_PRESENT

Complete 643-line actual diff read, including repository and task tests. Final knowledgeBaseService injects wikiRepo, defers cleanup before queue cleanup on every decoded task return path, uses an independent detached timeout, and promotes Wiki failures over nil/SkipRetry so cleanup retries. Four repository methods constrain tenant_id AND knowledge_base_id and guard empty KB IDs. Pages, folders and issues soft-delete; revision snapshots physically delete for a fully deleted KB.

Final ProcessKBDelete retains later protected legacy cleanup before ordinary vector deletion, resolves vector ownership before ordinary chunk deletion and preserves retryable failures. Those branches still pass through deferred Wiki cleanup. cleanupWikiForKnowledgeBase attempts all four methods with errors.Join. Container registers both Wiki repository and knowledgeBase service constructors. This commit concerns complete-KB teardown; it does not remove history during ordinary manual Wiki edits/reverts.

SQL operations across four tables are sequential and retryable, not a single transaction. Nil repo is intentionally a test compatibility no-op. Queue payload trust is not established merely by tenant predicates. No deletion, test server or database was executed.
