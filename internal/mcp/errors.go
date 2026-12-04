package mcp

import "errors"

var (
	// ErrUnsupportedTransport is returned when transport type is not supported
	ErrUnsupportedTransport = errors.New("unsupported transport type")

	// ErrNotConnected is returned when operation requires connection but client is not connected
	ErrNotConnected = errors.New("client not connected")

	// ErrAlreadyConnected is returned when trying to connect an already connected client
	ErrAlreadyConnected = errors.New("client already connected")

	// ErrInitializeFailed is returned when MCP initialize handshake fails
	ErrInitializeFailed = errors.New("MCP initialize handshake failed")

	// ErrToolNotFound is returned when requested tool is not found
	ErrToolNotFound = errors.New("tool not found")

	// ErrResourceNotFound is returned when requested resource is not found
	ErrResourceNotFound = errors.New("resource not found")

	// ErrInvalidResponse is returned when server response is invalid
	ErrInvalidResponse = errors.New("invalid response from server")

	// ErrTimeout is returned when operation times out
	ErrTimeout = errors.New("operation timed out")

	// ErrConnectionClosed is returned when connection is closed unexpectedly
	ErrConnectionClosed = errors.New("connection closed")

	// ErrToolCallOutcomeUnknown means dispatch was attempted without a complete
	// result. It must dominate connection/authentication recovery classifications.
	ErrToolCallOutcomeUnknown = errors.New("MCP tool execution outcome is unknown")

	// ErrToolCallNotSent is set only by local preflight, never from remote text.
	ErrToolCallNotSent = errors.New("MCP tool call was not dispatched")
)

// IsToolCallRetrySafe requires local evidence of no dispatch. The SDK maps any
// HTTP404 to session termination, so that sentinel alone is not replay proof.
func IsToolCallRetrySafe(err error) bool {
	return err != nil && !errors.Is(err, ErrToolCallOutcomeUnknown) &&
		(errors.Is(err, ErrNotConnected) || errors.Is(err, ErrToolCallNotSent))
}
