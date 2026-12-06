# session-ui

Frozen source: `bb8431d9c906371b325e2e71038877036375663b`. Source review only; no tests/server/model/deployment.

Only the following listed commits are counted. Consult coverage.json for other commits in this functional chain; they remain pending unless separately reviewed.

## 1. 2d6b84cb23ce6eac25b420773429194d7faf8520 — ALREADY_PRESENT

feat(session): show owner badge for API sessions in sidebar

SessionSidebarRow computes apiOwnerTag from user_id: api_external_user uses the last nonempty colon segment and api_tenant_key displays API; Vue interpolation escapes the label and title.

menu passes the session item into SessionSidebarRow. This displays existing owner metadata; it grants no access and the full synthetic owner remains visible in the tooltip. Authorization of the session list is outside this small presentation change.

Final source: `frontend/src/components/SessionSidebarRow.vue`, `frontend/src/components/menu.vue`.

Actual full diff: [01](../diffs/01-2d6b84cb23ce6eac25b420773429194d7faf8520.diff).
