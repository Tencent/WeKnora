# Accepted Wiki and evaluation checkpoint

Functional source freeze: `7e2a919d182b80bab2805cf5d063b714104eba27`.
All four independent PRs below are merged after their final heads passed every
applicable check. Full receipts are committed under `evidence/pr-397` through
`pr-400-acceptance.json`; successes and skips are counted separately.

| PR | Merge SHA | Final-head CI | Test deployment | Business acceptance | Production |
|---|---|---|---|---|---|
| #397 KB-scoped Wiki task console | ae1663f358a8e2e4527dba58805ac1f4f92175a3 | 19 SUCCESS / 3 SKIPPED | NOT_RUN | NOT_RUN | NOT_RUN |
| #398 required model admission for durable evaluations | 95c7e5112360f9ef653c09059038d4da975dc0ea | 18 SUCCESS / 3 SKIPPED | NOT_RUN | NOT_RUN | NOT_RUN |
| #399 evaluation UI asynchronous scope boundaries | 7e2a919d182b80bab2805cf5d063b714104eba27 | 8 SUCCESS / 3 SKIPPED | NOT_RUN | NOT_RUN | NOT_RUN |
| #400 source/material/resource evidence | fbe88d11d47e207a0801841735c091c51c34efd7 | 5 SUCCESS / 3 SKIPPED | NOT_RUN | NOT_RUN | NOT_RUN |

## What changed and what remains

#397 reuses the existing progress service, bounded StartWiki dispatch,
ClaimKnowledge, queue transactions and UI. KB creators and tenant admins now
have a scoped Wiki task console without platform runtime privileges. API-key
scope and management ownership remain enforced even while content RBAC rollout
is disabled. The scoped query fences a document to its KB before history lookup.
No terminal history is discarded. Applicable SQLite/real PostgreSQL, race,
actual API-key guards, frontend and browser regressions pass. Preserved lint and
browser-fixture timeout failures and their corrections are documented in [72](72-knowledge-base-wiki-task-console.md).
Arbitrary per-KB delegation, terminal recovery without pending operations and
per-document pause/resume/cancel remain incomplete.

#398 checks admission at existing physical model boundaries, including pooled
Embedding and per-batch Rerank. Durable center runs stop before an unadmitted
provider entry point. Existing invocation receipts, ownership and unknown-result
replay refusal remain. Ordinary interactive/background policies are preserved.
Complete model suites and live isolated Redis/PostgreSQL/race regressions pass.
This does not impose hard Token/money/call budgets, share account-wide capacity
across separate model IDs, or revoke already-sent calls after later lease loss.
See [73](73-evaluation-required-model-admission.md).

#399 invalidates asynchronous UI work on workspace/permission changes, ABA
switches and unmount. It ignores stale lists, details, imports, exports and file
reads, suppresses simultaneous mutations and retains retry idempotency in the
same configuration. Eleven actual baseline behavior failures become passing
candidate assertions; both positive controls remain passing. All 13 component
tests, type/build and applicable CI pass. This is not live business browser or
model-quality acceptance. See [75](75-evaluation-ui-workspace-boundaries.md).

The existing evaluation MVP remains limited to BM25, Vector, Hybrid, Rerank and
RAG. Wiki/Wiki+RAG/Go Personal MCP modes, specialized no-answer/permission/citation
metrics, hard physical call/Token/financial budgets and real enterprise datasets
remain incomplete. Existing 300 repository-derived questions are initial
material, not completed NTOS/enterprise business evaluation. Strict Wiki table
policy remains an explicit KB policy requiring its own business acceptance.

## Source audit

The complete 1,242-commit inventory is regenerated at this freeze. Twelve
existing reviews were actually revalidated against #397/#398 shared service,
component and governor changes; they add zero new queue completions. Seven
evaluation reviews retain their metric/corpus behavior; Wiki type totals remain
unchanged by the task drawer; existing limiter FIFO, heartbeat and stream
cleanup remain intact under checked admission.

One additional upstream commit, #4689, was source-reviewed through final v0.9.1
with no later same-path successor. It is ADAPT, not implemented: OCR classifier
input needs a narrowly authorized source-reading path; direct raw repository
injection would bypass local service checks. See [76](76-auto-tag-ocr-source-review.md).
Totals are **122 REVIEWED, 0 STALE, 1120 PENDING** at the pinned source. In the
original 853 unresolved queue, **119 reviewed / 734 remain**; the three other
ancestry reviews are not deducted. No file-name/patch-ID heuristic is counted as
semantic completion.

## Build and release conditions

Pinned cloud run **47046753250** completed both native-app and frontend jobs at
this exact source. All three artifacts were downloaded locally. SHA256 manifests,
actual binary/VCS/build metadata, native input hashes against Git and the actual
frontend JavaScript revision `7e2a919` verify PASS. Full source markers match
`7e2a919d182b80bab2805cf5d063b714104eba27`; the APP reports unmodified source.
See `evidence/release-7e2a-artifact-verification.json` for the actual files and
hashes. This is the common native APP/Worker binary, frontend archive and isolated
regression executables; it is not a complete matching DocReader/MCP container
bundle or proof of deployment. Earlier a6ae1e14 material remains historical.

The 13:04 bounded read-only server observation remains the latest recorded
resource evidence: primary MySQL/listener online, recovery/copy activity and
34.79% I/O wait observed. Recovery completion and sustained stability are not
proven. No further server operation or deployment load is introduced.

Test deployment, live web/Codex/Go Personal MCP acceptance, targeted retrieval
A/B, model cost change and production acceptance remain **NOT_RUN**. #394's real
retrieval A/B and prompt-cost observation are required before deploying that
quality change. The independent Harness client remains waived. Do not clear
queues/history, rebuild the business corpus, modify permissions or interfere
with MySQL recovery to unblock these stages.
