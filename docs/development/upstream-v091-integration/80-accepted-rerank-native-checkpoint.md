# Accepted native Rerank evaluation checkpoint

Accepted main: `35035f1c29b37e43480e5f59a144d5213f584c1f`, merge of
[#402](https://github.com/suoak/WeKnora/pull/402). Final head
`3f400f81b0e081b14979f40c151e59c42ad02c55`: 16 SUCCESS, 3 SKIPPED.
Skipped checks are not test passes. Exact-head checks and merge receipt are in
`evidence/pr-402-acceptance.json`.

## Native before/after evidence

The existing evaluation-center workflow, run 47055557783, uses isolated
ParadeDB/PostgreSQL 17 and SQLite fixtures, the actual evaluator, Rerank plugin,
metric engine and durable invocation receipts. Accepted baseline 413ec44 has
seven required named behavior FAILs. Candidate has 17 top-level groups, each
passing three race repetitions (51 root passes), including six new PostgreSQL
parent groups each passing three times. Source equivalence between the tested PR
merge and final head is verified for all nine tested paths. See
`evidence/evaluation-rerank-native-before-after.json` for artifact identity,
hashes, required failures, pass counts and source proof.

Interactive Rerank fallback remains usable. Explicit evaluation rejects fallback
that did not rerank, preserves actual threshold policies and empty final
rankings, and reuses verified receipts without another provider call. Historical
unverified observations remain preserved and are excluded from reliable A/B.
Retrieval-only modes do not score a fixed fallback as a generated model answer.

These are native code regressions over controlled fixtures, not enterprise
questions or a measured business-quality improvement. No paid provider call,
production corpus, production database or test-server operation was used.

## Original CI failure retained

Main workflow 47055557770 attempt 1 failed the unchanged Feishu consumer-probe
deadline test. The same local test passed race x10. Exactly one failed-job rerun
(attempt 2) passed Go checks and the cloud Docker startup/migration smoke.
Original FAIL, source equality and retry evidence are retained in
`evidence/pr-402-ci-retry.json`. Scheduling sensitivity is suspected, not proven
eliminated; no production deadline or assertion was changed to pass CI.

## Source coverage and next candidate

The complete 1,242-commit inventory is regenerated at main 35035f1c. Seven
existing metric/caller reviews were re-read and updated, including actual new
evaluation receipt/config/comparison paths in the broad evaluator review.
Totals remain 122 REVIEWED, 0 STALE, 1120 PENDING. Of the original 853 semantic
queue, 119 are reviewed and **734 remain**. Revalidation adds zero new reviews.

[#403](https://github.com/suoak/WeKnora/pull/403), head 97b40ad4d, separately
addresses hidden Hybrid keyword degradation and unverifiable old search receipts.
Its local native search race-three, four comparison tests, Vue types and service
build pass; cloud integration is pending. It is excluded from this source freeze.
The accepted Rerank contract alone does not establish strict Hybrid execution.

Cloud release-material build
[47061832078](https://github.com/suoak/WeKnora/actions/runs/47061832078) is pinned
to 35035f1c and pending at this checkpoint. Previously downloaded/verified 7e2a
APP/Worker native binary and frontend material excludes #402. Neither material
is a complete matching DocReader/MCP container deployment bundle.

## Remaining delivery states

| Item | Source | Cloud verification | Test deployment | Business acceptance | Production |
|---|---|---|---|---|---|
| #402 verified Rerank outcome/metric contract | MERGED | PASS | NOT_RUN | NOT_RUN | NOT_RUN |
| #403 required search failure contract | PR_OPEN | RUNNING | NOT_RUN | NOT_RUN | NOT_RUN |
| 35035f1c release material | SOURCE_PINNED | BUILD_RUNNING | NOT_RUN | NOT_RUN | NOT_RUN |
| Corpus visibility/isolation verification | NOT_IMPLEMENTED | NOT_RUN | NOT_RUN | NOT_RUN | NOT_RUN |
| Enterprise question/cost A/B, web/Codex/Go MCP | INCOMPLETE | NOT_RUN | NOT_RUN | NOT_RUN | NOT_RUN |

Evaluation creates ordinary same-tenant KBs and retains incomplete task corpora;
source inspection did not establish an evaluation-specific visibility boundary.
Ordinary catalog/default-retrieval isolation must be reproduced and verified
before importing private business corpora. This is an identified verification
gap, not a claim of demonstrated production exposure. Do not use magic names,
fake caller identities, unrelated Feishu credentials or broad cleanup as a fix.

Wiki per-document lifecycle/terminal restoration and arbitrary delegation,
Wiki/Wiki+RAG/Go MCP and negative-case/citation evaluation, hard per-call/Token/fee
budgets, P1 work and 734 source reviews remain incomplete. Live business A/B,
model cost changes, production revision and production acceptance are NOT_RUN.
Independent Harness-client acceptance remains waived. Server resource admission
is unproven; no build, deployment, new database/container, service switch, MySQL,
backup, volume, reparse or index rebuild operation was performed there.
