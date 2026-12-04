# Evaluation center: verifiable rerank outcomes

## Actual gap and candidate behavior

The native interactive pipeline deliberately preserves retrieval-order results
when loading or calling a reranker fails. The existing evaluator recorded that
successful pipeline return without persisting its RerankDiagnostics, so an
explicit rerank run could report scores for a fallback that never reranked.
The legacy metric hook also falls back to initial recall when the final rerank
list is empty. That is incorrect for a model-scored all-below-threshold result.

This candidate reuses the existing evaluator, diagnostics, metric engine and
PostgreSQL invocation receipts. It does not change interactive fallback policy:

- Explicit rerank mode pins the frozen model ID and validates the actual outcome.
  Model errors/unavailability, disabled/missing model, missing execution evidence
  with nonempty candidates and model mismatch cannot become successful scores.
- Scored threshold degradation/top-one policies remain observable valid outcomes.
  A scored empty final ranking contributes zero recall rather than initial hits.
  Honest empty recall is recorded separately as `rerank_skipped_no_candidates`;
  no model-execution diagnostic is invented, and the observation is reusable.
- Outcomes retain model identity, thresholds, counts and safe failure categories.
  The raw provider error is excluded; actual recalled/reranked evidence remains.
- Cached verified outcomes restore diagnostics without another model call.
  Historical completed receipts without the required evidence are retained and
  never repaired through automatic replay, index rebuilding or status rewriting.
- Retrieval-only modes use fixed fallback and do not score a fixed fallback as
  a generated model answer. RAG and legacy interactive execution remain separate.
- A server-owned immutable config flag identifies explicit rerank runs governed
  by this contract. Client overrides cannot disable it. A/B retains older history
  but declines unverified legacy rerank scores; other mode comparisons still work.

## Validation state

Local policy functions: five top-level groups, race enabled, three repetitions
PASS. Frontend comparison/component tests: 16 PASS; Vue types and service build
PASS. An initial additional fixture compile error from using a promoted field in
a struct literal was corrected and retained; it is not a behavior baseline FAIL.
The first cloud attempt also found a test-adapter type error: native PluginError
does not implement Go error. The adapter now unwraps its Err or returns a bounded
fixture failure. That compile failure is retained; it cannot satisfy any of the
seven required baseline contract assertions.

Full local Windows service-test linking remains BLOCKED by the existing DuckDB
`-lrstrtmgr` dependency. Cloud native PostgreSQL/SQLite integration is now PASS:
seven named baseline behavior FAILs on accepted source 413ec44; candidate 17
root groups x3 race PASS, including six new PostgreSQL parent groups x3.
#402 merged as 35035f1c, final head 16 SUCCESS / 3 SKIPPED. Original unrelated
Feishu deadline CI failure and its one successful rerun are retained separately.

See `evidence/evaluation-rerank-local.json`,
`evidence/evaluation-rerank-native-before-after.json`, `evidence/pr-402-acceptance.json`
and [80](80-accepted-rerank-native-checkpoint.md). The complete matrix is now
frozen at 35035f1c with seven existing source reviews revalidated. No new audit
completion is claimed, and no database migration is required.

## Remaining limits

This is an execution/metric contract, not completed enterprise A/B, answer or
citation accuracy evaluation, or a hard financial budget. Hybrid embedding
degradation still needs its own explicit evaluation diagnostic contract. Existing
Wiki/MCP/negative-case modes, physical per-call financial accounting and actual
business datasets remain incomplete. No paid provider request, test-server build,
deployment, business reparse/reindex, queue/history clearing or production change
is performed. Live web/Codex/MCP, business quality/cost and deployment are NOT_RUN.
