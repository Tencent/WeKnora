# embed-attribution

Frozen source: `bb8431d9c906371b325e2e71038877036375663b`. Source review only; no tests/server/model/deployment.

Only the following listed commits are counted. Consult coverage.json for other commits in this functional chain; they remain pending unless separately reviewed.

## 87. f46c9905677b36a454aa6669a2619f9eecf9fd23 — ALREADY_PRESENT

fix(embed): 开启 Host context 后点击追问建议不再返回 400

Backend suggestion matching accepts either exact trimmed suggestion text or a nonempty Host context envelope anchored immediately before the exact suggestion suffix; arbitrary prefix/suffix or empty envelope fails.

ValidateAttribution still loads the suggestion set by current tenant/session and requires ready status and matching question ID. Frontend records click but sets pending attribution only if it actually sends. Host context is untrusted prompt material, never an authorization grant; multiline context parsing is only attribution compatibility.

Final source: `internal/application/service/message_suggestion.go`, `frontend/src/views/embed/EmbedChatCore.vue`, `frontend/src/composables/useEmbedChatSession.ts`, `frontend/src/utils/embedContext.ts`.

Actual full diff: [87](../diffs/87-f46c9905677b36a454aa6669a2619f9eecf9fd23.diff).
