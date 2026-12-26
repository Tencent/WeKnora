package client

import (
	"errors"
	"fmt"
	"strings"
)

// ErrSSEStreamTerminal marks a response_type=error, done=true frame from an
// SSE stream. The reader delivers any following completion before returning
// the error, except when final message persistence failed.
var ErrSSEStreamTerminal = errors.New("SSE stream terminal error")

// SSEStreamError reports a completed error event, even when the stream later
// delivers persisted final content and usage.
type SSEStreamError struct {
	Content string
}

func (e *SSEStreamError) Error() string {
	return fmt.Sprintf("SSE stream error: %s", e.Content)
}

func (e *SSEStreamError) Unwrap() error {
	return ErrSSEStreamTerminal
}

// NewSSEStreamError builds the SSE error returned after the reader delivers
// the error event and any following completion to the callback.
func NewSSEStreamError(content string) error {
	return &SSEStreamError{Content: content}
}

// IsSSEStreamError reports whether err is a terminal SSE stream error from the
// SDK readers, including wrapped *SSEStreamError values and legacy
// fmt.Errorf("SSE stream error: ...") chains.
func IsSSEStreamError(err error) bool {
	var sse *SSEStreamError
	if errors.As(err, &sse) {
		return true
	}
	for err != nil {
		if strings.HasPrefix(err.Error(), "SSE stream error: ") {
			return true
		}
		err = errors.Unwrap(err)
	}
	return false
}

// sseErrorState retains a failed turn's outcome while its final message is saved.
// Only the server's final message-persistence failure guarantees that no
// completion can follow. A legacy error without stage metadata does not
// establish that the stream has ended.
type sseErrorState struct {
	pending error
}

func (s *sseErrorState) onEvent(kind string, done bool, content string, data map[string]interface{}) error {
	switch kind {
	case "error":
		if !done {
			return nil
		}
		err := NewSSEStreamError(content)
		if data["stage"] == "message_persistence" {
			return err
		}
		if s.pending == nil {
			s.pending = err
		}
	case "complete":
		return s.pending
	}
	return nil
}
