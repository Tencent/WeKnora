# editor-resources

Frozen source: `bb8431d9c906371b325e2e71038877036375663b`. Source review only; no tests/server/model/deployment.

Only the following listed commits are counted. Consult coverage.json for other commits in this functional chain; they remain pending unless separately reviewed.

## 17. a57e97c4e1f85147b7499332ddae00600e498b3e — ALREADY_PRESENT

fix(frontend): keep agent editor dependency loading alive for contributors

ensureStorageEngine catches only 401/403 from the admin-only configuration request, returning null while retaining the viewer-safe status request; all other errors remain failures.

Final store runs this through its current cached-resource implementation and assigns storageConfig from configRes?.data. A failure is not permission elevation and no secret config is supplied to contributors. Tests for permission and unrelated failures were read, not executed.

Final source: `frontend/src/stores/editorResources.ts`, `frontend/src/stores/storageEngineAccess.ts`, `frontend/src/utils/request.ts`.

Actual full diff: [17](../diffs/17-a57e97c4e1f85147b7499332ddae00600e498b3e.diff).
