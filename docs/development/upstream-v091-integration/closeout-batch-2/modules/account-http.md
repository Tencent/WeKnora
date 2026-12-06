# account-http

Frozen source: `bb8431d9c906371b325e2e71038877036375663b`. Source review only; no tests/server/model/deployment.

Only the following listed commits are counted. Consult coverage.json for other commits in this functional chain; they remain pending unless separately reviewed.

## 7. 6f5a9c8c3124453cd713693631696c3b64911dde — ALREADY_PRESENT

feat(frontend): expose HTTP status on API responses via $httpStatus

The Axios interceptor attaches nonenumerable, read-only $httpStatus to object responses and normalized error objects; request wrappers expose WithStatus. Spread/JSON does not propagate the status field.

createSystemUser reads $httpStatus before object spread and converts 201 to created:true. Primitives do not receive a property; the WithStatus type alone is not a runtime guarantee for arbitrary payload types.

Final source: `frontend/src/utils/request.ts`, `frontend/src/api/system/index.ts`.

Actual full diff: [07](../diffs/07-6f5a9c8c3124453cd713693631696c3b64911dde.diff).

## 12. 384fbcf7ede8568d5038d2edbd6de1fd7fb02ec6 — ALREADY_PRESENT

fix(frontend): project create-user HTTP status onto a 'created' flag

createSystemUser derives created from HTTP 201; resolveCreateUserView prioritizes any one-time generated password, then distinguishes idempotent 200, supplied-password create, and missing-password response.

Depends on commit 6f5a9c8c status projection. Final applyCreateUserResponse preserves an already-revealed credential and submit/escape guards remain. This review covers this 145-line projection commit, not the full earlier #3039 UI/handler change.

Final source: `frontend/src/api/system/index.ts`, `frontend/src/views/system/createUserDialogState.ts`, `frontend/src/utils/request.ts`.

Actual full diff: [12](../diffs/12-384fbcf7ede8568d5038d2edbd6de1fd7fb02ec6.diff).
