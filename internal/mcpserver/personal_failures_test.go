package mcpserver

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/perftrace"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestPersonalFailureClassificationsRemainDistinct(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{access.ErrForbidden, "unknown_execution_error"},
		{errors.New("resource denied or unavailable"), "unknown_execution_error"},
		{gorm.ErrRecordNotFound, "metadata_missing"},
		{context.Canceled, "context_canceled"},
		{context.DeadlineExceeded, "request_deadline"},
		{access.ErrOwnershipForbidden, "permission_denied"},
	} {
		ctx, _ := perftrace.New(context.Background())
		result, err := personalFailure(ctx, perftrace.FailureMetadataHydration, tc.err)
		require.NoError(t, err)
		require.True(t, result.IsError)
		require.Equal(t, tc.want, usageError(ctx, result, nil))
	}
	result := mcp.NewToolResultError("resource denied or unavailable")
	require.Equal(t, "unknown_execution_error", usageError(context.Background(), result, nil))
}

type interruptedUsageWriter struct{ header http.Header }

func (w *interruptedUsageWriter) Header() http.Header { return w.header }
func (w *interruptedUsageWriter) WriteHeader(int)     {}
func (w *interruptedUsageWriter) Write(p []byte) (int, error) {
	return len(p) - 1, nil
}

func TestPersonalFailureRecordsShortWriteWithoutRetryingOrChangingResult(t *testing.T) {
	ctx, _ := perftrace.New(context.Background())
	writer := &usageHTTPWriter{
		ResponseWriter: &interruptedUsageWriter{header: http.Header{}}, ctx: ctx,
	}
	n, err := writer.Write([]byte("frame"))
	require.NoError(t, err)
	require.Equal(t, 4, n)
	failure, ok := perftrace.FailureFromContext(ctx)
	require.True(t, ok)
	require.Equal(t, "transport", failure.Stage)
	require.Equal(t, "stream_interrupted", failure.Cause)
}

func TestPersonalFailureBoundaryKeepsPrivateErrorsOpaque(t *testing.T) {
	ctx, trace := perftrace.New(context.Background())
	handler := personalToolBoundary(func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return nil, errors.New("private-object credential-token SQL-password")
	})
	result, err := handler(ctx, mcp.CallToolRequest{})
	require.NoError(t, err)
	require.True(t, result.IsError)
	text := result.Content[0].(mcp.TextContent).Text
	require.NotContains(t, text, "private-object")
	require.NotContains(t, text, "credential-token")
	require.NotContains(t, text, "SQL-password")
	require.Contains(t, text, "does not establish")
	require.Equal(t, "unknown_execution_error", usageError(ctx, result, nil))
	require.NotNil(t, trace.Summary()["failure"])
}

func TestPersonalFailureBoundaryRecordsPanicWithoutPayload(t *testing.T) {
	ctx, _ := perftrace.New(context.Background())
	handler := personalToolBoundary(func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		panic("private-object credential-token")
	})
	result, err := handler(ctx, mcp.CallToolRequest{})
	require.NoError(t, err)
	require.True(t, result.IsError)
	require.False(t, strings.Contains(result.Content[0].(mcp.TextContent).Text, "credential-token"))
	require.Equal(t, "internal_panic", usageError(ctx, result, nil))
}
