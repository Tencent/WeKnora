package service

import (
	"context"

	"github.com/Tencent/WeKnora/internal/perftrace"
)

// Preserve the original sentinel chain and operation outcome. Fixed labels are
// diagnostics only; they must never grant access, cause retries or skip a fence.
func portalOperationFailure(
	_ context.Context, stage perftrace.FailureStage, cause perftrace.FailureCause, err error,
) error {
	// A caller may intentionally exclude an unavailable source and return
	// partial results. Record only when the annotated error reaches a terminal
	// tool boundary, so a recovered/excluded candidate is not a tool failure.
	return perftrace.WithFailure(stage, cause, err)
}
