# Embedding reuse: gateway and credential isolation

## Problem and decision

Upstream #4659 (`8c188986a510`) already has local equivalents for configured
dimension and KB-owner model lookup. Keep those implementations. The final
upstream name/endpoint/dimension key, also used locally, does not identify a
vector space when a gateway routes by headers, credentials or provider options.
Decision: ADAPT the identity, without introducing a second fanout framework.

Baseline: `b6c7c82c55d795247141bcadb93fd1ff5429477d`. Actual call sites:
`knowledgebase_search.go:ResolveEmbeddingModelKeys`,
`knowledgebase_search_storegroup.go:validateSameEmbeddingModel` and
`chat_pipeline/search.go` grouped query embedding. Permission checks, authorized
target snapshots, source-owner contexts, scheduling and result protocols remain
in their existing paths.

## Candidate behavior

Hash the existing `embedding.ConfigFromModel` mapping with SHA-256. Include
source, model, endpoint, credentials, provider, headers, extra options, dimension,
dimension override, truncation and spec override. JSON avoids delimiter collisions
and sorts map keys. Returned/logged keys contain neither raw configuration nor
credentials. Encoding errors return a generic diagnostic; the caller retains an
isolated owner/model fallback instead of sharing an unknown identity.

Exclude row ID and concurrency from the digest: equivalent rows can still reuse
one query embedding. Normalize empty option/header maps. Never mutate model rows,
instantiate providers, resolve secrets or perform model calls while grouping.
Wiki-only KBs retain the empty identity and no-embedding path.

WeKnoraCloud may fill signing credentials from tenant configuration at factory
time. Conservatively scope its identities by KB owner even if explicit model
credentials match. This can increase query calls across such tenants; it prevents
sharing across unknown tenant signing routes. Other equivalent configurations
retain cross-tenant reuse. Distinct ciphertext representations, trace-only
headers and equivalent-but-differently-written configuration may also split
groups. No claim is made that a config digest proves immutable provider weights
or an existing index revision. No index rebuild or model switch is performed.

## Verification and rollout status

The identical service regression file is installed on baseline and candidate in
`upstream-v091-embedding-identity.yml`. Baseline must fail four named behaviors
(routing, unresolved-owner, tenant signing fallback and unencodable configuration)
and pass compatible reuse; a build failure cannot satisfy those checks.
Candidate must pass all five three times with race detection, plus existing
dimension, fanout, raw HybridSearch validation, chat search and embedding tests.
All provider fixtures use fake services; no paid model or business data is used.

- Local pure identity tests: PASS, three repetitions.
- Local backend build (`./internal/application/service ./internal/handler`): PASS.
- Cloud baseline/candidate race: NOT_RUN until the workflow completes.
- Targeted real business A/B and query-cost impact: NOT_RUN.
- Test deployment, live web/Codex/Go MCP acceptance, production: NOT_RUN.

This patch does not complete cross-model evaluation cost budgets or Redis
fail-open remediation. Those remain separate tracked work.
