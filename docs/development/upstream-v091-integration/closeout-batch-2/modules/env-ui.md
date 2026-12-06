# env-ui

Frozen source: `bb8431d9c906371b325e2e71038877036375663b`. Source review only; no tests/server/model/deployment.

Only the following listed commits are counted. Consult coverage.json for other commits in this functional chain; they remain pending unless separately reviewed.

## 85. 157fb4d3c1763c47fdda88aa4133b37439bbc54a — ALREADY_PRESENT

fix(frontend): label host-sandbox skill secret cards like the sandbox cards

EnvVarSettings passes the localized hostTarget string into skillSecretCards; configLabel applies it only to sandbox_config_id host and otherwise falls back to name/id.

The optional parameter preserves legacy unlabeled behavior. This changes a display label, not secret values, environment injection, read permissions or sandbox host access.

Final source: `frontend/src/views/settings/EnvVarSettings.vue`, `frontend/src/views/settings/envVarState.ts`.

Actual full diff: [85](../diffs/85-157fb4d3c1763c47fdda88aa4133b37439bbc54a.diff).
