package feishu

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/im"
	"github.com/gin-gonic/gin"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

func TestQuotedAttachmentEvents(t *testing.T) {
	for _, tt := range []struct {
		name, kind, content, want string
	}{
		{"text", "text", `{"text":"@_user_1 summarize"}`, "summarize"},
		{"formatted", "post", `{"content":[[{"tag":"at","user_id":"ou_bot"},
			{"tag":"text","text":"summarize","style":["bold"]}]]}`, "summarize"},
		{"mention only", "post", `{"content":[[{"tag":"at","user_id":"ou_bot"}]]}`, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			checkQuotedEvent(t, tt.kind, tt.content, tt.want)
		})
	}
}

func checkQuotedEvent(t *testing.T, kind, content, want string) {
	t.Helper()
	body := fmt.Sprintf(`{"header":{"event_type":"im.message.receive_v1"},"event":{"message":{
		"message_id":"om_reply","root_id":"om_root","parent_id":"om_parent",
		"message_type":%q,"chat_type":"group","chat_id":"oc_group","content":%q,
		"mentions":[{"key":"@_user_1","mentioned_type":"bot","id":{"open_id":"ou_bot"}}]}}}`, kind, content)
	var event larkim.P2MessageReceiveV1
	if err := json.Unmarshal([]byte(body), &event); err != nil {
		t.Fatal(err)
	}

	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	adapter := &Adapter{region: RegionFeishu, botOpenID: "ou_bot"}
	webhook, err := adapter.ParseCallback(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for name, msg := range map[string]*im.IncomingMessage{
		"webhook": webhook, "websocket": convertEvent(RegionFeishu, "ou_bot", &event),
	} {
		if msg == nil || msg.Content != want || msg.MessageID != "om_reply" ||
			msg.Quote == nil || msg.Quote.MessageID != "om_parent" || msg.Quote.ChatID != "oc_group" {
			t.Errorf("%s lost the reply or its immediate parent: %+v", name, msg)
		}
	}
	event.Event.Message.ParentId = nil
	got := convertEvent(RegionFeishu, "ou_bot", &event)
	if want != "" && got == nil {
		t.Fatal("lost a non-empty message without a parent")
	}
	if got != nil && got.Quote != nil {
		t.Fatal("a thread root alone must not trigger a parent lookup")
	}
}

func TestResolveQuotedAttachment(t *testing.T) {
	useTestHTTPClient(t)
	const parentPath = "/open-apis/im/v1/messages/om_parent"
	const file = `{"message_id":"om_parent","chat_id":"oc_group","msg_type":"file",
		"body":{"content":"{\"file_key\":\"file_1\",\"file_name\":\"report.txt\"}"}}`
	const image = `{"message_id":"om_parent","chat_id":"oc_group","msg_type":"image",
		"body":{"content":"{\"image_key\":\"img_1\"}"}}`
	for _, tt := range []struct {
		name, item, resource, filename string
		wantErr                        bool
	}{
		{"file", file, "file_1?type=file", "report.txt", false},
		{"image", image, "img_1?type=image", "img_1.png", false},
		{"plain reply", `{"message_id":"om_parent","chat_id":"oc_group","msg_type":"text",
			"body":{"content":"{\"text\":\"hello\"}"}}`, "", "", false},
		{"other chat", strings.Replace(file, "oc_group", "oc_other", 1), "", "", true},
		{"different message", strings.Replace(file, "om_parent", "om_other", 1), "", "", true},
		{"deleted", `{"deleted":true,` + file[1:], "", "", true},
		{"missing permission", "", "", "", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer test-token" {
					t.Error("expected authenticated GET")
				}
				switch r.URL.RequestURI() {
				case parentPath:
					if tt.item == "" {
						_, _ = io.WriteString(w, `{"code":230027}`)
						return
					}
					_, _ = io.WriteString(w, `{"code":0,"data":{"items":[`+tt.item+`]}}`)
				case parentPath + "/resources/" + tt.resource:
					_, _ = io.WriteString(w, "resource")
				default:
					t.Errorf("unexpected path %s", r.URL.RequestURI())
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			adapter := &Adapter{apiBaseURL: srv.URL, tokenCache: "test-token", tokenExpAt: time.Now().Add(time.Hour)}
			got, err := adapter.ResolveQuotedAttachment(t.Context(), quotedParent("om_parent", "oc_group"))
			if (err != nil) != tt.wantErr || (got != nil) != (tt.resource != "") {
				t.Fatalf("attachment=%+v, err=%v", got, err)
			}
			if got != nil {
				reader, name, err := adapter.DownloadFile(t.Context(), got)
				if err != nil {
					t.Fatal(err)
				}
				_ = reader.Close()
				if name != tt.filename {
					t.Errorf("filename=%q, want %q", name, tt.filename)
				}
			}
		})
	}
}
