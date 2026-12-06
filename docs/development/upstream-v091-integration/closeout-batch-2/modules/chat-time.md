# chat-time

Frozen source: `bb8431d9c906371b325e2e71038877036375663b`. Source review only; no tests/server/model/deployment.

Only the following listed commits are counted. Consult coverage.json for other commits in this functional chain; they remain pending unless separately reviewed.

## 61. b57c362667e2436645e29066c9d91fd716a2e58b — ALREADY_PRESENT

fix(chat): show full date for older message timestamps (#3576)

User message <time> displays time-only for today and fullTimestamp for older messages; datetime and full title remain.

Read final template branch. This is display formatting using existing timestamp computation, not a change to stored chronology or retention.

Final source: `frontend/src/views/chat/components/usermsg.vue`.

Actual full diff: [61](../diffs/61-b57c362667e2436645e29066c9d91fd716a2e58b.diff).
