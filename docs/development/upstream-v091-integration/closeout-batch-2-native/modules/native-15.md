# Native continuation 15

Frozen source: bb8431d9c906371b325e2e71038877036375663b

bd6c4a9b96c3a3c2bcba738269e5a891db302454 — BETTER_LOCAL

Complete692-line actual diff read, including218-line refresh/replay tests. Final SSE handshake throws a typed/name-matched StreamAuthError on401, shares one refresh queue with axios and retries once with captured abort controller plus generation fence. Embed requests never enter SPA refresh; a second401 after successful refresh surfaces an error without destroying new tokens. Final helper moves storage reads inside try/finally and best-effort clears each key even if storage throws, additionally resets Portal session and captures a normalized same-origin return target.

Final runStreamWithAuthRetry guards replay with isCurrent after refresh; raw SSE onerror rethrows auth errors and other errors do not retry. Axios has per-request _retry and excludes auth/refresh/public endpoints, avoiding refresh recursion. auth API maps access_token/refresh_token to shared helper's token/refreshToken shape. Return target rejects protocol-relative/backslash/external targets, login/register and preserves only same-origin path/query/hash; Portal event reset only increments reactive revisions. This review is bounded to refresh and handshake behavior, not all OA/SID flows.

No live auth refresh, chat/model call or tests were run. Refresh coordination is per SPA module, not cross-tab. Frontend assumes401 rejection occurs before chat side effects; this audit does not establish middleware ordering for every route or certify backend idempotency.
