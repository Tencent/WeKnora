# Do not create a compaction checkpoint for a canceled turn

The source batch identified a narrow gap after upstream `436d02fdf3865279df3ff3bc14a91057b56d0464`: stream-close cancellation returns an error, but Compact can swallow that error into a raw archive and return a degraded checkpoint. The actual AgentEngine.runCompaction caller can then reach saveContextCheckpoint. This does not prove that a production database accepted a canceled write; a context-aware sink may reject it. Preventing the checkpoint object from escaping is the correct earlier boundary.

Upstream final v0.9.1 (`71c32af9273482e0dad013d0e3bea2f4d719516c`) includes the final cancellation fix `a73c6648105b4827a532f86c2d8e7198e9f87a2a` (#5818). Its complete cancellation behavior is adapted without replacing the local compactor. Compact rejects canceled/deadline contexts before preparation, after preparation, after each summary phase and after applying the in-memory result. Both summary fallback paths return without constructing an archive after turn cancellation. A directly called streamSummary also refuses an already-expired context before opening the provider stream.

The local WithBackgroundModelUsage operation, prompt/session identity, physical-call governance and existing retry ceiling remain intact. Ordinary non-cancellation summary failures can still use the existing archive fallback. Existing summaries/history are not deleted or rewritten by this change. There are no new model calls, database migrations, task/queue operations or source permission changes.

The actual caller and checkpoint sink are unchanged. The new engine fixture uses a sink that deliberately ignores its context and verifies it receives no canceled checkpoint. This proves the boundary independently of a database cancellation implementation. It also verifies original messages are returned unchanged and cancellation cannot start another summary phase or retry. The existing successful/degraded checkpoint cases remain in the cloud regression scope.

## Validation state

The final upstream native cancellation fixture covers three phases: before compaction, during history summary and during live-turn-prefix summary. It is reused as a frozen-baseline/candidate behavior test. Additional tests cover an already-expired deadline before a provider stream and the real engine/sink boundary for all three phases. All model replies are local fixtures, not billed provider invocations or business acceptance.

Local gofumpt diff and git diff --check passed. The Windows baseline command produced no runtime assertion output during prolonged preparation and its exact task-owned process was stopped; its verdict is **NOT_RUN**, not an expected failure. The new Linux workflow requires the identical three upstream assertions to fail specifically on frozen main `7b26564355bb385e7baaa6a25b0cf476f45dbdc9`, then runs full compaction/token race suites three times and the existing engine checkpoint tests plus new cancellation sink cases three times. Cloud outcomes are **NOT_RUN** at preparation; no CI or behavior PASS is implied by adding the workflow.

This PR handles turn cancellation only. Later upstream first-output stall bounds, cumulative/split archive budget and incomplete finish-reason protection are separate source/development queue entries and are not claimed fixed here. No source audit count is added by this implementation document. Test deployment, real-client canceled-turn acceptance, physical billing/cost and production deployment are **NOT_RUN**. Running test environment remains a06c65e6.

## First cloud baseline and verifier correction

Run 47511364138 retained three actual frozen-baseline failures: each expected context.Canceled and received nil. The workflow itself failed because its verifier expected an older testify diagnostic sentence. The original JSONL and failure receipt are retained under evidence/. The corrected verifier checks the actual error for each named phase; it passed against that retained artifact. No test assertion or product code was relaxed. Candidate and engine race stages were not reached in this run and remain NOT_RUN pending the new head.

## Existing pre-call contract adaptation

The next Linux run 47512016449 passed the frozen-baseline verifier and all three new cancellation phases, but the complete compaction suite failed three repetitions of an older assertion expecting two model openings for an already-canceled context. Actual openings were zero. The old fixture now explicitly requires zero provider openings while retaining its context.Canceled/error checks; the independent in-flight cancellation cases continue to require exactly one or two openings. The failure events are retained under evidence/. No retry or checkpoint behavior is relaxed. Candidate and caller race verdicts remain pending the corrected head.

## Final cloud and merge receipt

Corrected head ab1f1525 passed Linux run47512451172: all three frozen-baseline defects reproduced, full compaction/token race x3 (177 test-pass events) and actual engine checkpoint boundary x3 (27 test-pass events), zero candidate/caller failure or skip events. These are event counts including subtests/repetitions, not unique test or business-case counts. Artifact15929696063 digest was verified. All applicable head CI finished18 SUCCESS/3 SKIP; #514 merged as fc59286a. Test deployment, actual-client cancellation, billing and production remain NOT_RUN. See evidence/compaction-cancel-linux-race-success.json and evidence/pr-514-acceptance.json. Earlier failures above remain historical evidence.
