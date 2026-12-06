# citation-ui

Frozen source: `bb8431d9c906371b325e2e71038877036375663b`. Source review only; no tests/server/model/deployment.

Only the following listed commits are counted. Consult coverage.json for other commits in this functional chain; they remain pending unless separately reviewed.

## 62. d69df50b7a879b067707cab50a504069192fef40 — ALREADY_PRESENT

fix(chat): align knowledge citation hover with outline cards

Knowledge citation floats receive a --kb class and bounded card dimensions, font/spacing/shadow, wrap-anywhere and reduced-motion handling; web floats retain their template.

Final ChatCitationFloat and shared CSS retain the class and modifier. Titles/content use escaped interpolation. Fetch authorization and citation identity are outside this CSS-only commit.

Final source: `frontend/src/components/ChatCitationFloat.vue`, `frontend/src/components/css/chat-citations.less`.

Actual full diff: [62](../diffs/62-d69df50b7a879b067707cab50a504069192fef40.diff).

## 78. 47773b5bd1fc33ecbe96d11824d4aa4b97ae2438 — ALREADY_PRESENT

fix(frontend): initialize chat citation popover after botmsg props

botmsg defines props before calling useChatCitationPopover, so the sessionId getter can be evaluated synchronously without temporal-dead-zone failure.

Final shared composable watches getCacheScope with flush:sync and binds/unbinds on lifecycle changes, confirming setup ordering matters. The new test compiles actual SFC callers with the real composable chain, stubbing unrelated imports; this is not a broad citation security certification.

Final source: `frontend/src/views/chat/components/botmsg.vue`, `frontend/src/composables/useCitationPopover.ts`, `frontend/src/composables/useChatCitationPopover.ts`.

Actual full diff: [78](../diffs/78-47773b5bd1fc33ecbe96d11824d4aa4b97ae2438.diff).
