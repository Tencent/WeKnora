package database

import (
	"github.com/Tencent/WeKnora/internal/database/dialect"
	"gorm.io/gorm"
)

const (
	// DialectPostgres is the GORM dialector name for PostgreSQL.
	DialectPostgres = dialect.Postgres
	// DialectSQLite is the GORM dialector name for SQLite.
	DialectSQLite = dialect.SQLite
)

// DialectName returns the active GORM dialector name ("postgres", "sqlite", ...),
// or an empty string if db or its dialector is nil.
func DialectName(db *gorm.DB) string {
	return dialect.Name(db)
}

// IsPostgres reports whether db uses the PostgreSQL GORM dialector.
func IsPostgres(db *gorm.DB) bool {
	return dialect.IsPostgres(db)
}

// IsSQLite reports whether db uses the SQLite GORM dialector.
func IsSQLite(db *gorm.DB) bool {
	return dialect.IsSQLite(db)
}
