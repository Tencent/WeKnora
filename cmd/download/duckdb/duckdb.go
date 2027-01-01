package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"

	_ "github.com/duckdb/duckdb-go/v2"
)

// EnvDuckDBExtensionRepository optionally overrides the repository DuckDB
// installs extensions from.
//
// INSTALL fetches from http://extensions.duckdb.org by default. On networks
// that intercept cleartext egress, that request returns an HTML portal page
// rather than the gzip archive and the install fails with:
//
//	IO Error: Input is not a GZIP stream
//
// Setting this to an HTTPS URL or an internal mirror switches INSTALL to the
// documented `INSTALL <ext> FROM '<repo>'` form. Leaving it empty keeps the
// upstream behaviour.
const EnvDuckDBExtensionRepository = "DUCKDB_EXTENSION_REPOSITORY"

// duckdbExtensions is the list of DuckDB extensions required by WeKnora's
// data analysis tool. `spatial` is used for layer metadata (st_read_meta)
// so we can enumerate sheet names from Excel files, while `excel` provides
// the dedicated read_xlsx reader with proper type inference.
var duckdbExtensions = []string{"spatial", "excel"}

func downloadExtensions() {
	ctx := context.Background()

	sqlDB, err := sql.Open("duckdb", ":memory:")
	if err != nil {
		panic(err)
	}
	defer sqlDB.Close()

	repo := strings.TrimSpace(os.Getenv(EnvDuckDBExtensionRepository))

	for _, ext := range duckdbExtensions {
		// Prefer the documented FROM form over SET custom_extension_repository:
		// it is the form DuckDB recommends for a per-install override and does
		// not depend on a setting name that may change across versions.
		stmt := fmt.Sprintf("INSTALL %s;", ext)
		if repo != "" {
			// Escape single quotes so a repository URL cannot break the statement.
			stmt = fmt.Sprintf("INSTALL %s FROM '%s';", ext, strings.ReplaceAll(repo, "'", "''"))
		}
		if _, err := sqlDB.ExecContext(ctx, stmt); err != nil {
			panic(fmt.Errorf("failed to install %s extension: %w", ext, err))
		}
		if _, err := sqlDB.ExecContext(ctx, fmt.Sprintf("LOAD %s;", ext)); err != nil {
			panic(fmt.Errorf("failed to load %s extension: %w", ext, err))
		}
	}
}

func main() {
	downloadExtensions()
}
