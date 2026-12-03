# Preserve omitted knowledge-base settings

Upstream #5223 (`417e3959364233f3c2747d620e9b0ae42694cf24`) and its final
v0.9.1 handler/test implementation were inspected. On accepted `68db00df`, a
model-only PUT to the existing initialization-config API clears ASR, parent/child
settings, parser rules, graph and question-generation settings. Nested partial
objects can similarly lose configuration. Existing generic PATCH is separate;
this change does not replace it.

The candidate uses presence-aware fields on the existing request and merges only
supplied fields. Empty/null sections preserve current settings; explicit false,
zero, empty lists and strings apply where supported. A first question-generation
enable without a count defaults to three; re-enabling retains the existing count.
Existing storage ownership, embedding-model restrictions, KB admin-share checks
and prompt validation remain in their original call chain. No SQL migration,
historical data rewrite, document reparse or index rebuild is introduced.

Local VLM validation is deliberately retained: an invalid explicitly selected
model is rejected without a repository write, rather than silently disabling it.
Descriptive patches retain model bindings and omitted credentials. Explicit
disable clears legacy model-name/URL bindings too, so legacy compatibility cannot
silently re-enable VLM. No provider is initialized by these configuration reads.

## Evidence and scope

The identical native HTTP handler test on accepted main has five actual failing
subcases: models-only, nested partial, explicit clear, enable preserves count and
empty sections. Three positive controls pass. Candidate 13 root groups x3 race =
39 PASS, with no skips/failures, including shared-editor refusal, shared-admin
storage restrictions, owner/model tenancy, credential redaction, valid existing
initialization behavior and explicit bad-VLM refusal.

The dedicated cloud workflow repeats the actual before/after and preserves logs.
Final-head CI for #413 passed: 10 SUCCESS / 3 SKIPPED, accepted at `6395d5d8`.
See [accepted batch](91-evaluation-settings-accepted-checkpoint.md). These handler tests use existing
repository/model fixtures; they are not live PostgreSQL business configuration or
real web acceptance. Test deployment, business acceptance and production remain
NOT_RUN. There were no paid model calls or test-server operations.
See [local before/after receipt](evidence/kb-partial-config-local-before-after.json).
The first cloud lint run 47088140682 failed on one 121-character line. It was
wrapped to the repository's 120-character limit without changing behavior; the
original FAIL is retained. The fixed final head has its own passing result.

This is also a prerequisite for safely adding upstream #4718's independent
question model. That feature's complete 32-file initial patch and tests were
read, and its final helper implementation and #5223 successor were checked.
It remains a separate ADAPT item: existing local generation has no independent
model field and still uses SummaryModelID at all three generation entries.
Before implementation, carry the selected model through physical-call audit,
unknown-result replay protection, task configuration identity, permissions,
model-reference deletion guards and administrator UI. Empty configuration must
continue inheriting enterprise summary defaults. Do not expose a partially wired
question-model API or force new spaces to configure models manually.
