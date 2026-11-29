package service

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	werrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/feishusafety"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// This server-owned interface is deliberately different from an error string.
type syntheticEmbeddingStageFailure struct{ cause error }

func (e syntheticEmbeddingStageFailure) Error() string               { return "synthetic embedding work failed" }
func (e syntheticEmbeddingStageFailure) Unwrap() error               { return e.cause }
func (syntheticEmbeddingStageFailure) SourceProcessingStage() string { return "embedding" }

func TestFeishuEmbeddingStageFailureClassification(t *testing.T) {
	t.Setenv("FEISHU_SAFE_INCREMENTAL_ENABLED", "true")
	ds := &types.DataSource{Type: "feishu_drive"}
	item := &types.FetchedItem{ExternalID: "synthetic-document"}
	for _, tc := range []struct {
		name  string
		cause error
		want  string
	}{
		{"deadline", context.DeadlineExceeded, "embedding_stage_timeout"},
		{"joined-deadline", errors.Join(errors.New("synthetic processing failure"),
			context.DeadlineExceeded), "embedding_stage_timeout"},
		{"grpc-deadline", status.Error(codes.DeadlineExceeded,
			"synthetic backend deadline"), "embedding_stage_timeout"},
		{"canceled", context.Canceled, "embedding_stage_interrupted"},
		{"unknown", errors.New("SYNTHETIC_SECRET must not enter the public code"), "embedding_stage_failed"},
		{"budget-busy", feishusafety.ErrBudgetBusy, "embedding_budget_busy"},
		{"budget-with-deadline", errors.Join(feishusafety.ErrBudgetBusy,
			context.DeadlineExceeded), "embedding_budget_busy"},
		{"source-verification", feishusafety.ErrSourceValidationUnavailable, "source_verification_unavailable"},
		{"provider-denied", &feishusafety.ProviderResponseError{
			Status: 403, Cause: errors.New("synthetic denied"),
		}, "embedding_provider_http_403"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wrapped := fmt.Errorf("synthetic outer: %w", syntheticEmbeddingStageFailure{cause: tc.cause})
			code, permanent := classifySourceReparseProcessingFailure(ds, item, wrapped)
			require.Equal(t, tc.want, code)
			require.False(t, permanent)
			require.ErrorIs(t, wrapped, tc.cause)
		})
	}
	t.Run("message-is-not-stage-proof", func(t *testing.T) {
		cause := errors.New("embedding context deadline exceeded")
		expected, _, _ := classifyKnowledgeParseFailure(cause)
		code, _ := classifySourceReparseProcessingFailure(ds, item, cause)
		require.Equal(t, expected, code)
		require.Equal(t, werrors.ErrCodeDocReaderParseFailed, code)
	})
	t.Run("regular-sync-isolation-not-broadened", func(t *testing.T) {
		require.Empty(t, feishuDocumentFailureCode(ds, item,
			annotateSourceEmbeddingFailure(context.DeadlineExceeded)))
	})
	t.Run("deleted-source-keeps-original-boundary", func(t *testing.T) {
		require.Empty(t, feishuDocumentFailureCode(ds,
			&types.FetchedItem{ExternalID: item.ExternalID, IsDeleted: true},
			syntheticEmbeddingStageFailure{cause: context.DeadlineExceeded}))
	})
}

func TestFeishuEmbeddingStageFailureAnnotation(t *testing.T) {
	require.NoError(t, annotateSourceEmbeddingFailure(nil))
	progress := &repository.FeishuEmbeddingProgress{Completed: 1, Total: 2}
	require.Same(t, progress, annotateSourceEmbeddingFailure(progress))
	wrappedProgress := fmt.Errorf("synthetic progress: %w", progress)
	require.Same(t, wrappedProgress, annotateSourceEmbeddingFailure(wrappedProgress))
	for _, cause := range []error{
		context.DeadlineExceeded, context.Canceled,
		feishusafety.ErrBudgetBusy, feishusafety.ErrClosed, types.ErrStaleSyncExecution,
		&repository.LegacyFenceError{Reason: "source_revision_content_conflict"},
	} {
		wrapped := annotateSourceEmbeddingFailure(cause)
		require.ErrorIs(t, wrapped, cause)
		var stage interface{ SourceProcessingStage() string }
		require.ErrorAs(t, wrapped, &stage)
		require.Equal(t, "embedding", stage.SourceProcessingStage())
	}
}

func TestFeishuEmbeddingStageFailureKeepsAuthorityFences(t *testing.T) {
	t.Setenv("FEISHU_SAFE_INCREMENTAL_ENABLED", "true")
	ds := &types.DataSource{Type: "feishu_drive"}
	item := &types.FetchedItem{ExternalID: "synthetic-document"}
	for _, cause := range []error{
		feishusafety.ErrClosed, types.ErrStaleSyncExecution,
		types.ErrLegacySourceRestricted, &repository.LegacyFenceError{Reason: "source_revision_content_conflict"},
	} {
		originalCode, originalPermanent := classifySourceReparseProcessingFailure(ds, item, cause)
		code, permanent := classifySourceReparseProcessingFailure(ds, item, annotateSourceEmbeddingFailure(cause))
		require.Equal(t, originalCode, code)
		require.Equal(t, originalPermanent, permanent)
	}
}
