# Shared model owner: accepted source and native evidence

Functional source pin: `09d812f37e59840672b7d499500e551c2cab0e6c`, PR
[#408](https://github.com/suoak/WeKnora/pull/408), exact head
`317d469b186bd9782657f6e73c2d5e915c84b08a`. All applicable final-head checks
completed: 16 SUCCESS, 3 SKIPPED. No bypass or test-server operation.

## Native before/after

The identical public KnowledgeQA streaming and credential tests fail on accepted
`358fd1cc`; an explicit caller-model override remains a passing positive control.
The candidate has 28 top-level groups x3 race = 84 PASS, zero skips/failures.
The actual scoped model/KB repository test passes three times each on SQLite and
mandatory isolated PostgreSQL. Controlled provider fixtures make no paid calls.
The dedicated workflow's tested merge tree equals the accepted head tree.

Evidence: [final-head checks](evidence/pr-408-acceptance.json),
[native before/after](evidence/shared-chat-model-owner-native-before-after.json).
These results validate implementation and scope boundaries, not business answer
quality or complete cross-account financial budgets.

## Source inventory

The complete inventory was regenerated against the functional pin above:
1242 non-merge upstream commits, 387 ancestry matches, 2 patch-id matches and the
original 853 semantic-review queue. There are now 126 reviewed commits, zero
stale reviews and 1116 pending across the entire inventory. Of the original 853,
123 are reviewed and **730 remain**. The increment is exactly one: upstream
#4557, `4af13fadc1eff3d3adf08531c4c1ad3635134dc3`, decision ADAPT.

All 14 changed upstream paths, final ownership implementation through v0.9.1,
native tests, successor chain and local guards were inspected. See
[implementation and enterprise differences](84-shared-kb-chat-model-owner.md).
Model owner context scopes only metadata and initialization. Caller identity,
source proofs, private model access, Personal/API-key scope, audit and unknown
outcome protections remain the existing mechanisms. No migration or rebuild.

Two older source reviews were revalidated without increasing the count:

- #5259 / `dd09f4f03`: KnowledgeQA rerank selection and model inheritance remain;
  selected chat models now carry owner context. The ID-only wrappers remain.
  The Wiki fixture now supplies valid tenant identity, with assertions retained.
- #4087 / `8125ed250`: the only new data-analysis change scopes the chat factory
  to its authorized owner. Citation metadata constructors remain unchanged;
  its outstanding metadata work remains MERGE, not falsely marked implemented.

## Private business candidate audit

The existing frozen, source-derived pilot contains 13 questions (12 answerable,
one explicitly unknown) over 18 authorized source windows. The offline audit
found no missing literal evidence and verified the frozen dataset hash. However:
eight windows are truncated, there are no permission-denial cases, and one case
lacks explicit chunk IDs and a window hash. Literal quotes do not establish
complete table row/field fidelity. Business-owner review, current authorization
revalidation and actual A/B are all NOT_RUN.

The repository is public. Actual questions, corporate source IDs/content and
per-case details remain in the existing controlled private directory. Only
[sanitized counts and hashes](evidence/business-candidate-offline-evidence-audit.json)
are committed. There were zero remote calls and zero model calls. The existing
300 repository-derived questions and this pilot are not a completed real
300-question business evaluation.

## Delivery states

| Item | Source | Cloud CI | Test deployment | Real business acceptance | Production |
|---|---|---|---|---|---|
| Shared KB chat model owner #408 | MERGED `09d812f3` | PASS, including native PostgreSQL/SQLite race | NOT_RUN | NOT_RUN | NOT_RUN |
| Offline pilot evidence audit | COMPLETE, private originals retained | NOT_APPLICABLE, offline evidence only | NOT_RUN | NOT_RUN | NOT_RUN |
| Reviewed upstream source | 126 reviewed / 730 original queue remaining | Inventory/source checks only | NOT_RUN | NOT_RUN | NOT_RUN |

Previously verified cloud material source `358fd1cc` excludes #408. It contains
the common APP/Worker binary, frontend and regression executables; it is not a
complete DocReader/MCP container release and was not deployed. Freeze a new
candidate before any later unified release. Server resource admission is still
required. No current server-recovery status is inferred from these cloud checks.
Independent Harness acceptance remains waived; it is not a release blocker.
