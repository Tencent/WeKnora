package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/requirementimpact"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// A contract bump must re-ingest a workbook whose bytes did not change, exactly
// like an embedding-model change does. Otherwise the already-synced 135 books
// would keep their heuristic (truncated) rows forever.
func TestUnchangedGitLabWorkbookRequiresSameContractRevision(t *testing.T) {
	previous := &types.Knowledge{Channel: types.ConnectorTypeGitLab, FileHash: "h1", EmbeddingModelID: "m1",
		Metadata: types.JSON(`{"gitlab_workbook_indexed":"1","gitlab_document_type":"config",` +
			`"config_contract_revision":"r1"}`)}
	require.True(t, unchangedGitLabWorkbook(previous, "h1", "config", "m1", "r1"))
	require.False(t, unchangedGitLabWorkbook(previous, "h1", "config", "m1", "r2"), "contract bump must invalidate")
	// Legacy rows indexed before the contract existed carry no revision.
	legacy := &types.Knowledge{Channel: types.ConnectorTypeGitLab, FileHash: "h1", EmbeddingModelID: "m1",
		Metadata: types.JSON(`{"gitlab_workbook_indexed":"1","gitlab_document_type":"config"}`)}
	require.False(t, unchangedGitLabWorkbook(legacy, "h1", "config", "m1", "r1"))
	// An uncovered workbook stays on the heuristic and carries no revision.
	require.True(t, unchangedGitLabWorkbook(legacy, "h1", "config", "m1", ""))
}

func TestReadDeclaredConfigWorkbookRevisionIsStableAndScoped(t *testing.T) {
	contract, err := requirementimpact.DefaultExportContract()
	require.NoError(t, err)
	require.Len(t, contract.Revision, 16)
	_, rev, err := readDeclaredConfigWorkbook(context.Background(), "x/项目配置表/G_怪物表.xlsx", nil)
	require.Error(t, err, "nil content cannot be parsed, but revision is already resolved")
	require.Equal(t, contract.Revision, rev)
	// A workbook the contract does not cover keeps the heuristic and reports no revision.
	_, rev, err = readDeclaredConfigWorkbook(context.Background(), "x/not-covered.xlsx", []byte("not xlsx"))
	require.Error(t, err)
	require.Equal(t, "", rev)
}
