# Accepted required-search contract and selective source review

Current main checked: `f8a21ef5e8c7da49a1432e5db09c40c086404fe9` (#404 docs).
Functional source and complete inventory pin:
`e7f7933e9d8754675a1272fa054785a263b6bd43` (#403). The main delta is verified
to contain only project documentation; no product source change is excluded.

## Accepted evaluation behavior

[#403](https://github.com/suoak/WeKnora/pull/403) merged with final head
`97b40ad4d702b54c8cbd9be03d402c804d607160`: 17 SUCCESS / 3 SKIPPED.
The original interactive keyword fallback remains. Evaluation required-search
contexts reject failed/empty query embeddings, unresolved vector configuration,
metadata failures and partial operational errors rather than scoring a degraded
algorithm. Explicit BM25 remains usable. New config/receipt proof is server owned;
unverified historical receipts remain preserved without automatic replay or
reliable A/B scores.

Actual native baseline on 3f400f81 has two named behavior FAILs and a BM25 positive
control PASS. Candidate native evaluator/SQLite/mandatory isolated PostgreSQL
suite has 20 root groups x3 race PASS (60 root passes). Its three new groups each
pass SQLite and PostgreSQL three times. Tested PR merge and candidate tree are
verified equal. Exact artifact, failure and hash proof:
`evidence/evaluation-required-search-native-before-after.json`; acceptance:
`evidence/pr-403-acceptance.json`. Controlled fixtures are not enterprise A/B.

## Three newly reviewed upstream commits

| Upstream | Final decision | Accepted main / candidate / remaining gap |
|---|---|---|
| #4565 f0e93ab, final chain with #5027 | ADAPT | Main has credential-bound, bounded personal shortcut discovery but reads the legacy origin field. #405 repairs canonical decoding while preserving legacy/null input. Legacy recursive wikiOps does not gain eager shortcut-descendant expansion. |
| #5027 110be5e | ADAPT | Final missing-origin skip and all three upstream tests reviewed. Preserve local unresolved-identity/frontier retention; acknowledging an incomplete selected subtree requires separate source proof. |
| #5301 47c2e682 | MERGE | Main handler clears omitted source/type and repository explicitly persists zero fields. #406 applies the narrow upstream fix while retaining stronger local enterprise model policy and credential handling. Candidate remains separate from this source pin. |

#4565/#5027 were reviewed as one final feature chain, retaining both commit
coverage records. The shared connector's later live-deletion, quiet-round and
ingestion commits remain individually pending; no blanket completion is claimed.
No migration or whole upstream version is merged by these decisions.

The full inventory has **125 REVIEWED, 0 STALE, 1117 PENDING**. The original 853
queue has **122 reviewed / 731 remaining**. Three existing shared-path reviews
(embedding grouping, fact preservation and evaluator) were actually revalidated
after #403, and do not add to new completion counts. These figures are semantic
source review, not implemented/deployed feature counts.

## Candidate evidence and exact limits

[#405](https://github.com/suoak/WeKnora/pull/405), head
`c06e1c18310caf6cffcbeb851b9bbf7647e766c4`, has passed its native origin-token
workflow: three named baseline subcase FAILs on 35035f1c; candidate **241 passed
root groups x3 race = 723 root passes** over actual Core/Wiki/Drive connectors.
The two optional live-provider root tests are SKIPPED and are not counted as
passes. Tested connector/workflow source trees equal the candidate. See
`evidence/feishu-origin-token-native-before-after.json`. Applicable full-head CI
is still pending at this checkpoint. Live Feishu/OAuth/business sync is NOT_RUN.

[#406](https://github.com/suoak/WeKnora/pull/406) fixes partial model identity.
Handler source build PASS. The initial copied upstream fixture omitted the local
ModelPolicyService constructor argument, causing actual compilation FAILs.
The corrected fixture follows existing local unit-test construction, and native
local test type checking (`go vet`) PASS. No compilation error counts as the
required baseline behavior failures. Corrected head cloud HTTP/credential and
PostgreSQL policy verification are pending. Actual local HTTP runtime is NOT_RUN.

## Release material and remaining acceptance

Run [47061832078](https://github.com/suoak/WeKnora/actions/runs/47061832078) built
source 35035f1c. All three downloaded artifacts passed full manifest checksums;
actual native binary build/VCS/CommitID, Git source inputs and frontend embedded
revision are verified. See `evidence/release-35035f1c-artifact-verification.json`.
This material includes #402, excludes #403/#405/#406, and is a common APP/Worker
native binary plus frontend/regression material, not a complete separately built
DocReader/MCP container bundle. Neither a CI smoke nor a downloadable archive is
a test-server or production deployment.

| Delivery | Source | Cloud validation | Test deployment | Business acceptance | Production |
|---|---|---|---|---|---|
| #403 required-search error/receipt contract | MERGED | PASS | NOT_RUN | NOT_RUN | NOT_RUN |
| #404 accepted Rerank evidence/matrix | MERGED | 5 SUCCESS / 3 SKIPPED | NOT_RUN | NOT_RUN | NOT_RUN |
| #405 canonical Feishu origin decoding | PR_OPEN | NATIVE_PASS_FULL_CI_PENDING | NOT_RUN | NOT_RUN | NOT_RUN |
| #406 partial model identity | PR_OPEN | INITIAL_FIXTURE_FAIL_CORRECTED_CI_PENDING | NOT_RUN | NOT_RUN | NOT_RUN |
| 35035f1c native/frontend material | PINNED | DOWNLOADED_CONTENT_VERIFICATION_PASS | NOT_RUN | NOT_RUN | NOT_RUN |

Evaluation corpus discovery/isolation still needs actual ordinary-caller/default
retrieval verification before private business corpus imports. Full Wiki task
lifecycle/delegation, missing evaluation modes/negative and citation metrics,
hard per-call/Token/fee/account budgets, remaining P1 and 731 source reviews
remain incomplete. Real enterprise questions, actual quality/cost A/B,
web/Codex/Go MCP and production acceptance are NOT_RUN. Independent Harness
client remains waived. No new test-host build, database/container, service switch,
reparse/reindex, MySQL, data, backup or volume operation was performed.
