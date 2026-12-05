# Batch167 retrieval/model and summary source review

## Batch167 source checkpoint

952 REVIEWED / full1242 pending290; original853 pending0. This batch adds13 first independent original-purpose reviews,23 original changed-path instances; all13 decisions are ALREADY_PRESENT for those original purposes. Existing939 records remain unchanged. Frozen source is f3b569df, final v0.9.1 is71c32af; primary files also match publication main7b265643, but this does not claim fresh review of all dependencies or existing records. Follow-up compaction/history/graph/table gaps remain explicitly queued. [Batch and limits](167-retrieval-model-source-review.md), [per-commit source evidence](evidence/batch167-source-coverage.json). Source-only; runtime/business/deployment PASS is not implied.


## Original-purpose coverage

The13 records combine the previously completed10-record source snapshot and three newly completed root source notes. This publication normalizes evidence only; it does not count a path/blob/patch-id comparison as semantic review. Original patches, actual local/final changed functions, native test bodies and caller/dependency/configuration seams were inspected as recorded per path. Existing records are not rewritten to current main.

Every record retains original parent/original/frozen local/final path maps including absent files, source function or non-function evidence, PR identity, substantive differences, dependencies, risks and runtime NOT_RUN. Static verification checked92 four-ref blob/null bindings and22 explicitly recorded supplemental dependency bindings. Frozen primary files also match7b265643; that identity check is not a semantic re-review of unchanged dependency modules.

ALREADY_PRESENT applies to each original narrow purpose. It does not declare every later v0.9.1 fix present. Preserve local execution/caller scope, Wiki snapshots/physical ledger, private debug-payload suppression, background model governor and Office/row-aware behavior.

| Original commit | PR | Original purpose | Decision | Original paths |
|---|---|---|---|---:|
| 5bf2ae1cc27aa555957dc1c258968c5b36246b26 |  | fix(faq): actually clean FAQ entry payloads before validation and storage | ALREADY_PRESENT | 2 |
| e3d52e83530126780696090d06fa0777160594cd | 2860 | fix(wiki): skip ambiguous single-Han auto-links (#2860) | ALREADY_PRESENT | 2 |
| 6da4b3acc73d95ac2dab44cf0ad91649e69c9fa0 |  | docs: link pgvector issues in retrieval engine guide | ALREADY_PRESENT | 1 |
| 1e4389bb218639b4e5e0ac02fd60aa675024bbb4 | 3418 | fix(wiki): clarify alias matching rules in deduplication prompt (#3418) | ALREADY_PRESENT | 1 |
| ef938f9114cc82e799c56b5bde2b3aca9bc3832c |  | fix(logger): keep LLM debug records inside their directory | ALREADY_PRESENT | 2 |
| df7e84eb302ba51897863eec340b51b259ee00f4 |  | fix(message): log why chat history indexing was skipped | ALREADY_PRESENT | 2 |
| 07a5af673ec551eec3fd8da0abc7b766d5d4d3d5 | 2859 | fix(graph): increase entity extraction output budget (#2859) | ALREADY_PRESENT | 2 |
| 436d02fdf3865279df3ff3bc14a91057b56d0464 |  | fix(compaction): 流因取消而关闭时不得当成空摘要成功返回 | ALREADY_PRESENT | 2 |
| d270a844ac7684ed6eeea7e0469f3f5e37aef8ca |  | fix: reject empty table-summary model responses | ALREADY_PRESENT | 2 |
| d528d1fc3ca60f331befe1ba8c0ce28962024bd3 |  | fix: skip table-summary tasks for missing documents | ALREADY_PRESENT | 2 |
| 675b06addcd76a9f9f0c515bcd6554008efc67d3 |  | test: consolidate table summary regressions | ALREADY_PRESENT | 2 |
| 2f2bcc7aa7e82dab0b29501c39869cce55f0d07f | 2582 | fix(suggestion): avoid echoing the current query (#2582) | ALREADY_PRESENT | 2 |
| dba9127558c3df160c8ff181e2a0a99172ae7c75 |  | docs(api): 补充模型复制接口说明 | ALREADY_PRESENT | 1 |

## Separate development queue

The following are real source differences identified by this batch, not implemented fixes or verified production incidents:

- Compactor stream-close cancellation is fixed, but the higher-level Compact path still needs cancellation barriers before accepting a degraded/raw archive and checkpoint. Sink cancellation may reject persistence; do not report a proven corrupt write without a behavior test.
- Chat-history skip diagnostics exist. Later fresh configuration rereads/locking before indexing or clearing require enterprise adaptation; preserve caller tenant and unknown paid-call handling, and do not claim a logging change closes stale configuration or orphan-index races.
- Empty table/column output rejection and orphan-document task handling exist. Thought-block validation differs; callers format raw Content, so merely adding StripThinkBlocks to a validator would not establish clean stored output. Truncated/numeric technical table fidelity needs a separate strict policy.
- Entity-extraction output ceiling8192 exists but does not ensure complete JSON or bounded billing. Authorized graph search-target resolution and provider-refusal/truncation behavior remain separate from that budget change.
- Exact current-question suggestion suppression exists, preserving the local model governor. Punctuation/space normalization can still conflate technical identifiers; no semantic dedup or full-count guarantee is claimed.
- The HNSW guide retains the issue attribution links but its old candidate-budget prose may lag code. Logger creation modes do not repair old directory/file permissions or prove symlink/Windows ACL safety.

No runtime tests, model calls, database operations, deployment, business quality improvement or production release were performed by this source publication. No development PR is needed for an already-present original capability. Follow-up implementations stay independent of the remaining290 source reviews.
