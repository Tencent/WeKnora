# chat-scroll

Frozen source: `bb8431d9c906371b325e2e71038877036375663b`. Source review only; no tests/server/model/deployment.

Only the following listed commits are counted. Consult coverage.json for other commits in this functional chain; they remain pending unless separately reviewed.

## 20. 79f6d4e269cedb9b1787b990d062f3ed1f955930 — BETTER_LOCAL

fix(chat): prevent pending steer messages from jittering during streaming

ResizeObserver follows scrollHeight synchronously before paint, unless the user intentionally scrolled up; desktop and embed callers use the two-argument API.

Final implementation observes both viewport and content wrapper, disconnects on unmount, and works with the later independent composer/spacer layout. It extends the original first-child-only observer. Browser animation/render acceptance was not run.

Final source: `frontend/src/composables/useStickyBottomOnResize.ts`, `frontend/src/composables/useEmbedChatSession.ts`, `frontend/src/views/chat/index.vue`.

Actual full diff: [20](../diffs/20-79f6d4e269cedb9b1787b990d062f3ed1f955930.diff).

## 63. fbf9f54b6a1102c50b48b3437c93ffbe57f6ccf1 — BETTER_LOCAL

fix(chat): prevent overscroll bounce from moving composer

The initial overscroll-behavior:none workaround is superseded by 4afda18e: final chat uses contain and an independent absolute composer outside the bouncing scroller.

Read both full diffs and final structure. The reserved content spacer, composer height and scrollbar gutter preserve the last message and alignment. Reapplying none alone would erase intended native message bounce; behavior requires the complete layout chain.

Final source: `frontend/src/views/chat/index.vue`, `frontend/src/composables/useChatQuestionMinimap.ts`.

Actual full diff: [63](../diffs/63-fbf9f54b6a1102c50b48b3437c93ffbe57f6ccf1.diff).

## 65. 4afda18ec1ae3a166ab75cbb9b0c270f155929d0 — ALREADY_PRESENT

fix(chat): keep composer fixed while messages overscroll

Composer is outside chat_scroll_box and positioned absolutely; ResizeObserver measures composer and scroller, sets reserved height/gutter, and content ::after reserves the composer space.

Question minimap uses scrollPaddingBottom for the overlaid composer. Sticky-bottom observes wrapper changes. Native overscroll is contain; no persistence or access semantics change. Browser bounce/resize verification not run.

Final source: `frontend/src/views/chat/index.vue`, `frontend/src/composables/useChatQuestionMinimap.ts`, `frontend/src/composables/useStickyBottomOnResize.ts`.

Actual full diff: [65](../diffs/65-4afda18ec1ae3a166ab75cbb9b0c270f155929d0.diff).

## 83. 4df7ccbb4f650082331452a92b52854f8922da2a — ALREADY_PRESENT

fix(chat): drop stale minimap-target class binding

The stale is-minimap-target binding is absent from final user message rows; data-message-id remains.

Final jumpToQuestion still uses the data attribute (CSS.escape on ID). This removes an undeclared reactive name without dropping minimap jump anchors.

Final source: `frontend/src/views/chat/index.vue`.

Actual full diff: [83](../diffs/83-4df7ccbb4f650082331452a92b52854f8922da2a.diff).
