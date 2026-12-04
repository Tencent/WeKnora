# Accepted citations and independent model configuration source review

Functional source pin: `68db00df4361ba1bec1bd1273e5b055ba10a0e0c`.
PR #411 is merged, exact head `abd8aac64a52dc986d3974136cec73331a09dd49`,
16 final-head checks SUCCESS / 3 SKIPPED. See
[acceptance](evidence/pr-411-acceptance.json) and
[native before/after](evidence/citation-metadata-native-before-after.json).

The complete inventory was regenerated at this pin. Two shared-path reviews
were revalidated without increasing the count: #4087 is now ALREADY_PRESENT
because accepted #411 implements its metadata propagation, and #4557 remains
ADAPT with its owner-scoped model factory unchanged. Native citation tests show
two actual baseline failures plus an old-cache positive control; candidate
13 root groups x3 race = 39 PASS, zero skips. Metadata propagation retains source
locators, revisions, parents and zero graph scores; no retrieval ranking or source
permission changes are inferred.

## Two additional semantic reviews

### #4718 / c3b9c71ca568789086bfda0dc5a2d223475cd339: ADAPT

The complete 32-file initial patch was read: types, three question-generation
entries, effective process configuration, active/visible-chat validation,
create/update/init HTTP handlers, repository model-reference/deletion guards,
frontend selectors and usage navigation, native service/repository/handler/Agent
tests, six locales, generated API schemas and feature documentation. The final
model resolver/tests are unchanged through v0.9.1; the initialization omission
successor #5223 was read separately, including its complete native test.

Local source evidence is specific, not a patch-id inference:

- QuestionGenerationConfig in internal/types/knowledgebase.go has enabled/count/
  instructions and no independent model ID.
- Full-document, batched and manual RegenerateChunkQuestions in
  internal/application/service/knowledge_process.go still choose SummaryModelID.
- ResolveProcessConfig inherits current question settings but has no independent
  model override. Local model-usage JSON queries do not include a question-model
  binding; the current frontend advanced settings have no corresponding selector.
- Existing background usage metadata and physical-call governance already apply
  to question generation; they must remain the implementation path.

Reuse the final upstream optional model binding, validation and reference guards,
but adapt it to local enterprise default inheritance, caller/model visibility,
source proofs and attempt receipts. A settings change must not turn an unresolved
old attempt into a replay under another model. Validate the selected model and
record its identity in all three generation paths without provider fallback or
automatic historical reparse. Model-usage checks need actual PostgreSQL and
SQLite tests, including disabled bindings and shared/system model policy.

The new field fits the existing JSON config column: no new migration or vector
rebuild is required. Empty configuration must keep enterprise summary defaults;
ordinary users/new spaces must not be forced to configure models. Generate API
schemas from local source. Upstream Agent parameter metadata does not authorize
unneeded browser, shell, credential or multi-agent features. Runtime development,
candidate tests, business/cost comparison and deployment for #4718 are NOT_RUN.

### #5223 / 417e3959364233f3c2747d620e9b0ae42694cf24: ADAPT

Both changed files and the final configuration-presence contracts were read.
The accepted initialization-config PUT still resets omitted ASR, parser rules,
parent/child, graph and question settings; generic KB PATCH is a separate path.
Local VLM explicit-model rejection is stronger than upstream's silent disable and
must be retained.

Candidate [#413](https://github.com/suoak/WeKnora/pull/413) adapts field presence,
explicit clears and legacy VLM disable while preserving KB admin shares, storage
ownership and embedding restrictions. Its identical actual local HTTP baseline
has five failing subcases and three passing controls; 13 candidate root groups
x3 race = 39 PASS. See [local receipt](evidence/kb-partial-config-local-before-after.json).
This is candidate validation, not accepted main behavior. Final-head cloud CI,
test deployment, live web configuration acceptance and production remain pending
or NOT_RUN. No migration or provider call is added.
The first #413 lint run failed on a 121-character line; the original failure is
retained and the wrapping-only fix is pushed. Passing the earlier native suite
does not replace final-head CI for that fix.

## Coverage and delivery

There are now **128 REVIEWED / 0 STALE / 1114 PENDING** in the 1242-commit inventory.
The original 853 unresolved queue has 125 reviewed and **728 remaining**. The
increment is exactly two source reviews above; the two shared-path revalidations
and implementation of previously reviewed #4087 add zero to that count.

| Item | Source | Cloud CI | Test deployment | Real business acceptance | Production |
|---|---|---|---|---|---|
| Owner-scoped shared chat #408 | MERGED | PASS | NOT_RUN | NOT_RUN | NOT_RUN |
| Citation metadata #411 | MERGED `68db00df` | PASS, native race | NOT_RUN | NOT_RUN | NOT_RUN |
| Evaluation A/B export #412 | Candidate | PENDING | NOT_RUN | NOT_RUN | NOT_RUN |
| Partial config #413 | Candidate | PENDING | NOT_RUN | NOT_RUN | NOT_RUN |
| Independent question model #4718 | Source review complete / ADAPT | Implementation NOT_RUN | NOT_RUN | NOT_RUN | NOT_RUN |

Pinned material build run 47086525427 succeeded at source `68db00df`. All three
downloaded artifacts passed SHA256 checks; actual binary build metadata, native
inputs and embedded frontend revision match the source. See
[material verification](evidence/release-68db00df-artifact-verification.json).
The workflow builds the
common APP/Worker binary, frontend and regression executables, not a complete
DocReader/MCP container bundle. It excludes candidates #412/#413 and is not a
deployment. Test-server resource admission and relevant business acceptance still
apply. No server operation or paid model request was made for this checkpoint.
Independent Harness acceptance remains waived.
