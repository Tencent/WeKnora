package feishu

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/im"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

type directPolicyStub struct {
	policy *types.IMDirectMessagePolicy
}

func (s *directPolicyStub) GetByTenant(
	_ context.Context, _ uint64,
) (*types.IMDirectMessagePolicy, error) {
	return s.policy, nil
}

// TestDirectMessagePolicyBothEntries verifies that the webhook and long
// connection adapters both produce a direct ChatType for a p2p event, and that
// the shared policy function reaches the same verdict for both.
func TestDirectMessagePolicyBothEntries(t *testing.T) {
	store := &directPolicyStub{policy: &types.IMDirectMessagePolicy{
		Enabled: true, AllowedOpenIDs: `["ou_sender"]`,
	}}
	ctx := context.Background()

	gin.SetMode(gin.TestMode)
	adapter := &Adapter{region: RegionFeishu}
	body, err := json.Marshal(map[string]any{
		"header": map[string]any{"event_type": "im.message.receive_v1"},
		"event": map[string]any{
			"sender": map[string]any{
				"sender_id":   map[string]string{"open_id": "ou_sender"},
				"sender_type": "user",
			},
			"message": map[string]any{
				"message_id": "om_1", "message_type": "text", "chat_type": "p2p",
				"content": `{"text":"hello"}`,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ginCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ginCtx.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
	webhook, err := adapter.ParseCallback(ginCtx)
	if err != nil || webhook == nil {
		t.Fatalf("ParseCallback() = %+v, %v", webhook, err)
	}

	longConn := convertEvent(RegionFeishu, "ou_bot", &larkim.P2MessageReceiveV1{
		Event: &larkim.P2MessageReceiveV1Data{
			Message: &larkim.EventMessage{
				MessageType: stringPtr("text"),
				ChatType:    stringPtr("p2p"),
				ChatId:      stringPtr("oc_chat"),
				MessageId:   stringPtr("om_message"),
				Content:     stringPtr(`{"text":"hello"}`),
			},
			Sender: &larkim.EventSender{
				SenderId: &larkim.UserId{OpenId: stringPtr("ou_sender")},
			},
		},
	})
	if longConn == nil {
		t.Fatal("convertEvent() returned nil")
	}

	for name, msg := range map[string]*im.IncomingMessage{"webhook": webhook, "longconn": longConn} {
		if msg.ChatType != im.ChatTypeDirect {
			t.Errorf("%s ChatType = %q, want %q", name, msg.ChatType, im.ChatTypeDirect)
		}
		if !im.AllowDirectMessage(ctx, store, msg, 1) {
			t.Errorf("%s direct message was denied by an allowlisting policy", name)
		}
	}

	store.policy = &types.IMDirectMessagePolicy{Enabled: true, AllowedOpenIDs: `[]`}
	for name, msg := range map[string]*im.IncomingMessage{"webhook": webhook, "longconn": longConn} {
		if im.AllowDirectMessage(ctx, store, msg, 1) {
			t.Errorf("%s direct message was allowed by an empty allowlist", name)
		}
	}
}

// TestDirectMessagePolicyUnionIDBothEntries verifies that both Feishu entry
// points carry union_id into Extra so a union_id allowlist works identically
// for webhook and long-connection events.
func TestDirectMessagePolicyUnionIDBothEntries(t *testing.T) {
	store := &directPolicyStub{policy: &types.IMDirectMessagePolicy{
		Enabled: true, AllowedOpenIDs: `["on_sender"]`,
	}}
	ctx := context.Background()

	gin.SetMode(gin.TestMode)
	adapter := &Adapter{region: RegionFeishu}
	body, err := json.Marshal(map[string]any{
		"header": map[string]any{"event_type": "im.message.receive_v1"},
		"event": map[string]any{
			"sender": map[string]any{
				"sender_id":   map[string]string{"open_id": "ou_sender", "union_id": "on_sender"},
				"sender_type": "user",
			},
			"message": map[string]any{
				"message_id": "om_2", "message_type": "text", "chat_type": "p2p",
				"content": `{"text":"hello"}`,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ginCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ginCtx.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
	webhook, err := adapter.ParseCallback(ginCtx)
	if err != nil || webhook == nil {
		t.Fatalf("ParseCallback() = %+v, %v", webhook, err)
	}

	longConn := convertEvent(RegionFeishu, "ou_bot", &larkim.P2MessageReceiveV1{
		Event: &larkim.P2MessageReceiveV1Data{
			Message: &larkim.EventMessage{
				MessageType: stringPtr("text"),
				ChatType:    stringPtr("p2p"),
				ChatId:      stringPtr("oc_chat"),
				MessageId:   stringPtr("om_message"),
				Content:     stringPtr(`{"text":"hello"}`),
			},
			Sender: &larkim.EventSender{
				SenderId: &larkim.UserId{
					OpenId:  stringPtr("ou_sender"),
					UnionId: stringPtr("on_sender"),
				},
			},
		},
	})
	if longConn == nil {
		t.Fatal("convertEvent() returned nil")
	}

	for name, msg := range map[string]*im.IncomingMessage{"webhook": webhook, "longconn": longConn} {
		if got := msg.Extra[im.UnionIDExtraKey]; got != "on_sender" {
			t.Errorf("%s union_id = %q, want %q", name, got, "on_sender")
		}
		if !im.AllowDirectMessage(ctx, store, msg, 1) {
			t.Errorf("%s direct message was denied by a union_id allowlist", name)
		}
		// Existing open_id allowlists must keep working as a fallback.
		store.policy = &types.IMDirectMessagePolicy{Enabled: true, AllowedOpenIDs: `["ou_sender"]`}
		if !im.AllowDirectMessage(ctx, store, msg, 1) {
			t.Errorf("%s direct message was denied by an open_id allowlist", name)
		}
		store.policy = &types.IMDirectMessagePolicy{Enabled: true, AllowedOpenIDs: `["on_sender"]`}
	}
}
