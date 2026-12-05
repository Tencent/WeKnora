package session

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMatchApprovedDirAcceptsOnlyApprovedAbsolutePaths(t *testing.T) {
	root := t.TempDir()
	mine := filepath.Join(root, "My Project")
	other := filepath.Join(root, "Other")
	approved := []string{mine, " " + other + " ", ""}

	got, ok := MatchApprovedDir(mine, approved)
	require.True(t, ok)
	require.Equal(t, mine, got)

	got, ok = MatchApprovedDir("  "+mine+string(filepath.Separator)+"  ", approved)
	require.True(t, ok, "trailing separator and padding must still match")
	require.Equal(t, filepath.Clean(mine), got)

	got, ok = MatchApprovedDir(other, approved)
	require.True(t, ok, "an approved entry is cleaned before comparison")
	require.Equal(t, other, got)

	for _, bad := range []string{
		"",
		"relative/dir",
		filepath.Join(mine, "nested"),
		filepath.Join(root, "Unapproved"),
	} {
		_, ok := MatchApprovedDir(bad, approved)
		require.False(t, ok, bad)
	}
}

func TestMatchApprovedDirRejectsEverythingWithoutApprovals(t *testing.T) {
	_, ok := MatchApprovedDir(filepath.Join(t.TempDir(), "My Project"), nil)
	require.False(t, ok)
}
