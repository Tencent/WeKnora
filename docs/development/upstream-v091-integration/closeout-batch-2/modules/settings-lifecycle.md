# settings-lifecycle

Frozen source: `bb8431d9c906371b325e2e71038877036375663b`. Source review only; no tests/server/model/deployment.

Only the following listed commits are counted. Consult coverage.json for other commits in this functional chain; they remain pending unless separately reviewed.

## 76. 508048aee9739e4d034ab530d6a25603a6d9042d — ALREADY_PRESENT

fix(frontend): mount the settings modal only once on /platform/settings

The settings route renders SettingsRouteOutlet returning null; the platform shell retains exactly one Settings component.

The URL route/bookmark/auth metadata remains, while global uiStore controls the single modal. Source tests assert a single shell mount and no router import of Settings.vue; no UI runtime was launched.

Final source: `frontend/src/router/index.ts`, `frontend/src/views/platform/index.vue`.

Actual full diff: [76](../diffs/76-508048aee9739e4d034ab530d6a25603a6d9042d.diff).
