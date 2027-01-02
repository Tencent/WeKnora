package feishu

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestExtractQuotedFeishuContent(t *testing.T) {
	cases := []struct {
		name        string
		msgType     string
		content     string
		wantText    string
		wantNonText string
	}{
		{
			name:     "text",
			msgType:  "text",
			content:  `{"text":"The release owner is Alice"}`,
			wantText: "The release owner is Alice",
		},
		{
			name:     "post",
			msgType:  "post",
			content:  `{"title":"标题","content":[[{"tag":"text","text":"第一行"},{"tag":"a","text":"链接"}],[{"tag":"text","text":"第二行"}]]}`,
			wantText: "标题\n第一行链接\n第二行",
		},
		{
			name:     "interactive card",
			msgType:  "interactive",
			content:  `{"card":{"elements":[{"tag":"markdown","content":"**答案**"},{"tag":"div","text":{"content":"补充说明"}}]}}`,
			wantText: "**答案**\n补充说明",
		},
		{
			name:        "image",
			msgType:     "image",
			content:     `{"image_key":"img_123"}`,
			wantNonText: "image",
		},
		{
			name:        "file",
			msgType:     "file",
			content:     `{"file_key":"file_123","file_name":"a.pdf"}`,
			wantNonText: "file",
		},
		{
			name:        "empty content",
			msgType:     "text",
			content:     "",
			wantNonText: "text",
		},
		{
			name:        "malformed json",
			msgType:     "text",
			content:     `{bad`,
			wantNonText: "text",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text, nonText := extractQuotedFeishuContent(tc.msgType, tc.content)
			if text != tc.wantText || nonText != tc.wantNonText {
				t.Errorf("extractQuotedFeishuContent(%q, %q) = (%q, %q), want (%q, %q)",
					tc.msgType, tc.content, text, nonText, tc.wantText, tc.wantNonText)
			}
		})
	}
}

func TestBuildQuotedMessage(t *testing.T) {
	newItem := func() *fetchedFeishuMessage {
		var item fetchedFeishuMessage
		item.MsgType = "text"
		item.Body.Content = `{"text":"The release owner is Alice"}`
		item.Sender.ID = "ou_bob"
		item.Sender.SenderType = "user"
		return &item
	}

	t.Run("human sender", func(t *testing.T) {
		q := buildQuotedMessage(newItem(), "om_parent", "ou_bot")
		if q == nil || q.MessageID != "om_parent" || q.SenderID != "ou_bob" ||
			q.IsBotMessage || q.Content != "The release owner is Alice" || q.NonTextType != "" {
			t.Fatalf("unexpected quote: %+v", q)
		}
	})

	t.Run("bot sender_type", func(t *testing.T) {
		item := newItem()
		item.Sender.SenderType = "bot"
		item.Sender.ID = "cli_bot"
		q := buildQuotedMessage(item, "om_parent", "")
		if q == nil || !q.IsBotMessage {
			t.Fatalf("expected IsBotMessage=true, got %+v", q)
		}
	})

	t.Run("bot open_id match", func(t *testing.T) {
		item := newItem()
		item.Sender.SenderType = "app"
		item.Sender.ID = "ou_bot"
		q := buildQuotedMessage(item, "om_parent", "ou_bot")
		if q == nil || !q.IsBotMessage {
			t.Fatalf("expected IsBotMessage=true, got %+v", q)
		}
	})

	t.Run("nil item", func(t *testing.T) {
		if q := buildQuotedMessage(nil, "om_parent", ""); q != nil {
			t.Fatalf("expected nil, got %+v", q)
		}
	})
}

// quoteFakePlatform serves the token and get-message endpoints used by
// FetchQuotedMessage.
type quoteFakePlatform struct {
	messageCode int
	messageMsg  string
	items       []map[string]any
	paths       []string
}

func (f *quoteFakePlatform) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.paths = append(f.paths, r.URL.Path)
		switch {
		case r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0, "tenant_access_token": "t-quote", "expire": 7200,
			})
		case strings.HasPrefix(r.URL.Path, "/open-apis/im/v1/messages/"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": f.messageCode, "msg": f.messageMsg,
				"data": map[string]any{"items": f.items},
			})
		default:
			http.NotFound(w, r)
		}
	})
}

func TestFetchQuotedMessage_EndToEnd(t *testing.T) {
	useTestHTTPClient(t)
	fake := &quoteFakePlatform{
		items: []map[string]any{
			{
				"message_id": "om_parent",
				"msg_type":   "text",
				"body":       map[string]any{"content": `{"text":"The release owner is Alice"}`},
				"sender":     map[string]any{"id": "ou_bob", "id_type": "open_id", "sender_type": "user"},
			},
		},
	}
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	a, _ := NewAdapter(testRegion(srv.URL), "cli_app", "secret", "", "", "")
	q := a.FetchQuotedMessage(context.Background(), "om_parent", "ou_bot")
	if q == nil {
		t.Fatal("FetchQuotedMessage returned nil")
	}
	if q.MessageID != "om_parent" || q.SenderID != "ou_bob" || q.IsBotMessage ||
		q.Content != "The release owner is Alice" {
		t.Fatalf("unexpected quote: %+v", q)
	}
	want := "/open-apis/im/v1/messages/om_parent"
	found := false
	for _, p := range fake.paths {
		if p == want {
			found = true
		}
	}
	if !found {
		t.Errorf("did not call %q; paths = %v", want, fake.paths)
	}
}

func TestFetchQuotedMessage_DegradesOnFailure(t *testing.T) {
	cases := []struct {
		name    string
		code    int
		items   []map[string]any
		parent  string
		wantNil bool
	}{
		{name: "invalid parent_id", parent: "om/../evil", wantNil: true},
		{name: "empty parent_id", parent: "", wantNil: true},
		{name: "api code", code: 230027, parent: "om_parent", wantNil: true},
		{name: "empty items", code: 0, items: nil, parent: "om_parent", wantNil: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			useTestHTTPClient(t)
			fake := &quoteFakePlatform{messageCode: tc.code, items: tc.items}
			srv := httptest.NewServer(fake.handler())
			defer srv.Close()
			a, _ := NewAdapter(testRegion(srv.URL), "cli_app", "secret", "", "", "")
			q := a.FetchQuotedMessage(context.Background(), tc.parent, "ou_bot")
			if (q == nil) != tc.wantNil {
				t.Fatalf("FetchQuotedMessage(%q) = %+v, wantNil=%v", tc.parent, q, tc.wantNil)
			}
		})
	}
}

func TestParseCallback_AttachesQuoteFromParentID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	useTestHTTPClient(t)
	fake := &quoteFakePlatform{
		items: []map[string]any{
			{
				"message_id": "om_parent",
				"msg_type":   "text",
				"body":       map[string]any{"content": `{"text":"The release owner is Alice"}`},
				"sender":     map[string]any{"id": "ou_bot", "sender_type": "bot"},
			},
		},
	}
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	a, _ := NewAdapter(testRegion(srv.URL), "cli_app", "secret", "", "", "")
	body, _ := json.Marshal(map[string]any{
		"header": map[string]any{"event_type": "im.message.receive_v1"},
		"event": map[string]any{
			"sender": map[string]any{
				"sender_id":   map[string]string{"open_id": "ou_alice"},
				"sender_type": "user",
			},
			"message": map[string]any{
				"message_id":   "om_child",
				"parent_id":    "om_parent",
				"root_id":      "om_root",
				"message_type": "text",
				"chat_type":    "p2p",
				"content":      `{"text":"给一下其它详细信息"}`,
			},
		},
	})
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))

	incoming, err := a.ParseCallback(c)
	if err != nil || incoming == nil {
		t.Fatalf("ParseCallback: %+v, %v", incoming, err)
	}
	if incoming.Quote == nil {
		t.Fatal("ParseCallback did not attach Quote")
	}
	if incoming.Quote.Content != "The release owner is Alice" || !incoming.Quote.IsBotMessage {
		t.Fatalf("unexpected Quote: %+v", incoming.Quote)
	}
}

func TestAsQuoteFetcher(t *testing.T) {
	a, _ := NewAdapter(RegionFeishu, "id", "secret", "", "", "")
	if qf := asQuoteFetcher(a); qf == nil {
		t.Fatal("asQuoteFetcher(*Adapter) = nil")
	}
	if qf := asQuoteFetcher(nil); qf != nil {
		t.Fatalf("asQuoteFetcher(nil) = %v, want nil", qf)
	}
}
