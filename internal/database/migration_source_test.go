package database

import (
	"net/url"
	"path/filepath"
	"testing"

	"github.com/golang-migrate/migrate/v4/source"
	"github.com/stretchr/testify/require"
)

// Check both migration registries without requiring a live PostgreSQL server.
// Independently merged migrations must not reuse a version in either dialect.
func TestMigrationSourcesHaveUniqueVersions(t *testing.T) {
	root := sqliteRepoRoot(t)
	for _, dialect := range []string{"sqlite", "versioned"} {
		t.Run(dialect, func(t *testing.T) {
			// Build a real file URI: concatenating a Windows path after file://
			// makes the drive letter parse as a port.
			migrations, err := source.Open((&url.URL{Scheme: "file", Path: filepath.ToSlash(filepath.Join(root, "migrations", dialect))}).String())
			require.NoError(t, err)
			require.NoError(t, migrations.Close())
		})
	}
}
