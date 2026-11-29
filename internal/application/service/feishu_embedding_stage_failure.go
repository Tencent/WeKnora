package service

import (
	"context"
	"errors"
	"net"

	"github.com/Tencent/WeKnora/internal/application/repository"
	werrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/feishusafety"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type sourceEmbeddingStageFailure struct{ cause error }

func (e *sourceEmbeddingStageFailure) Error() string {
	return "source embedding/checkpoint stage failed: " + e.cause.Error()
}

func (e *sourceEmbeddingStageFailure) Unwrap() error               { return e.cause }
func (*sourceEmbeddingStageFailure) SourceProcessingStage() string { return "embedding" }

func annotateSourceEmbeddingFailure(err error) error {
	var progress *repository.FeishuEmbeddingProgress
	if err == nil || errors.As(err, &progress) {
		return err
	}
	return &sourceEmbeddingStageFailure{cause: err}
}

// This is scoped to the existing explicit reparse failure reporting path.
// It does not classify unknown regular-sync errors as document-local failures.
func classifySourceReparseProcessingFailure(
	ds *types.DataSource, item *types.FetchedItem, err error,
) (string, bool) {
	code, _, permanent := classifyKnowledgeParseFailure(err)
	if local := feishuDocumentFailureCode(ds, item, err); local != "" {
		return local, permanent
	}
	var fence *repository.LegacyFenceError
	if errors.Is(err, feishusafety.ErrClosed) ||
		errors.Is(err, types.ErrStaleSyncExecution) ||
		errors.Is(err, types.ErrLegacySourceRestricted) || errors.As(err, &fence) {
		return code, permanent
	}
	if errors.Is(err, utils.ErrSSRFRequestRejected) &&
		errors.Is(err, utils.ErrSSRFDNSVerificationUnavailable) {
		return werrors.ErrCodeSourceDNSVerificationUnavailable, false
	}
	if permanent {
		return code, permanent
	}
	var stage interface{ SourceProcessingStage() string }
	if !errors.As(err, &stage) || stage.SourceProcessingStage() != "embedding" {
		return code, permanent
	}
	var timeout net.Error
	if errors.Is(err, context.DeadlineExceeded) || status.Code(err) == codes.DeadlineExceeded ||
		errors.As(err, &timeout) && timeout.Timeout() {
		return werrors.ErrCodeEmbeddingStageTimeout, permanent
	}
	if errors.Is(err, context.Canceled) {
		return werrors.ErrCodeEmbeddingStageInterrupted, permanent
	}
	return werrors.ErrCodeEmbeddingStageFailed, permanent
}
