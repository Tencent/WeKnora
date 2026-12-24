package slack

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/im"
	slacklib "github.com/slack-go/slack"
)

func TestParseIncomingMessage_ThreadID(t *testing.T) {
	tests := []struct {
		name          string
		ts            string
		wantThreadID  string
		wantMessageID string
	}{
		{
			name:          "top-level message uses own timestamp",
			ts:            "1234567890.123456",
			wantThreadID:  "1234567890.123456",
			wantMessageID: "1234567890.123456",
		},
		{
			name:          "threaded reply uses thread_ts",
			ts:            "1234567890.000001",
			wantThreadID:  "1234567890.000001",
			wantMessageID: "1234567890.000001",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg := parseIncomingMessage("U123", "C456", "hello", tt.ts, im.ChatTypeGroup, nil)

			if msg.ThreadID != tt.wantThreadID {
				t.Errorf("ThreadID = %q, want %q", msg.ThreadID, tt.wantThreadID)
			}
			if msg.MessageID != tt.wantMessageID {
				t.Errorf("MessageID = %q, want %q", msg.MessageID, tt.wantMessageID)
			}
		})
	}
}

func TestParseIncomingMessage_ThreadID_WithFiles(t *testing.T) {
	files := []slacklib.File{
		{ID: "F123", Name: "test.pdf", Size: 1024, Mimetype: "application/pdf"},
	}

	msg := parseIncomingMessage("U123", "C456", "", "1234567890.999", im.ChatTypeDirect, files)

	if msg.ThreadID != "1234567890.999" {
		t.Errorf("ThreadID = %q, want %q", msg.ThreadID, "1234567890.999")
	}
	if msg.MessageType != im.MessageTypeFile {
		t.Errorf("MessageType = %q, want %q", msg.MessageType, im.MessageTypeFile)
	}
}

func TestParseIncomingMessage_MentionStripping(t *testing.T) {
	// Ensure mention stripping doesn't affect ThreadID
	msg := parseIncomingMessage("U123", "C456", "<@U999> hello world", "ts-123", im.ChatTypeGroup, nil)

	if msg.ThreadID != "ts-123" {
		t.Errorf("ThreadID = %q, want %q", msg.ThreadID, "ts-123")
	}
	if msg.Content != "hello world" {
		t.Errorf("Content = %q, want %q", msg.Content, "hello world")
	}
}

func TestFinalizeStream_ReturnsEditError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":false,"error":"message_not_found"}`))
	}))
	defer srv.Close()

	a := NewWebhookAdapter(slacklib.New("xoxb-test", slacklib.OptionAPIURL(srv.URL+"/")), "")
	slackStreamsMu.Lock()
	slackStreams["s1"] = &slackStreamState{ts: "1.1", channel: "C1"}
	slackStreamsMu.Unlock()
	defer func() {
		slackStreamsMu.Lock()
		delete(slackStreams, "s1")
		slackStreamsMu.Unlock()
	}()

	if err := a.FinalizeStream(context.Background(), &im.IncomingMessage{}, "s1", "final"); err == nil {
		t.Fatal("FinalizeStream returned nil although the final edit failed; caller cannot fall back to a plain reply")
	}
	// Intermediate chunks stay best-effort.
	if err := a.UpdateStreamContent(context.Background(), &im.IncomingMessage{}, "s1", "partial"); err != nil {
		t.Fatalf("UpdateStreamContent should swallow transient edit errors, got %v", err)
	}
}

func TestFinalizeStream_AnswerIsNotSentTwice(t *testing.T) {
	for _, tc := range []struct {
		name     string
		failures int32
		wantErr  bool
	}{
		{"retry succeeds", 1, false},
		{"retry fails", 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if calls.Add(1) <= tc.failures {
					http.Error(w, "boom", http.StatusInternalServerError)
					return
				}
				_, _ = w.Write([]byte(`{"ok":true,"channel":"C1","ts":"1.1"}`))
			}))
			defer srv.Close()

			a := NewWebhookAdapter(slacklib.New("xoxb-test", slacklib.OptionAPIURL(srv.URL+"/")), "")
			slackStreamsMu.Lock()
			slackStreams["r1"] = &slackStreamState{ts: "1.1", channel: "C1"}
			slackStreamsMu.Unlock()

			err := a.FinalizeStream(context.Background(), &im.IncomingMessage{}, "r1", "final")
			if (err != nil) != tc.wantErr {
				t.Fatalf("FinalizeStream error = %v, wantErr %v", err, tc.wantErr)
			}
			if got := calls.Load(); got != 2 {
				t.Fatalf("edit calls = %d, want 2", got)
			}
			if err := a.EndStream(context.Background(), &im.IncomingMessage{}, "r1"); err != nil {
				t.Fatalf("EndStream: %v", err)
			}
			want := int32(2)
			if !tc.wantErr {
				want = 3
			}
			if got := calls.Load(); got != want {
				t.Fatalf("edit calls after EndStream = %d, want %d", got, want)
			}
		})
	}
}
