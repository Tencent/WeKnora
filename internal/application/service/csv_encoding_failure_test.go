package service

import (
	"fmt"
	"testing"

	"github.com/Tencent/WeKnora/internal/infrastructure/docparser"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

func TestCSVEncodingFailurePersistsBeforeStoppingRetries(t *testing.T) {
	ctx := types.WithTaskRetryMetadata(t.Context(), 0, 3)
	cause := fmt.Errorf("csv conversion failed: %w", docparser.ErrCSVEncoding)
	failure, _ := knowledgeParseFailureState(ctx, cause, false)
	require.Equal(t, "file_encoding_unsupported", failure.Code)
	require.Equal(t, "check_file_format", failure.Action)
	require.False(t, failure.AutoRetry)
	knowledge := &types.Knowledge{ID: "encoding-document", TenantID: 7, FilePath: "unchanged-original"}
	repo := &parseFailureRepository{current: &types.Knowledge{
		ID: knowledge.ID, TenantID: 7, FilePath: knowledge.FilePath, ParseStatus: types.ParseStatusProcessing,
	}}
	svc := &knowledgeService{repo: repo}
	_, err := svc.recordKnowledgeParseFailure(ctx, knowledge, cause, false)
	require.ErrorIs(t, err, asynq.SkipRetry)
	require.ErrorIs(t, err, docparser.ErrCSVEncoding)
	require.Equal(t, 1, repo.writes)
	require.Equal(t, types.ParseStatusFailed, repo.current.ParseStatus)
	require.Equal(t, "unchanged-original", repo.current.FilePath)
}
