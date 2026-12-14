package database

import (
	"os"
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
			migrations, err := source.Open(fileSourceURL(filepath.Join(root, "migrations", dialect)))
			require.NoError(t, err)
			require.NoError(t, migrations.Close())
		})
	}
}

// The file source reads the URL through net/url before touching the disk, so a
// directory it cannot represent is reported as a parse error rather than a
// missing path. Windows drive letters are exactly that case: "E:\repo\x"
// concatenated verbatim leaves "E:" to be read as host:port. Opening a real
// directory and reading its first version proves the path survived the URL
// round trip instead of being truncated to a prefix.
func TestFileSourceURLResolvesTheDirectory(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(
		filepath.Join(dir, "000001_probe.up.sql"), []byte("SELECT 1;\n"), 0o600,
	))
	src, err := source.Open(fileSourceURL(dir))
	require.NoError(t, err)
	defer func() { require.NoError(t, src.Close()) }()

	version, err := src.First()
	require.NoError(t, err)
	require.Equal(t, uint(1), version)
}

// A caller may hand in a source URL of its own; the conversion must not prefix
// the scheme a second time.
func TestFileSourceURLKeepsAnExistingScheme(t *testing.T) {
	const url = "file:///srv/weknora/migrations"
	require.Equal(t, url, fileSourceURL(url))
}
