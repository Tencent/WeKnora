// Package migrations embeds versioned PostgreSQL and SQLite SQL migration files.
package migrations

import "embed"

// VersionedFS embeds PostgreSQL versioned migration SQL files.
//
//go:embed versioned/*.sql
var VersionedFS embed.FS

// SQLiteFS embeds SQLite migration SQL files.
//
//go:embed sqlite/*.sql
var SQLiteFS embed.FS

// RetrieverFS embeds the retrieval-index migration SQL files. These use a
// separate version table (retriever_schema_migrations) so they can run on the
// same database as the business migrations.
//
//go:embed retriever/*.sql
var RetrieverFS embed.FS
