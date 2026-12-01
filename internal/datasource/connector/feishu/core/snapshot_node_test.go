package core

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type directSnapshotOps struct {
	documentFetchOps
	current string
	failure error
	lookups int
}

func (o *directSnapshotOps) CurrentNode(context.Context, *Client, string, string) (string, error) {
	o.lookups++
	return o.current, o.failure
}

func TestSnapshotNodeDirectProofRefetchesAndNeverFallsBackOnFailure(t *testing.T) {
	ops := &directSnapshotOps{current: "target"}
	config := &types.DataSourceConfig{ResourceIDs: []string{"root"}}
	item, err := FetchDocumentEngine(context.Background(), &Client{}, config, "root", "target", ops)
	require.NoError(t, err)
	_, err = item.CurrentSnapshot(context.Background())
	require.NoError(t, err)
	require.Equal(t, 2, ops.lookups)
	require.Equal(t, 2, ops.fetches)
	require.Zero(t, ops.lists, "a direct membership proof must not traverse the entire source")
	ops.failure = ErrPermission
	_, err = item.CurrentSnapshot(context.Background())
	require.ErrorIs(t, err, ErrPermission)
	require.Equal(t, 2, ops.fetches, "denied membership must not fetch the old object")
	ops.failure, ops.current = nil, "different"
	_, err = item.CurrentSnapshot(context.Background())
	require.Error(t, err)
	require.Equal(t, 2, ops.fetches)
	require.Zero(t, ops.lists, "failed direct identity proof must not fall back to broader listing")
}

func TestStreamingSnapshotUsesDirectProofAfterItsInitialInventory(t *testing.T) {
	t.Setenv("KNOWHUB_FEISHU_LATEST_CONTENT", "true")
	ops := &directSnapshotOps{
		documentFetchOps: documentFetchOps{nodes: []string{"target"}}, current: "target",
	}
	handler := &deferralTestHandler{}
	_, err := runSync(context.Background(), &Client{}, &types.DataSourceConfig{}, []string{"root"}, nil, handler, ops)
	require.NoError(t, err)
	require.Len(t, handler.items, 1)
	_, err = handler.items[0].CurrentSnapshot(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, ops.lists, "retain the original inventory, not one full listing per proof")
	require.Equal(t, 1, ops.lookups)
}
