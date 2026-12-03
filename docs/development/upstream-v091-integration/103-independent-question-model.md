# Independent question generation model: enterprise adaptation

Upstream #4718 / `c3b9c71ca568789086bfda0dc5a2d223475cd339`, final runtime
implementation through v0.9.1. Adaptation accepted as local #426, merged main
`444e30fd884826a3d1a0ae2b8bc914d382b77b4a`; current decision ALREADY_PRESENT.
This extends the existing
question-generation configuration, model catalog, update endpoint and three
generation paths; it does not create another model or task framework.

An optional `question_generation_config.model_id` selects a catalog chat model.
Empty/default still inherits the KB summary model and its existing enterprise
defaults. New spaces and ordinary users need no new model setup. This is a
per-KB optional binding, not a new enterprise-wide default-purpose setting.

The current settings endpoint accepts `questionGeneration.modelId`: omission
preserves the configured ID, explicit empty selects inheritance, unchanged echo
preserves a temporarily unavailable binding without a metadata lookup. Changed
bindings must be active chat models visible through the existing workspace
model authorizer. No provider is invoked by validation or saving. Disabled
question generation retains its model binding, so deleting a referenced model
is still refused. List/count queries include the JSON field and preserve tenant
and soft-delete scopes; model-usage navigation opens the advanced settings.

Whole-document tasks, batch tasks and manual regeneration resolve the selected
model before the existing factory call. Invalid explicit choices fail rather
than falling back to summaries. Existing background usage/governor context,
caller identity, owner execution scope, revision checks, invocation wrappers,
count/prompt behavior and index-writing paths remain in place. The trace records
the actual resolved question model. Cancellation stops before model resolution.
Saving does not enqueue regeneration, reparsing or embedding rebuilds.

Enterprise differences from upstream:

- Shared-KB administrators can save question settings with an omitted/unchanged
  model ID. Changing or clearing the binding follows owner-workspace
  infrastructure permissions. The selector is disabled for a shared workspace;
  the backend rejects rebinding before private model lookup.
- Document controls may change question count/style, not route arbitrary models
  through an owner-scoped worker. An optional matching `model_id` pins the KB's
  configured binding; a different binding is rejected before persistence and
  again at execution. A stale pin after a KB model change requires deliberate
  correction. Omitted legacy controls retain existing inheritance semantics.
- The five existing locale trees are retained; an upstream-pruned extra locale
  is not recreated. Create/load/save/disable and actual settings-controller
  wiring preserve the optional choice and clear stale library state.
- Owner model-only settings saves previously projected an omitted storage
  provider to `local`. They now leave existing remote storage/backend IDs
  untouched. Explicit storage changes retain the existing validation/access
  path. Shared storage restrictions remain unchanged.
- The existing JSON column stores the optional field; no migration is added.
  Empty inherited bindings serialize exactly as before, including false/zero.

## Validation and limits

| Stage | Status |
| --- | --- |
| Source/API/settings UI | MERGED #426; final head 899444e3a; 24 SUCCESS /3 SKIP |
| Local frontend controllers/loader/model usage/locales | 31 PASS, zero skips |
| Local Vue type check and Vite build | PASS |
| Legacy JSON round trip | 3 native race repetitions PASS; exact inherited bytes preserved |
| Service/handler/repository/types vet | PASS |
| New service/HTTP/real PostgreSQL behavior | Required Linux native20groups x3race PASS0skip, including isolated SQLite/PostgreSQL; local service linking remains unavailable |
| OpenAPI | Two fields generated from actual source with pinned swag1.16.6, applied to existing JSON/YAML/Go definitions; all other paths/definitions verified unchanged |
| Full unfiltered OpenAPI generation | FAIL: existing folder/system annotations reference undefined handler.DataResponse; not claimed repaired |
| Test deployment / actual question quality and cost A/B / production | NOT_RUN |

The first generator attempt lacked cmd in this isolated sparse worktree; cmd was
added only to its worktree-specific sparse configuration. The corrected full
generator reached the pre-existing annotation failure. Targeted initialization
and KB schema generation passed; generated fields were transferred without
replacing other API definitions or the document-folder implementation.

Cloud checks require inherited/explicit/invalid model selection, all three
runtime entries, owner/caller identity, canceled work, rejected document routing,
old-client omission/clear/shared scope, storage preservation, disabled binding,
SQLite/PostgreSQL JSON queries and existing usage recording to pass three race
repetitions. New capability tests are not baseline product-failure evidence:
copying a new-field test to an old type would only produce a compilation error.

Existing Wiki/evaluation physical-call recovery and unknown-result protections
are untouched. This feature does not add a question-provider recovery ledger or
hard financial budgets. A selected model is not proof of lower cost or equal
retrieval quality; run a fixed-source/model/parameter question-generation and
retrieval A/B before enabling a different binding for business ingestion.
Do not count synthetic/native tests as that business validation. Frozen04e75eb4
materials exclude this candidate; a release needs consistent APP/Worker/frontend
versions and the remaining existing service-packaging/admission gates. No
test-server, business data or real provider operation was used in development.

Accepted native evidence and exact changed-file identity are retained in
[the checkpoint](106-question-model-and-parser-source-checkpoint.md),
[native proof](evidence/independent-question-model-native.json) and
[final-head CI receipt](evidence/pr-426-acceptance.json). The original lll test
fixture failure and format-only correction are recorded. They are distinct from
the real unchanged baseline owner-storage assertion failure reproduced in CI.
