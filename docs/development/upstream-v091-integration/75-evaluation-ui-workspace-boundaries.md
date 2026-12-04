# Evaluation center UI: asynchronous workspace boundaries

## Actual defect and change

The existing center guarded some responses by tenant ID, but late model-template
lists, JSONL reads/imports, exports and lifecycle requests could still affect the
UI after a workspace switch. Equal tenant IDs after A -> B -> A did not identify
the original request generation. Earlier detail responses could replace the
latest selection; lifecycle buttons could submit concurrent mutations. Permission
revocation and component unmount did not invalidate all pending work.

The component now uses a synchronous workspace/allowed-role epoch and per-read
versions. Stale successes and errors are ignored, including file reads and
export responses. Lists and model templates reload within the new scope; local
material is cleared on scope/permission change. Unmount stops polling and
invalidates pending responses. Polling avoids overlapping list reads.

One mutation ticket covers start, lifecycle actions, import and export. An old
workspace's completion cannot release a newer workspace's busy state. Network
retry in the same current configuration retains the existing idempotency key;
no automatic request replay is introduced. Existing backend authorization,
PostgreSQL receipts, model governance and run ownership remain unchanged.

## Evidence and limits

The same 13 component behavior tests run against the actual Vue setup code:

- Accepted baseline `27c0ab378cc931e932f9ab27703d57dc625c6604`: **11 named behavior
  FAIL, 2 PASS**. The two positive controls verify authorized exports and retained
  network-retry idempotency. This is not a compile or missing-dependency failure.
- Candidate: **13 PASS**, including workspace/role changes, ABA, latest selection,
  file ordering, import/export, unmount, duplicate writes, new-workspace busy
  ownership and stable retry keys. Export tests count actual download attempts
  through the browser boundary fixture rather than relying on missing globals.
- Vue type check: PASS. Production frontend build: see the evidence receipt for
  the actual completion status; a candidate is not accepted before applicable
  cloud CI completes.

See `evidence/evaluation-ui-scope-before-after.json` for log/source hashes.
These tests execute component logic with controlled HTTP and browser boundaries;
they are not live business browser acceptance, a permission service evaluation,
or model quality/cost A/B. Test deployment, live web/Codex/MCP and production
remain NOT_RUN. No test-server or production operation is performed.
