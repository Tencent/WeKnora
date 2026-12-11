package feishu

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

func TestAutomationSendersDoNotEnterChatByDefault(t *testing.T) {
	original := automationSenders
	automationSenders = parseSenderAllowlist("")
	t.Cleanup(func() { automationSenders = original })
	for _, kind := range []string{"bot", "app", "automation", "user", ""} {
		t.Run(kind, func(t *testing.T) {
			event := &larkim.P2MessageReceiveV1{Event: &larkim.P2MessageReceiveV1Data{
				Message: &larkim.EventMessage{
					MessageType: stringPtr("text"), ChatType: stringPtr("p2p"),
					Content: stringPtr(`{"text":"hello"}`),
				},
				Sender: &larkim.EventSender{SenderType: &kind, SenderId: &larkim.UserId{OpenId: stringPtr("ou_auto")}},
			}}
			wantAllowed := kind == "user" || kind == ""
			if got := convertEvent(RegionFeishu, "", event); (got != nil) != wantAllowed {
				t.Errorf("long-connection admitted=%v, want %v", got != nil, wantAllowed)
			}
			body, err := json.Marshal(map[string]any{
				"header": map[string]string{"event_type": "im.message.receive_v1"},
				"event": map[string]any{
					"sender": map[string]any{
						"sender_type": kind,
						"sender_id":   map[string]string{"open_id": "ou_auto"},
					},
					"message": map[string]string{
						"message_type": "text", "chat_type": "p2p", "content": `{"text":"hello"}`,
					},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
			got, err := (&Adapter{region: RegionFeishu}).ParseCallback(ctx)
			if err != nil || (got != nil) != wantAllowed {
				t.Errorf("webhook admitted=%v, err=%v", got != nil, err)
			}
		})
	}
}

func TestSenderAllowlistPolicy(t *testing.T) {
	original := automationSenders
	t.Cleanup(func() { automationSenders = original })
	for _, setting := range []string{"", " ou_trusted, ou_other ", "*"} {
		automationSenders = parseSenderAllowlist(setting)
		for _, kind := range []string{"bot", "app", "service"} {
			if got := allowSender(kind, "ou_trusted"); got != (setting != "") {
				t.Errorf("%q %s trusted=%v", setting, kind, got)
			}
			if got := allowSender(kind, "ou_unknown"); got != (setting == "*") {
				t.Errorf("%q %s unknown=%v", setting, kind, got)
			}
		}
		if !allowSender("user", "ou_unknown") || !allowSender("", "ou_unknown") {
			t.Fatal("blocked human/legacy sender")
		}
	}
}
