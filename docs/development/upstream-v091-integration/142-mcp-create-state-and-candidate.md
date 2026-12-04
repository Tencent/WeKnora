# MCP creation state and next release candidate

Upstream `89e3273daf3c11f1a4498183b75c8257efd8db6c` fixes explicitly disabled MCP services becoming enabled during ORM insertion. Adapt its two production changes: initialize the HTTP request default to true before binding, and remove GORM's Go zero-value replacement. Existing SQL defaults and historical records remain unchanged; no migration is required. Tenant ownership, secret-free responses, SSRF validation, OAuth, tool approval and Personal MCP protocols remain unchanged.

The identical upstream SQLite/API contracts reproduce two baseline failures at `e4c5111b358aa685d233810f0ae33c22b5eaf3ec`: disabled persistence and omitted HTTP default. Three other leaf controls pass. The candidate passes the same five leaf cases three times (15 PASS, zero failures/skips). A further PostgreSQL contract retains the deployed SQL DEFAULT true, verifies explicit false after read-back, and checks enabled-only visibility and tenant isolation. PostgreSQL/race execution is NOT_RUN locally and is required in the dedicated cloud workflow before merge. These are controlled regressions, not business quality measurements.

## Previous fixes and release boundary

- #483 merged as `01a8d1ae17fdd57113e0954510189bacc937e1e4`: 33 successful CI checks, three skipped. Actual ParadeDB tests verify keyword SQL NULL and malformed-vector rejection. Exact cloud native binary additionally passed two roots/six leaf cases in the existing marked test database on 172.30.232.42; zero fixture tables remain. Initial missing-extension precheck and missing-Jieba initialization failures are retained separately; no business records or model calls were used.
- #484 merged as `e4c5111b358aa685d233810f0ae33c22b5eaf3ec`: 18 successful CI checks, three skipped. Verified workflow artifact contains eight reproduced baseline HTTP side-effect failures, 30 candidate leaf passes and 155 related test passes. Unknown remote outcomes do not trigger a blind second tool call. This does not claim end-to-end exactly-once semantics across external transports or new user intents.
- Release source is frozen at `e4c5111b358aa685d233810f0ae33c22b5eaf3ec`. Native material [47368933664](https://github.com/suoak/WeKnora/actions/runs/47368933664), APP/frontend images [47368942029](https://github.com/suoak/WeKnora/actions/runs/47368942029), and DocReader [47368949360](https://github.com/suoak/WeKnora/actions/runs/47368949360) are building in cloud. Dispatch is not build success. This MCP creation fix is outside that frozen release source.

## Delivery status

| Scope | Source | CI | Test deployment | Real business acceptance | Production |
|---|---|---|---|---|---|
| #483 index scope and SQL NULL | MERGED | PASS | NOT_RUN for merged runtime; bounded native PG PASS | NOT_RUN | NOT_RUN |
| #484 tool outcome safety | MERGED | PASS | NOT_RUN | NOT_RUN | NOT_RUN |
| Explicit MCP creation state | CANDIDATE | NOT_RUN at initial submission | NOT_RUN | NOT_RUN | NOT_RUN |
| Frozen e4c5111b release | FROZEN | BUILDING | NOT_RUN | NOT_RUN | NOT_RUN |

The existing single test environment remains `b7970c514ed3a7bc6d0ad32e7310a56c9346089c`, schema3059. A later switch must verify uniform component provenance and migration3060. No test-host image build, extra container, MySQL operation or production release was performed for this fix. Real private-corpus A/B, full300 business evaluation, raw business Office fidelity and financial gains remain NOT_RUN.
