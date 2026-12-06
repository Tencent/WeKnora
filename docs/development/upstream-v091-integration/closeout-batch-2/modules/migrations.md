# migrations

Frozen source: `bb8431d9c906371b325e2e71038877036375663b`. Source review only; no tests/server/model/deployment.

Only the following listed commits are counted. Consult coverage.json for other commits in this functional chain; they remain pending unless separately reviewed.

## 46. 2a40cc37c016776a9399301ab57a8fbc33264829 — BETTER_LOCAL

fix(migrations): renumber the context checkpoint migration to 000105

The collision fix separated upstream skill version 104 and checkpoint version 105. Frozen KnowHub uses canonical versioned 003012/003013 and SQLite 003011, mapped explicitly in migration-map.json; checkpoint SQL keeps JSONB/Postgres and TEXT/SQLite behavior.

Current migration-directory loader test remains and normalizes Windows file URL slashes. Inspected canonical mapping and SQL rather than treating disappeared 000105 filenames as missing functionality. Static duplicate-version check is recorded separately; no database migration was run, and deployed dirty/legacy schemas are not certified.

Final source: `migrations/migration-map.json`, `migrations/versioned/003013_message_context_checkpoint.up.sql`, `migrations/versioned/003013_message_context_checkpoint.down.sql`, `migrations/sqlite/003011_message_context_checkpoint.up.sql`, `internal/database/migration_versions_test.go`.

Actual full diff: [46](../diffs/46-2a40cc37c016776a9399301ab57a8fbc33264829.diff).
