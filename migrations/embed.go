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
