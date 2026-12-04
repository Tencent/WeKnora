# Evaluation retrieval failure contract

The interactive search plugin intentionally falls back to keyword retrieval when
query embedding fails and returns useful partial results when another target
fails. Those policies must not silently turn an explicit Hybrid/Vector run into
a successful score for a different algorithm.

This candidate adds a server-owned, context-scoped required-search policy to the
existing evaluation invocation. It grants no access and starts no second search
engine or model retry. Native search rejects metadata/model resolution failures,
failed or empty query embeddings, and partial operational failures. The parallel
search wrapper also propagates errors instead of hiding them behind entity hits.
Interactive calls keep their existing fallback, and explicit BM25 still disables
vector matching without needing an embedding request.

New task configurations and observed receipts record this policy separately.
Cached observations without that proof remain retained but cannot be replayed as
verified results. A/B declines historical configurations lacking the contract.
Errors retain conservative unknown invocation settlement: no result deletion,
automatic replay, extra provider attempt, index rebuild or status rewriting.

Local native search regressions, including the existing interactive fallback
tests, PASS with race and three repetitions. Four comparison tests and Vue types
PASS. Native service build PASS. Full native evaluator integration now PASS in cloud PostgreSQL/SQLite: two named
baseline behavior FAILs plus BM25 positive control, candidate 20 root groups x3
race PASS. #403 merged at e7f7933e, final head 17 SUCCESS / 3 SKIPPED. See [82](82-accepted-search-and-source-checkpoint.md) and the archived native evidence.
The workflow requires two actual named baseline failures on previous Rerank source
3f400f81, then the candidate race suite; compilation errors do not qualify.

This contract is not proof of every backend's internal scoring behavior, complete
per-channel retrieval diagnostics, tenant/account-wide financial accounting or
business retrieval quality. Evaluation-corpus visibility/isolation still needs
separate end-to-end verification before private business corpus imports. Actual
enterprise A/B, live web/Codex/MCP, cost measurements, test deployment and production
remain NOT_RUN. No test-server operation or paid model request is performed.
