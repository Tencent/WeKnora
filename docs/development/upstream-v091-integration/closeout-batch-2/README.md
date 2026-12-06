# Closeout batch 2 — incomplete independent source review

Frozen source: `bb8431d9c906371b325e2e71038877036375663b`.
Upstream final tag v0.9.1: `71c32af9273482e0dad013d0e3bea2f4d719516c`.
Historical inventory baseline: `221065525c6b3f67de36816db59d1f97eaf30b7a`.

**41 of 90 assigned commits have complete actual-diff review and a bounded final-source/caller conclusion. 49 remain unfinished. This is not a 90/90 closeout.** The raw diffs of all 90 were saved for reproducibility; merely saving or scanning them is not counted as review. There are no overlaps with audit-1 or audit-3, and none of these 90 has an existing semantic-review entry. The historical 972 entries were neither modified nor automatically revalidated.

The dispatch asked for all 90. This delivery does not fulfill that complete scope: the remaining large sandbox/resource-access/security, memory/datasource/MCP/retrieval/plugin, broad UI, documentation and successor pipeline commits have not all received exhaustive diff plus final caller and boundary inspection. They must remain pending, even where ancestry or neighboring reviewed code suggests presence. `unfinished-commits.json` enumerates every one; no inferred review count is added for them.

## Additive deliverables

- `semantic-review-fragment.json`: existing ledger schema, **only 41 newly reviewed commit keys**, with frozen local blobs, final upstream blobs, behavior, dependency, risk and NOT_RUN validation.
- `completed-commits.json`: exact completed SHA list for merging/counting.
- `unfinished-commits.json`: exact remaining SHA list and missing work.
- `coverage.json`: all 90 rows, raw diff checksums and per-row completion status, explicit coverage groups and bounded final-source evidence paths.
- `source-evidence.json`: numbered frozen source ranges supporting conclusions; this is not whole-file certification.
- `modules/*.md`: module/functional-chain reports, restricted to the commits actually reviewed.
- `development-queue.json`: two independent PARTIAL follow-ups, not implemented and not blockers for counting their source review.
- `validation.json`: head pin, shared-file checksums, baseline distinction, batch exclusivity and static migration-number check.
- `diffs/*.diff`: all 90 actual `git show --no-renames` diffs, including tests and deleted paths.

## Material conclusions

The two incomplete feature deliveries enter a development queue: XMind's chat attachment fallback is missing in the final component even though other type tables retain it; shutdown repairs the listener/Fatalf race but the configured total grace duration is not a hard bound over all sequential cleanup hooks. No implementation work was performed.

Several local final paths are stronger than the initial upstream change. Wiki unavailable-queue deletion and finalizing-slot release are transactional and skip whole live sibling keys. Unreadable parse state stops for retry, vector-store resolution happens before deleting old chunks, and failure-persistence errors propagate. Feishu Wiki pagination rejects repeated tokens and has_more without a token. Checkpoint migrations are adopted under canonical numbers with an explicit mapping, rather than importing a conflicting upstream number.

The visual chip change `42aceb17` is explicitly superseded by its revert `6f98ff80`; both were inspected together. The initial overscroll workaround `fbf9f54b` is covered by the later independent-composer layout `4afda18e`. HTTP status projection `6f5a9c8c` and its create-user caller fix `384fbcf7` are evaluated as one dependency chain, without claiming the earlier large account-dialog commit is fully reviewed.

Security boundaries are recorded without overstating them: local path containment is lexical and factory errors fall back to the configured base; HTML artifact compatibility runs in an opaque iframe with temporary Map-backed storage; invitation-registration modes govern password registration, with OIDC/admin paths separate. The broad shared-space security commits are **not** marked reviewed based on partial inspection of these related paths.

## Validation and restrictions

Source review and static file/JSON/count checks only. Tests, business acceptance, production acceptance, model API calls, deployments and test servers: **NOT_RUN**. Production source is unchanged. Shared full matrix/inventory/semantic-reviews.json is unchanged. Only this evidence directory was written.

No applicable `AGENTS.md` or `AGE2TS.md` was found in the checkout ancestor chain; repository discovery found only `cli/AGENTS.md`, outside the source conclusions here. The orchestration and orca-cli skills were read. The audit builder writes only under this directory and reproduces the additive fragment from the frozen source and manually authored conclusions; it does not infer semantics from hashes or ancestry.
