package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestGitLabConfigTableCannotFallThroughToDocumentIngest(t *testing.T) {
	// No knowledge service: any attempt to look up or write a document fails the test.
	svc := &DataSourceService{}
	ds := &types.DataSource{Type: types.ConnectorTypeGitLab}
	item := &types.FetchedItem{
		ExternalID: "gitlab:table", FileName: "table.xlsx", Content: []byte{1},
		Metadata: map[string]string{types.MetaKeyGitLabDocumentType: "config"},
	}
	result := &types.SyncResult{}
	nonBlocking, err := svc.applyFetchedItem(context.Background(), ds, item, nil, result)
	require.NoError(t, err)
	require.True(t, nonBlocking)
	require.Equal(t, "invalid_gitlab_workbook", result.Errors[0].Code)
	require.Equal(t, 1, result.Failed)
}
