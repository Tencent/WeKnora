# Knowledge-base Wiki task console

Upstream #4732 / `2d1cd2712acbbd56f38c55d6dd48515cf94888bc` already has a local
system console through #373/#374. Reuse its `DocumentProgressService`, stage
snapshots, safe failure previews and `StartWiki` pending-operation handoff. Do
not create another claim framework, progress table or task payload format.

Existing manual Wiki creation, inline editing and revision UI/APIs were found in
`WikiBrowser.vue` and `wiki_page.go`; this patch does not redevelop them.

## Scoped API and UI

New routes below `/api/v1/knowledgebase/:kb_id/wiki/document-progress`:

| Method / suffix | Behavior |
|---|---|
| GET | Bounded document/stage/Wiki status list, current attempt, retry counts and elapsed time. |
| GET `/:knowledge_id` | Same-KB detail and safe original failure-history projection. Foreign IDs return not found before archive loading. |
| POST `/start` | One document or 1–100 existing pending operations; queue acceptance is not Wiki completion. |

The existing KB ownership decision and KB write/share guard protect all three
routes. Runtime task management always enforces KB-creator-or-tenant-admin
ownership/role independently of the optional content-RBAC rollout. This uses a
private configuration copy, never changing the global policy or other content
routes. API-key authorization still requires an ingest/full-access grant and
the exact permitted KB scope; no system-runtime capability is granted. Source
authorization, personal MCP tools, default Key capabilities and read-only entry
points remain in their existing paths.

Path KB is mandatory and authoritative. Contradictory query/body KB filters are
rejected, scoped request bodies are capped at 2 KiB, and single-document work
remains subject to the existing count-one rule. The service detail fence is
inside the existing repeatable-read transaction. Current and historical stages
remain separate; existing safe failure classification is reused rather than
exposing raw task payloads, prompts, model output or credentials.

The Wiki browser's manager button opens the existing DocumentProgress component
with a fixed KB endpoint. Platform administrator defaults remain unchanged.
Invalid/empty explicit KB scopes throw before HTTP and never fall back to a
platform-wide URL. KB switches clear rows/detail and invalidate old responses;
late start acknowledgements do not appear under a different KB. Five-second
refresh is enabled only for the mounted KB console, skips overlapping reads and
stops on unmount. Closing/revoking edit visibility unmounts the scoped contents.

## Retention, billing and remaining lifecycle work

Start reuses durable pending operations and anchor-based trigger deduplication.
It does not rewrite fail counts, receipts, payloads, history, generated pages or
source proofs. Actual claims, global/KB scheduling, physical model call audit,
unknown-outcome protection and completed-result reuse remain in the worker.
No model is invoked by the HTTP handler and no index is rebuilt.

This patch does **not** restore terminal failures without pending work, create
new per-document pause/cancel states, add global monetary budgets or finish the
complete delegated Wiki lifecycle. The UI intentionally offers start only for
existing eligible work; failure history is not presented as repaired success.
Arbitrary per-KB manager assignment also remains separate from the existing
creator/tenant-admin permission model.

## Validation

- Frontend component/API behavior: 11 PASS, including stale scope/detail and
  invalid-scope no-fallback checks; six existing Wiki tests and 16 locale audits
  PASS; Vue type check PASS; Vite production build PASS.
- New handler/router tests exercise creator/admin/non-owner/viewer/foreign
  tenant, actual API-key middleware, parameter conflicts and bounded requests.
  All five selected top-level handler/router groups PASS with race detection,
  three repetitions locally.
- Existing content rollout is tested unchanged while runtime task ownership is
  always enforced.
- Scoped history and retained foreign/local pending work use the existing
  SQLite/real PostgreSQL fixture. Cloud job requires the disposable PostgreSQL
  database and cannot count a missing connection as a skipped PASS.
- Initial local API-wrapper compile and cross-realm frontend fixture failures
  were corrected. The initial API-key route fixture was fixed to install the
  actual route authorizer. Local complete service-test linking remains
  BLOCKED by the pre-existing Windows `-lrstrtmgr` native dependency; this is not
  a behavior PASS. Cloud Linux service/SQLite/PostgreSQL/race is required.

Local detailed results are in `evidence/kb-wiki-task-console-local.json`; cloud CI
is NOT_RUN until its actual final head completes. Live manager web/Codex/MCP,
real business workflow and model-cost acceptance, test deployment and production
remain NOT_RUN. No test-server builds, databases, containers, service switches,
MySQL recovery/data/backup/volume or cleanup operations were performed.

### Preserved CI failures and corrections

The first CI lint failure required comments on three exported scoped handlers;
those comments are now present. On head `83bb20e2`, run 47040425532 passed five
browser tests but failed the folder persistence case with connection refused.
Downloaded `browser-api.log` proves the fixture panicked at its existing
eight-minute Go test deadline while Chromium/system dependencies were still
being installed. The API had been ready at 05:14:31 UTC; installation completed
after 05:23 UTC. This is recorded as FAIL, not a browser PASS.

The workflow now installs the same browser before launching the bounded Go API,
requires successful readiness and fails immediately if the fixture exits.
The eight-minute fixture bound and all seven browser assertions are unchanged.
The corrected candidate must pass the same full cloud browser workflow before
merge. This CI correction performs no operations on the business test server.
