# im-clear

Frozen source: `bb8431d9c906371b325e2e71038877036375663b`. Source review only; no tests/server/model/deployment.

Only the following listed commits are counted. Consult coverage.json for other commits in this functional chain; they remain pending unless separately reviewed.

## 9. 01377b686c7fa320acb162531c1fbcd786e8da6c — ALREADY_PRESENT

fix: persist cleared IM knowledge bases

IMChannelPanel normalizes null/undefined knowledge_base_id to an explicit empty string in create and update payloads.

The update handler binds *string and only calls SetChannelKnowledgeBaseID when the field is nonnil: an explicit empty string reaches the clearing path, while an omitted field leaves the previous binding. Existing channel/KB authorization remains in the service.

Final source: `frontend/src/components/IMChannelPanel.vue`, `frontend/src/utils/optionalString.ts`, `internal/handler/im.go`.

Actual full diff: [09](../diffs/09-01377b686c7fa320acb162531c1fbcd786e8da6c.diff).
