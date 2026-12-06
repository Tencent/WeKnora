# wiki-fixtures

Frozen source: `bb8431d9c906371b325e2e71038877036375663b`. Source review only; no tests/server/model/deployment.

Only the following listed commits are counted. Consult coverage.json for other commits in this functional chain; they remain pending unless separately reviewed.

## 84. a570dffcfa51ad92a5c66a8260ceaaa831567dc0 — ALREADY_PRESENT

test(wiki): 表格夹具改用合成数据

The rewrite continuation fixture uses neutral member/company labels and a 90-row certificate ledger; continuation splits 1..61/62..90 and expects 92 Markdown rows including header and separator.

Read all changed fixture/expectation hunks and final fixture/tests. Logical continuation assertions remain, including final row, source evidence, natural stop and sentinel exclusion. Fixture sanitization is present; provider/model/business acceptance was not run.

Final source: `internal/application/service/wiki_page_rewrite_continuation_test.go`.

Actual full diff: [84](../diffs/84-a570dffcfa51ad92a5c66a8260ceaaa831567dc0.diff).
