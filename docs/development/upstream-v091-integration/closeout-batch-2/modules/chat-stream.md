# chat-stream

Frozen source: `bb8431d9c906371b325e2e71038877036375663b`. Source review only; no tests/server/model/deployment.

Only the following listed commits are counted. Consult coverage.json for other commits in this functional chain; they remain pending unless separately reviewed.

## 49. 3017145102a7a463b02c9eb4b2a5519ccebbb1ae — ALREADY_PRESENT

fix(frontend): stop seeding new answer events with prior-round text (#3386)

A new answer event seeds from message.content only when no other nonsuperseded answer event already carries nonblank text, preventing duplicate prior rounds during retry/continuation/finalization.

The final answer switch still creates and indexes events, appends incoming content, and recomposes fullContent. Resume-with-no-events still seeds; superseded answers do not block the seed. The read tests exercise these cases, but no live stream/model API was used.

Final source: `frontend/src/composables/useChatStreamHandler.ts`.

Actual full diff: [49](../diffs/49-3017145102a7a463b02c9eb4b2a5519ccebbb1ae.diff).
