# database-docs

Frozen source: `bb8431d9c906371b325e2e71038877036375663b`. Source review only; no tests/server/model/deployment.

Only the following listed commits are counted. Consult coverage.json for other commits in this functional chain; they remain pending unless separately reviewed.

## 51. a62a51e6b0225ebd3edd1b6d56c1ea80efa54ba1 — ALREADY_PRESENT

docs(db): stop claiming MySQL is a supported DB_DRIVER

Environment comments and MySQL migration README correctly state that the MySQL script is unwired; the schema doc changes the legacy script core-table count from seven to ten.

Read final initDatabase switch: only postgres and sqlite have branches; default returns unsupported database driver. Doris MySQL protocol use does not provide an application MySQL database. No MySQL schema or production database action was performed.

Final source: `.env.example`, `migrations/mysql/README.md`, `website-docs/06-development/02-database-schema.md`, `internal/container/container.go`.

Actual full diff: [51](../diffs/51-a62a51e6b0225ebd3edd1b6d56c1ea80efa54ba1.diff).
