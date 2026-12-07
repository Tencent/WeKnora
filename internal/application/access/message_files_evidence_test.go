package access

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestSearchResultEvidenceHandleMatchesExactCanonicalPath(t *testing.T) {
	const handle = "AbCdEfGhIjKlMnOpQrStUv"
	want := types.BuildResourcePath(handle)

	require.True(t, searchResultHasResourceHandle(&types.SearchResult{
		EvidenceHandles: []string{want},
	}, handle), "exact canonical path is citation evidence")

	require.False(t, searchResultHasResourceHandle(&types.SearchResult{
		EvidenceHandles: []string{want + "x"},
	}, handle), "a longer path is not a prefix match")
	require.False(t, searchResultHasResourceHandle(&types.SearchResult{
		EvidenceHandles: []string{types.ResourceScheme + "not-the-handle"},
	}, handle))
	require.False(t, searchResultHasResourceHandle(&types.SearchResult{
		Content: "see " + want[:len(want)-1],
	}, handle), "a truncated text reference still does not match")
	require.True(t, searchResultHasResourceHandle(&types.SearchResult{
		Content: "see " + want,
	}, handle), "text fields keep matching")
}
