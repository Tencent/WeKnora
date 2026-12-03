# Evaluation retained Embedding selection

## Scope and evidence

Source baseline: `79daa1dbf439205008b51e5af159c70cd30dfd69` (functional), documentation-inclusive main `f7db08bcce8f9bb5161b66f7d3f6263e11a8eaf4`.

`ControlEvaluationRun(resume)` previously invoked the fresh-request model selector. For a run without a KB template, this cleared its saved Embedding ID and selected the first current catalog entry. Adding a model could therefore reject a valid paused run with `model configuration changed`, even though its original binding remained available and unchanged.

Resume now supplies only the server-retained run's Embedding selection to the existing model-validation path. Fresh requests still clear caller-provided Embedding IDs. KB template ownership, current template binding, model existence and runtime configuration hash validation remain in that path. Changing a template/model does not silently rewrite old results or permit incomparable execution.

This changes neither the configuration hash format nor schema, task ownership, settlement, admission/governor, or provider invocation framework. No old task is replayed, reset or upgraded. It does not pin remote provider weights or establish a new cross-model financial budget.

## Validation contract

The same newly added tests run on the unchanged functional baseline and candidate source in the existing isolated ParadeDB/PostgreSQL + SQLite workflow. No business corpus or real model is used.

- Catalog reorder: actual retained run, completed item, pause, resume; require original model/hash, one started step and byte-for-byte equivalent stored receipts.
- New requests: caller-supplied Embedding selection is ignored according to existing selection rules.
- Retained runs: missing model, changed runtime name, changed template model and foreign template owner must reject resume, preserve pause and preserve results.
- Require an actual baseline assertion failure for both databases, with positive controls passing. Build failures and missing-database skips cannot satisfy reproduction.
- Candidate executes existing evaluation modes, history, HTTP permission boundaries, search/rerank and runtime identity tests with race detection and three repetitions.

Local formatting/diff checks and Go vet: PASS. Native cloud reproduction and candidate tests: NOT_RUN at proposal creation; see the PR's exact-head CI and uploaded JSONL for executed outcomes. Local Windows service runtime tests are BLOCKED by the existing native linker dependency (`-lrstrtmgr`); cloud Linux native checks are required.

## Delivery boundaries

Source development: candidate complete. CI: pending. Test deployment, real authorized business A/B, web/Codex/Personal MCP acceptance, production deployment and business cost comparison: NOT_RUN. This fix is not a new semantic-review count and does not complete remaining Wiki, evaluation modes or financial-budget work. No test-server changes are authorized by this PR.
