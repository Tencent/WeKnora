package chat

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/types"
)

type scriptedChat struct {
	id      string
	err     error
	frames  []types.StreamResponse
	calls   int
	content string
}

func (s *scriptedChat) GetModelName() string { return s.id }
func (s *scriptedChat) GetModelID() string   { return s.id }

func (s *scriptedChat) Chat(context.Context, []Message, *ChatOptions) (*types.ChatResponse, error) {
	s.calls++
	if s.err != nil {
		return nil, s.err
	}
	return &types.ChatResponse{Content: s.content}, nil
}

func (s *scriptedChat) ChatStream(context.Context, []Message, *ChatOptions) (<-chan types.StreamResponse, error) {
	s.calls++
	if s.err != nil && len(s.frames) == 0 {
		return nil, s.err
	}
	ch := make(chan types.StreamResponse, len(s.frames))
	for _, f := range s.frames {
		ch <- f
	}
	close(ch)
	return ch, nil
}

func rateLimited() error { return &api.HTTPError{StatusCode: http.StatusTooManyRequests} }
func badRequest() error  { return &api.HTTPError{StatusCode: http.StatusBadRequest} }

func TestFallbackChainDropsDuplicatesAndCapsAtTen(t *testing.T) {
	got := FallbackChain("a", []string{"", "a", "b", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k"})
	if len(got) != 10 || got[0] != "a" || got[9] != "j" {
		t.Fatalf("chain = %v", got)
	}
	if single := FallbackChain("", []string{"", "x"}); len(single) != 1 || single[0] != "x" {
		t.Fatalf("single = %v", single)
	}
}

func TestFallbackChatSwitchesOnRateLimitOnly(t *testing.T) {
	primary := &scriptedChat{id: "primary", err: rateLimited()}
	backup := &scriptedChat{id: "backup", content: "ok"}
	c := Fallback([]Chat{primary, backup})

	resp, err := c.Chat(context.Background(), nil, nil)
	if err != nil || resp.Content != "ok" {
		t.Fatalf("fallback: resp=%v err=%v", resp, err)
	}
	if primary.calls != 1 || backup.calls != 1 {
		t.Fatalf("calls primary=%d backup=%d", primary.calls, backup.calls)
	}
	if c.GetModelID() != "primary" {
		t.Fatalf("reported id = %s", c.GetModelID())
	}

	refused := &scriptedChat{id: "refused", err: badRequest()}
	unused := &scriptedChat{id: "unused", content: "nope"}
	c = Fallback([]Chat{refused, unused})
	if _, err := c.Chat(context.Background(), nil, nil); !errors.Is(err, badRequest()) && err.Error() == "" {
		t.Fatalf("bad request must not fall back, err=%v", err)
	}
	if unused.calls != 0 {
		t.Fatalf("backup was called for a 400")
	}
}

func TestFallbackStreamSwitchesBeforeFirstTokenOnly(t *testing.T) {
	failed := &scriptedChat{id: "failed", frames: []types.StreamResponse{
		{ResponseType: types.ResponseTypeError, Content: "API request failed with status 429: slow down"},
	}}
	answered := &scriptedChat{id: "answered", frames: []types.StreamResponse{
		{Content: "hello"}, {Content: " world", Done: true},
	}}
	c := Fallback([]Chat{failed, answered})
	stream, err := c.ChatStream(context.Background(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var text string
	for frame := range stream {
		text += frame.Content
	}
	if text != "hello world" {
		t.Fatalf("text = %q", text)
	}

	// Content already out: the error frame is forwarded, not swallowed.
	partial := &scriptedChat{id: "partial", frames: []types.StreamResponse{
		{Content: "half"},
		{ResponseType: types.ResponseTypeError, Content: "status 503"},
	}}
	other := &scriptedChat{id: "other", frames: []types.StreamResponse{{Content: "other"}}}
	c = Fallback([]Chat{partial, other})
	stream, err = c.ChatStream(context.Background(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var frames []types.StreamResponse
	for frame := range stream {
		frames = append(frames, frame)
	}
	if len(frames) != 2 || frames[0].Content != "half" || frames[1].ResponseType != types.ResponseTypeError {
		t.Fatalf("frames = %+v", frames)
	}
	if other.calls != 0 {
		t.Fatalf("second model called after output started")
	}
}

func TestFallbackable(t *testing.T) {
	cases := []struct {
		err  error
		want bool
	}{
		{rateLimited(), true},
		{&api.HTTPError{StatusCode: http.StatusServiceUnavailable}, true},
		{&api.HTTPError{StatusCode: http.StatusGatewayTimeout}, false},
		{&api.HTTPError{StatusCode: http.StatusBadGateway}, false},
		{&api.TransportError{Op: "send", Err: context.DeadlineExceeded}, true},
		{&api.TransportError{Op: "send", Err: errors.New("connection reset")}, false},
		{badRequest(), false},
		{&api.HTTPError{StatusCode: http.StatusUnauthorized}, false},
		{&api.HTTPError{StatusCode: http.StatusBadRequest, Body: "status 429"}, false},
		{errors.New("boom"), false},
		{nil, false},
	}
	for _, tc := range cases {
		if got := fallbackable(tc.err); got != tc.want {
			t.Errorf("fallbackable(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}

func TestFallbackStreamReportsBackupFailure(t *testing.T) {
	primary := &scriptedChat{id: "primary", frames: []types.StreamResponse{{ResponseType: types.ResponseTypeError, Content: "status 429"}}}
	backup := &scriptedChat{id: "backup", err: &api.HTTPError{StatusCode: http.StatusUnauthorized, Body: "backup denied"}}
	stream, err := Fallback([]Chat{primary, backup}).ChatStream(context.Background(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	frame := <-stream
	if frame.ResponseType != types.ResponseTypeError || !strings.Contains(frame.Content, "backup denied") {
		t.Fatalf("expected backup error, got %+v", frame)
	}
}
