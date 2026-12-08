package service

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestRecursiveWikiFolderCountsUseParentIdentity(t *testing.T) {
	// Unordered rows and a stale display path must not undercount descendants.
	folders := []*types.WikiFolder{
		{ID: "leaf", ParentID: "parent", Path: "stale/cache"},
		{ID: "manual", Path: "Manual"},
		{ID: "parent", Path: "Parent"},
	}
	got, err := recursiveFolderCounts(folders, map[string]int64{"": 3, "leaf": 7})
	require.NoError(t, err)
	require.Equal(t, map[string]int64{"leaf": 7, "parent": 7, "manual": 0}, got)
}

func TestRecursiveWikiFolderCountsRejectCorruption(t *testing.T) {
	for _, tc := range []struct {
		name    string
		folders []*types.WikiFolder
		direct  map[string]int64
	}{
		{"missing parent", []*types.WikiFolder{{ID: "child", ParentID: "missing"}}, nil},
		{"cycle", []*types.WikiFolder{{ID: "a", ParentID: "b"}, {ID: "b", ParentID: "a"}}, nil},
		{"missing page folder", nil, map[string]int64{"missing": 1}},
		{"duplicate", []*types.WikiFolder{{ID: "a"}, {ID: "a"}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := recursiveFolderCounts(tc.folders, tc.direct)
			require.Error(t, err)
			require.Nil(t, got, "corrupt counts must never be represented as zero")
		})
	}
}
