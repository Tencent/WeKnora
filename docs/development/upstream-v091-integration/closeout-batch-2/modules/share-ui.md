# share-ui

Frozen source: `bb8431d9c906371b325e2e71038877036375663b`. Source review only; no tests/server/model/deployment.

Only the following listed commits are counted. Consult coverage.json for other commits in this functional chain; they remain pending unless separately reviewed.

## 6. 7d5c13ba8e63da52986411dc7bd05e4ffe4b189d — ALREADY_PRESENT

fix(organization): 修正成员权限说明中编辑角色的共享知识库权限

Both organization editor/settings permission lists now show editor can share KBs, including the role matrix.

Final kbShareService.ShareKnowledgeBase requires the source KB tenant, excludes personal KBs, and requires organization membership with editor-or-higher. This is correction of explanatory UI, not a new permission grant.

Final source: `frontend/src/views/organization/OrganizationEditorModal.vue`, `frontend/src/views/organization/OrganizationSettingsModal.vue`, `internal/application/service/kbshare.go`.

Actual full diff: [06](../diffs/06-7d5c13ba8e63da52986411dc7bd05e4ffe4b189d.diff).

## 54. 07e6e2984a497d93d77f1dd6610e7c8ff46b1162 — ALREADY_PRESENT

fix(knowledge): hide mutation controls on read-only shared knowledge bases (#3103)

KB detail checks effective org/my_permission before creator/local-admin fallbacks; shared list cards require the grant and isMine:false with a lost permission fails closed. Editor can edit but cannot manage.

Final permissionCanEditKB accepts owner/admin/editor, permissionCanManageKB only owner/admin. Both detail/list import these helpers. UI hiding is not backend enforcement; this does not complete the separate broad #3097/#3408 security audit.

Final source: `frontend/src/utils/kbPermission.ts`, `frontend/src/views/knowledge/KnowledgeBase.vue`, `frontend/src/views/knowledge/KnowledgeBaseList.vue`.

Actual full diff: [54](../diffs/54-07e6e2984a497d93d77f1dd6610e7c8ff46b1162.diff).
