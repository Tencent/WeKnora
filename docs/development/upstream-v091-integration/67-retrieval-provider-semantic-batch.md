# Retrieval and provider final-chain semantic review: 50 commits

Frozen source: `d26a52a2d89a17259e2ada25c5cacf8bcaf71f67`; final upstream:
`71c32af9273482e0dad013d0e3bea2f4d719516c`. Recomputed all four intervals,
merge-base, ancestry and stable patch IDs. Counts remain 1,242 non-merge commits:
387 ancestry, 2 equivalent patches and the original 853 semantic queue.

This batch adds **50** actual source reviews. Together with the previous 71,
there are **121 REVIEWED, 0 STALE, 1121 PENDING**. In the original 853 queue,
118 are now reviewed and **735 remain**; three other reviewed ancestry commits
are not deducted again. Eight changed previous reviews were revalidated, not
counted as new. Decisions are source conclusions, not 50 implemented features.

Every full upstream commit, PR where present, final/local source blob, decision,
difference, dependency, risk and validation status is recorded in
`semantic-reviews.json` and the generated matrix. The per-group actual source,
test and caller inspection evidence is
[semantic-batch03-source-review.json](evidence/semantic-batch03-source-review.json).
New provider/backend tests described there are **NOT_RUN** unless explicitly
linked to an actual accepted local implementation.

| Final behavior chain | Commits covered | Decision and relevant limit |
|---|---:|---|
| Qdrant copy cursor, acknowledgement, collection race, missing vectors and exact names | 6 | MERGE selected functions/tests; final code removes the arbitrary 10,000-page cap. Random clone IDs do not prove restart idempotency. |
| SQLite batch failures, index writes, delete atomicity and empty keyword leg | 4 | ADAPT enterprise-authorized storage; empty keyword fix already merged #390. Healthy partial batch writes are not all-or-nothing transactions. |
| Elasticsearch 7/8 per-item bulk errors | 1 | MERGE bounded error summaries; HTTP 200 can contain failed rows, successful rows remain written. |
| Doris response bounds | 1 | ADAPT 1 MiB cap and UTF-8 preview helper; source error body/privacy and unknown write outcome still matter. |
| Milvus mapped-ID copy windows | 1 | ADAPT; final tests do not prove arbitrary multiple-source-row cardinality or restart idempotency. |
| Weaviate mapped copy and independent source identity | 2 | ADAPT; preserve body IDs and PATCH metadata. Final copy still has per-item errors/forced-enable/random-ID weaknesses. |
| Retrieval, RRF/MMR, metadata, diagnostics, partial results, eligibility and raw body cap | 12 | Existing canonical eligibility and parent slots are stronger; do not replace them. Fact preservation and explicit partial-result contracts require adaptation. |
| Runtime legacy reasoning, empty assistant content and Anthropic request compatibility | 4 | MERGE narrow request/catalog fixes; keep local deterministic DNS harness, enterprise catalog and explicit overrides. |
| Gemini input accounting, finish reasons and nullable schemas | 3 | MERGE final logic; token totals are reported usage, not a hard monetary budget or universal schema validator. |
| Responses refusal, incomplete calls and terminal call recovery | 3 | MERGE complete chain; preserve existing Agent refusal to execute length-truncated calls and physical-call receipts. |
| Ollama completion, availability race, tool identities and VLM precision | 8 | MERGE/ADAPT; retain local scoped OCR, bounded known-truncated retry and source controls. Numeric native IDs and repeated frames need explicit policy. |
| Completions index-less calls, typed content and DSML recovery | 5 | MERGE typed content; ADAPT missing-index reconciliation and complete three-commit DSML chain with bounded capture and existing tool validation. |

## Enterprise gaps found by actual source inspection

1. Final upstream #4719 allows up to 2% unique tokens to disappear when
   deduplicating a shorter passage. A unique specification number in a long
   passage can satisfy that threshold. Do not equate this with exact fact
   retention. Current local broad overlap removal also needs a stricter guard.
2. #4659 dimension/owner lookup already exists locally. Name/endpoint/dimension
   alone does not separate gateway routes, credentials, provider options or
   input truncation. Candidate [#391](https://github.com/suoak/WeKnora/pull/391)
   extends the existing identity; it is not counted as merged in this baseline.
3. Final composite retrieval keeps healthy legs but downstream WARN-then-nil
   loses explicit degradation. Adapt to existing enterprise partial markers,
   cancellation and MCP response contracts, rather than hiding errors.
4. Several alternate stores return success after partial clone/bulk operations.
   Source hashes and final tests reveal gaps that commit titles do not capture.
   None of these stores is enabled or rebuilt by this review.
5. DSML recovery has useful all-or-nothing syntax/declared-tool guards but adds
   unbounded whole-stream buffers and cannot prove that arbitrary prose examples
   are intended actions. It does not grant tool authorization or request replay.

## Eight existing reviews revalidated

Read the actual `b8067ee6..d26a52a2` diffs for changed splitter, strategy, heading,
process/create, preview and Wiki UI paths. #387 now enforces complete approximate
input budgets while retaining title, headers, technical values and source spans.
Parent/child source mapping occurs after final context budget enforcement;
synthetic prefixes prevent unsafe tiny-chunk coalescing. Preserved parser rows
are validated intact before model resolution or old index deletion. Failed state
persistence remains retryable; cancellation and superseded-source guards remain.

Preview retains the detected-language meaning of `size_tokens_approx`, adding
separate configured full-input estimates, title cost and explicit
`tokenizer_validation=not_verified`. Impossible context remains intact and
blocked. #389 repairs localization and adds a busy guard to the existing
UUID/timestamp-protected review action. Directory totals, authorization, source
proof, historical Wiki and retention semantics remain in their original paths.
The #5181/#5444 decisions now reflect the stronger local merged implementation.
Actual model tokenizer and enterprise structured-document acceptance remain
**NOT_RUN**.

## Merged delivery evidence and remaining acceptance

| Local PR | Merge SHA | Exact final-head checks |
|---|---|---|
| #387 full-input Token budget fidelity | `3cf7b968e36ddb095874316b067d728ba72b0797` | 28 SUCCESS, 3 SKIPPED |
| #388 previous eight model reviews and delivery evidence | `97076286cddea3b6b5077634830af253de0db57c` | 5 SUCCESS, 3 SKIPPED |
| #389 Wiki policy/review localization | `b6c7c82c55d795247141bcadb93fd1ff5429477d` | 9 SUCCESS, 3 SKIPPED |
| #390 empty SQLite keyword leg | `d26a52a2d89a17259e2ada25c5cacf8bcaf71f67` | 12 SUCCESS, 3 SKIPPED |

Machine-readable accepted head/merge/check evidence: `evidence/pr-387-acceptance.json`
through `evidence/pr-390-acceptance.json`. Token baseline's original eight
assertions remain preserved and fail before adaptation, then pass with candidate
race checks. SQLite has two actual baseline behavior failures and complete native
SQLite/FTS5/vec0 candidate regression success. Neither is real business A/B.

No test-server builds, deployments, extra databases, service switching, cleanup,
MySQL recovery/data/backup/volume operations were performed. Test deployment,
real business A/B, live web/Codex/Go MCP acceptance, actual cost changes and
production release remain **NOT_RUN**. Evaluation MVP's Wiki/MCP modes,
specialized permission/no-answer/citation metrics, global monetary budgets and
the remaining Wiki/P1 work continue independently of server availability.
