package slack

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/im"
	"github.com/gin-gonic/gin"
	slacklib "github.com/slack-go/slack"
)

func parseCallbackEvent(t *testing.T, event string) *im.IncomingMessage {
	t.Helper()
	body := `{"type":"event_callback","event":` + event + `}`
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewBufferString(body))
	msg, err := (&Adapter{}).ParseCallback(c)
	if err != nil || msg == nil {
		t.Fatalf("ParseCallback = %v, %v", msg, err)
	}
	return msg
}

// The bot answers in a thread, so a follow-up is a reply in that thread. Every
// reply carries the thread's root timestamp; if that were the message ID, the
// shared IM dedup would drop each follow-up sent within its TTL as a duplicate.
func TestParseCallback_ThreadRepliesAreDistinctMessages(t *testing.T) {
	const reply = `{"type":"message","channel":"D1","channel_type":"im","user":"U1","text":"q",` +
		`"thread_ts":"100.000001","ts":`
	first := parseCallbackEvent(t, reply+`"100.000002"}`)
	second := parseCallbackEvent(t, reply+`"100.000003"}`)

	if first.MessageID == second.MessageID {
		t.Fatalf("two replies in one thread share MessageID %q", first.MessageID)
	}
	if first.ThreadID != "100.000001" || second.ThreadID != "100.000001" {
		t.Fatalf("ThreadID = %q, %q, want the thread root", first.ThreadID, second.ThreadID)
	}

	mention := parseCallbackEvent(t,
		`{"type":"app_mention","channel":"C1","user":"U1","text":"<@B1> q","thread_ts":"100.000001","ts":"100.000004"}`)
	if mention.MessageID != "100.000004" || mention.ThreadID != "100.000001" {
		t.Fatalf("app_mention MessageID = %q, ThreadID = %q", mention.MessageID, mention.ThreadID)
	}
}

func TestSendReply_GoesToTheThread(t *testing.T) {
	var threadTS string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		threadTS = r.FormValue("thread_ts")
		_, _ = w.Write([]byte(`{"ok":true,"channel":"C1","ts":"100.000009"}`))
	}))
	defer srv.Close()

	adapter := &Adapter{api: slacklib.New("xoxb-test", slacklib.OptionAPIURL(srv.URL+"/"))}
	incoming := parseIncomingMessage("U1", "C1", "q", "100.000002", "100.000001", im.ChatTypeGroup, nil)
	if err := adapter.SendReply(context.Background(), incoming, &im.ReplyMessage{Content: "a"}); err != nil {
		t.Fatal(err)
	}
	if threadTS != "100.000001" {
		t.Fatalf("reply thread_ts = %q, want the thread root 100.000001", threadTS)
	}
}

func TestParseIncomingMessage_ThreadID(t *testing.T) {
	tests := []struct {
		name          string
		ts            string
		threadTs      string
		wantThreadID  string
		wantMessageID string
	}{
		{
			name:          "top-level message uses own timestamp",
			ts:            "1234567890.123456",
			threadTs:      "1234567890.123456",
			wantThreadID:  "1234567890.123456",
			wantMessageID: "1234567890.123456",
		},
		{
			name:          "threaded reply keeps its own timestamp as message ID",
			ts:            "1234567890.000002",
			threadTs:      "1234567890.000001",
			wantThreadID:  "1234567890.000001",
			wantMessageID: "1234567890.000002",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg := parseIncomingMessage("U123", "C456", "hello", tt.ts, tt.threadTs, im.ChatTypeGroup, nil)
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

	msg := parseIncomingMessage("U123", "C456", "", "1234567890.999", "1234567890.999", im.ChatTypeDirect, files)

	if msg.ThreadID != "1234567890.999" {
		t.Errorf("ThreadID = %q, want %q", msg.ThreadID, "1234567890.999")
	}
	if msg.MessageType != im.MessageTypeFile {
		t.Errorf("MessageType = %q, want %q", msg.MessageType, im.MessageTypeFile)
	}
}

func TestParseIncomingMessage_MentionStripping(t *testing.T) {
	// Ensure mention stripping doesn't affect ThreadID
	msg := parseIncomingMessage("U123", "C456", "<@U999> hello world", "ts-123", "ts-123", im.ChatTypeGroup, nil)

	if msg.ThreadID != "ts-123" {
		t.Errorf("ThreadID = %q, want %q", msg.ThreadID, "ts-123")
	}
	if msg.Content != "hello world" {
		t.Errorf("Content = %q, want %q", msg.Content, "hello world")
	}
}
