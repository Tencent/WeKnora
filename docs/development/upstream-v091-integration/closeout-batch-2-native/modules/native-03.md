# Native continuation 3

Frozen source: bb8431d9c906371b325e2e71038877036375663b

816bb3c982355ef95c1f7a06040b78189eb16e40 — BETTER_LOCAL

Complete732-line actual diff read in1..400/401..732, including formatting hunks and five race/lifecycle unit cases. Final sidebar renders running marker with localized aria status and reduced-motion style. Shared activity store tracks per-session generation beyond navigation, polls detached sessions every5seconds, fences stale responses by entry identity and clears auth/workspace changes. Final chat integration improves original behavior by tracking generation/recovery rather than a lingering SSE transport, and scans for incomplete assistant rows even when trailing row is an injected user message.

Final state update replaces entries; detach retains message identity; pending Set prevents same-session overlapping poll. Finished/missing known assistant removes marker;3transient failures abandon marker. clearData/unmount detaches before blanking activitySessionId and stopping transport, avoiding old-session state wipe. Menu clears deleted/message-cleared entries and unregisters interval. Poll calls existing authenticated recent-message endpoint with limit20; MessageService validates loadSessionForRead with tenant/user before querying messages. This is UI progress observation, not a durable task ledger.

No concurrency/browser/API test executed. State is memory-only; a page reload does not reconstruct every background session. Twenty-message window and failure threshold can clear marker without proving model completion; never use spinner as task/provider execution status.
