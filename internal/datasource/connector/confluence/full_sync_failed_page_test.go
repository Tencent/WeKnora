package confluence

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

// Adapt the upstream #5431 contract to the existing enterprise stream fixtures.
// A failed refresh must preserve deletion ownership without claiming freshness.
func TestConfluenceFullSyncKeepsFailedPageForDeletionReconciliation(t *testing.T) {
	const failed = "failed"
	const surviving = "surviving"
	previous := streamCursor(map[string]string{failed: "v:1", surviving: "v:1"})
	first := &streamAPI{
		pages: []streamPage{
			{id: failed, title: "Specification", version: 2},
			{id: surviving, title: "Other", version: 1},
		},
		bodyStatus: map[string]int{failed: http.StatusForbidden},
	}
	partial := &captureHandler{}
	next, err := newStreamConnector(first).FetchFullStream(t.Context(), streamConfig(), previous, partial)
	require.NoError(t, err)
	require.Len(t, partial.items, 2)
	require.Equal(t, failed, partial.items[0].ExternalID)
	require.Empty(t, partial.items[0].Content)
	require.False(t, partial.items[0].IsDeleted)
	require.Equal(t, "confluence_auth_or_permission", partial.items[0].Metadata["error_reason_code"])
	version, owned := decodeCursor(next).SpacePages["1"][failed]
	require.True(t, owned, "failed full refresh must retain prior deletion ownership")
	require.Empty(t, version, "failure must not mark the body as refreshed")

	t.Run("later deletion", func(t *testing.T) {
		second := &streamAPI{pages: []streamPage{{id: surviving, title: "Other", version: 1}}}
		result := &captureHandler{}
		_, err := newStreamConnector(second).FetchStream(t.Context(), streamConfig(), next, result)
		require.NoError(t, err)
		require.Len(t, result.items, 1, "previously indexed failed page still requires deletion reconciliation")
		require.Equal(t, failed, result.items[0].ExternalID)
		require.True(t, result.items[0].IsDeleted)
		require.Zero(t, second.bodyCalls)
	})
	t.Run("later retry", func(t *testing.T) {
		second := &streamAPI{pages: first.pages}
		result := &captureHandler{}
		fresh, err := newStreamConnector(second).FetchStream(t.Context(), streamConfig(), next, result)
		require.NoError(t, err)
		require.Len(t, result.items, 1)
		require.Equal(t, failed, result.items[0].ExternalID)
		require.NotEmpty(t, result.items[0].Content)
		require.False(t, result.items[0].IsDeleted)
		require.Equal(t, 1, second.bodyCalls)
		require.Equal(t, "v:2", decodeCursor(fresh).SpacePages["1"][failed])
	})
}
