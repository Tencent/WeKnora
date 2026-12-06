# mcp-proxy

Frozen source: `bb8431d9c906371b325e2e71038877036375663b`. Source review only; no tests/server/model/deployment.

Only the following listed commits are counted. Consult coverage.json for other commits in this functional chain; they remain pending unless separately reviewed.

## 56. 733fdd69a6515fb518919629eea5bda5a226c227 — ALREADY_PRESENT

fix(mcp): proxy server endpoints through frontend gateways

Nginx has ^~ /mcp/ forwarding unchanged URI through shared HTTP/1.1 streaming config; Vite dev and preview both proxy /mcp/ with one-hour timeouts. CI includes the supplied proxy checks.

Shared config disables buffering/cache, preserves public Host/forwarded headers and does not override Authorization/MCP headers. Bearer auth remains the backend MCP endpoint responsibility. Read tests include POST/GET/DELETE, authorization failures, protocol headers and early SSE delivery; no test gateway/server was started. This does not audit the complete MCP server feature commit.

Final source: `frontend/nginx.conf`, `frontend/nginx-api-proxy.conf`, `frontend/vite.config.ts`, `.github/workflows/frontend.yml`.

Actual full diff: [56](../diffs/56-733fdd69a6515fb518919629eea5bda5a226c227.diff).
