# Preserve exact facts during chat merge deduplication

Upstream #4719 (`0bd6cde1210306488cbb49e29a4fb3fc204b5557`) improves the old 85%
token-overlap heuristic but still permits up to 2% of a shorter passage's tokens
to disappear. Its final code also removes the lower-scored result even when
that result is longer and carries extra facts. This is insufficient for exact
specifications, test records and table values. Decision: ADAPT, not a direct
cherry-pick. Preserve the existing bounded retrieval/parent-slot framework.

Six unchanged public helper behavior tests actually FAIL on frozen main
`d26a52a2d89a17259e2ada25c5cacf8bcaf71f67`: unique specification numbers in a long
stem, reordered assignments/negation, case/heading/code/source distinctions,
higher-scored shorter evidence erasing longer facts, missing source-range proof
and missing citation identity after subsumption. These are synthetic regressions,
not real enterprise A/B or a general proof of factual equivalence.

## Candidate policy

- Initial/final dedup collapses repeated nonempty result IDs, retaining current
  order. It no longer treats lowercased, whitespace-collapsed bodies as equal;
  mA/MA, significant indentation, headings and independent sources survive.
- Partial overlap requires the same nonempty KB/document, chunk type, exact
  heading, description/custom context, raw chunk metadata, image evidence and
  source locators. Edited, expanded, invalid-range and pre-expanded citation
  bodies are retained. Reuse existing `chunkTrusted`, without a new permission
  or task framework.
- Verify case-sensitive text at the exact contained rune range. A matching word
  elsewhere, bag-of-words similarity, or configured tolerance is insufficient.
- Remove the contained candidate only if the retained evidence has at least its
  score. A better-ranked short passage cannot erase a longer fact-bearing one;
  retain both. Equal-body/equal-score ties retain original order.
- Reuse existing merged-child/image/source-locator handling and carry nested
  child IDs. Existing citation hydration can fetch every original source body.
  Rune conversion/trusted-length checks are cached once per result.

The existing overlap fixture that expected a high-scoring short string to erase
the longer string's unique `iota` is intentionally corrected to expect both.
The new six regression assertions are unchanged between baseline and candidate.
Authorization/source-refresh guards, merge provenance, physical model governors,
parent quotas, ranking scores and MCP protocols remain in existing paths.

## Practical limits and release conditions

This removes probabilistic body deduplication from the chat merge path. It may
retain more cross-document duplicates and increase prompt size/latency/cost;
existing bounded candidate pools and MMR remain, but they do not establish a
measured cost bound. Targeted business retrieval A/B and cost/token observation
are **required before deployment** of this quality change. No automatic model
calls, index rebuild, document reparse or server operation is introduced.

This is not a universal semantic-dedup engine. Agent tool-specific content
signatures and other consumers outside this chat merge path are not rewritten
without source/caller review. Raw Go Personal MCP retrieval and its existing
parent/source/authorization contracts remain intact; live MCP acceptance is
NOT_RUN. Independent original citations are retained instead of treated as
interchangeable evidence.

Local receipt: `evidence/fact-safe-dedup-before-after.json`. An initial local
candidate build failed on a leftover unused logger import; it was corrected and
the failed log retained. The final complete pipeline race result is recorded
separately: all 136 top-level tests PASS three times, including eight new
fact/source-evidence groups. Cloud CI repeats all six actual baseline assertion failures and the
complete candidate pipeline/source-merge/rerank regressions. Live web/Codex/MCP,
business A/B, actual prompt/cost impact, test deployment and production remain
NOT_RUN; no component result is described as business improvement.
