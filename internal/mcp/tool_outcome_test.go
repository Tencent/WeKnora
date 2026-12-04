package mcp

import (
	"context"
	"errors"
	"testing"

	"github.com/mark3labs/mcp-go/client/transport"
	"github.com/stretchr/testify/require"
)

func TestToolCallRetrySafetyRequiresLocalNoDispatchProof(t *testing.T) {
	for _, err := range []error{
		nil, context.Canceled, context.DeadlineExceeded, transport.ErrSessionTerminated,
		errors.New("Invalid session ID"), errors.New("authorization required"),
		ErrToolCallOutcomeUnknown, errors.Join(ErrToolCallOutcomeUnknown, ErrNotConnected),
		errors.Join(ErrToolCallOutcomeUnknown, ErrToolCallNotSent),
	} {
		require.False(t, IsToolCallRetrySafe(err))
	}
	require.True(t, IsToolCallRetrySafe(ErrNotConnected))
	require.True(t, IsToolCallRetrySafe(ErrToolCallNotSent))
}

func TestCallToolCanceledBeforeDispatchDoesNotTouchTransport(t *testing.T) {
	client := &mcpGoClient{}
	client.initialized.Store(true)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := client.CallTool(ctx, "write", nil)
	require.ErrorIs(t, err, context.Canceled)
	require.NotErrorIs(t, err, ErrToolCallOutcomeUnknown)
}
