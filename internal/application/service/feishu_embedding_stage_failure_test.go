package service

import (
	"context"
	"errors"
	"fmt"
	"testing"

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
		{"joined-deadline", errors.Join(errors.New("synthetic processing failure"), context.DeadlineExceeded), "embedding_stage_timeout"},
		{"grpc-deadline", status.Error(codes.DeadlineExceeded, "synthetic backend deadline"), "embedding_stage_timeout"},
		{"canceled", context.Canceled, "embedding_stage_interrupted"},
		{"unknown", errors.New("SYNTHETIC_SECRET must not enter the public code"), "embedding_stage_failed"},
		{"budget-busy", feishusafety.ErrBudgetBusy, "embedding_budget_busy"},
		{"source-verification", feishusafety.ErrSourceValidationUnavailable, "source_verification_unavailable"},
		{"provider-denied", &feishusafety.ProviderResponseError{Status: 403, Cause: errors.New("synthetic denied")}, "embedding_provider_http_403"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wrapped := fmt.Errorf("synthetic outer: %w", syntheticEmbeddingStageFailure{cause: tc.cause})
			require.Equal(t, tc.want, feishuDocumentFailureCode(ds, item, wrapped))
			require.ErrorIs(t, wrapped, tc.cause)
		})
	}
	t.Run("message-is-not-stage-proof", func(t *testing.T) {
		require.Empty(t, feishuDocumentFailureCode(ds, item, errors.New("embedding context deadline exceeded")))
	})
	t.Run("deleted-source-keeps-original-boundary", func(t *testing.T) {
		require.Empty(t, feishuDocumentFailureCode(ds,
			&types.FetchedItem{ExternalID: item.ExternalID, IsDeleted: true},
			syntheticEmbeddingStageFailure{cause: context.DeadlineExceeded}))
	})
}
