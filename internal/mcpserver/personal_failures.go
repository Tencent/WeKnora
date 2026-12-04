package mcpserver

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/perftrace"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/mark3labs/mcp-go/mcp"
	"gorm.io/gorm"
)

// Opaque service errors stay unknown. In particular ErrForbidden and the old
// generic "resource denied or unavailable" cover more than authorization.
func personalFailure(ctx context.Context, stage perftrace.FailureStage, err error) (*mcp.CallToolResult, error) {
	cause := perftrace.CauseUnknown
	switch {
	case errors.Is(err, types.ErrLegacySourceRestricted), errors.Is(err, types.ErrExactDocumentScope):
		cause = perftrace.CauseSourceProof
	case errors.Is(err, gorm.ErrRecordNotFound), errors.Is(err, sql.ErrNoRows), errors.Is(err, access.ErrNotFound):
		cause = perftrace.CauseMetadataMissing
	case errors.Is(err, access.ErrUnauthorized), errors.Is(err, access.ErrOwnershipForbidden):
		cause = perftrace.CausePermissionDenied
	}
	perftrace.RecordFailure(ctx, stage, perftrace.WithFailure(stage, cause, err))
	return mcp.NewToolResultError(safePersonalFailureText(ctx)), nil
}

func safePersonalFailureText(ctx context.Context) string {
	const prefix = "resource denied or unavailable. "
	if failure, ok := perftrace.FailureFromContext(ctx); ok {
		switch failure.Cause {
		case "request_deadline", "execution_budget_exhausted":
			return prefix + "The tool time budget ended; no verified result was returned."
		case "context_canceled", "stream_interrupted":
			return prefix + "The tool call was interrupted; no verified result was returned."
		case "source_proof_failed":
			return prefix + "Source verification could not be completed."
		case "database_query_failed", "dependency_unavailable", "connection_wait":
			return prefix + "A tool dependency could not complete the request."
		case "permission_denied", "key_invalid", "user_inactive":
			return prefix + "Current authorization did not permit this operation."
		}
	}
	return prefix + "The tool could not complete; this does not establish that the knowledge is absent."
}
