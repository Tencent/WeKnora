package dialect

import "gorm.io/gorm"

const (
	// Postgres is the GORM dialector name for PostgreSQL.
	Postgres = "postgres"
	// SQLite is the GORM dialector name for SQLite.
	SQLite = "sqlite"
)

// Name returns the active GORM dialector name ("postgres", "sqlite", ...),
// or an empty string if db or its dialector is nil.
func Name(db *gorm.DB) string {
	if db == nil || db.Dialector == nil {
		return ""
	}
	return db.Dialector.Name()
}

// IsPostgres reports whether db uses the PostgreSQL GORM dialector.
func IsPostgres(db *gorm.DB) bool {
	return Name(db) == Postgres
}

// IsSQLite reports whether db uses the SQLite GORM dialector.
func IsSQLite(db *gorm.DB) bool {
	return Name(db) == SQLite
}
