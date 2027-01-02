package session

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMatchApprovedDirAcceptsOnlyApprovedAbsolutePaths(t *testing.T) {
	base := t.TempDir()
	myProject := filepath.Join(base, "My Project")
	other := filepath.Join(base, "Other")
	approved := []string{myProject, " " + other + " ", ""}

	got, ok := MatchApprovedDir(myProject, approved)
	require.True(t, ok)
	require.Equal(t, myProject, got)

	got, ok = MatchApprovedDir("  "+myProject+string(filepath.Separator)+"  ", approved)
	require.True(t, ok, "trailing separator and padding must still match")
	require.Equal(t, myProject, got)

	got, ok = MatchApprovedDir(other, approved)
	require.True(t, ok, "an approved entry is cleaned before comparison")
	require.Equal(t, other, got)

	for _, bad := range []string{
		"",
		"relative/dir",
		filepath.Join(myProject, "nested"),
		filepath.Join(base, "Unapproved"),
	} {
		_, ok := MatchApprovedDir(bad, approved)
		require.False(t, ok, bad)
	}
}

func TestMatchApprovedDirRejectsEverythingWithoutApprovals(t *testing.T) {
	_, ok := MatchApprovedDir(filepath.Join(t.TempDir(), "My Project"), nil)
	require.False(t, ok)
}
