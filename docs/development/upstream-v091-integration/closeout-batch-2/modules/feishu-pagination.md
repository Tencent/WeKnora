# feishu-pagination

Frozen source: `bb8431d9c906371b325e2e71038877036375663b`. Source review only; no tests/server/model/deployment.

Only the following listed commits are counted. Consult coverage.json for other commits in this functional chain; they remain pending unless separately reviewed.

## 75. 5614c04d88f2c28620a6bd3e16fc1093b9c54539 — BETTER_LOCAL

fix(feishu): stop Wiki pagination on repeated page tokens (#3645)

Wiki space/node listings track every returned continuation token and return an error on repeated tokens. Final implementation additionally errors on has_more with a missing token and escapes space/parent/page values.

Client.doRequest is the request boundary; ListWikiSpaces/ListWikiNodes return nil,error rather than a partial successful listing. This preserves safe sync behavior on cycles, with no page-count or global memory bound established by this commit. Tests were read, not run against Feishu.

Final source: `internal/datasource/connector/feishu/core/client.go`, `internal/datasource/connector/feishu/wiki/connector.go`.

Actual full diff: [75](../diffs/75-5614c04d88f2c28620a6bd3e16fc1093b9c54539.diff).
