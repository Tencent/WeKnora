# form-ui

Frozen source: `bb8431d9c906371b325e2e71038877036375663b`. Source review only; no tests/server/model/deployment.

Only the following listed commits are counted. Consult coverage.json for other commits in this functional chain; they remain pending unless separately reviewed.

## 70. eebc1d86436e9cd7b9f6d24c1f973527f318853f — ALREADY_PRESENT

fix(ui): restore inner padding on form popups (#3673)

wk-popover--form restores 14px/16px padding, minimum/bounded maximum width, bounded height and vertical overflow for five invite/account/password popup surfaces.

Final shared theme and all five call sites retain the modifier; generic menus remain on their own padding/overflow skin. At very narrow viewports the 300px minimum can still be wider than available space. Visual acceptance not run.

Final source: `frontend/src/assets/theme/tdesign-overrides.less`, `frontend/src/views/settings/TenantMembers.vue`, `frontend/src/views/settings/UserProfile.vue`, `frontend/src/views/system/CreateUserDialog.vue`, `frontend/src/views/system/ResetPasswordDialog.vue`.

Actual full diff: [70](../diffs/70-eebc1d86436e9cd7b9f6d24c1f973527f318853f.diff).
