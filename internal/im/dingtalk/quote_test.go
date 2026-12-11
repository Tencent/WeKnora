package dingtalk

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/open-dingtalk/dingtalk-stream-sdk-go/chatbot"

	"github.com/Tencent/WeKnora/internal/im"
)

func parseCallbackBody(t *testing.T, body string) *im.IncomingMessage {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/dingtalk/callback", strings.NewReader(body))

	msg, err := (&Adapter{}).ParseCallback(c)
	if err != nil {
		t.Fatalf("ParseCallback() error = %v", err)
	}
	if msg == nil {
		t.Fatal("ParseCallback() returned nil message")
	}
	return msg
}

func TestParseCallback_ReadsQuotedTextMessage(t *testing.T) {
	body := `{
		"conversationType": "1",
		"msgId": "current-text",
		"msgtype": "text",
		"senderStaffId": "user-1",
		"chatbotUserId": "bot-1",
		"text": {
			"content": "帮我解释一下上面这条消息",
			"isReplyMsg": true,
			"repliedMsg": {
				"msgId": "quoted-text",
				"msgType": "text",
				"senderId": "user-2",
				"senderNick": "Alice",
				"content": {"text": "被引用的原始消息"}
			}
		}
	}`

	got := parseCallbackBody(t, body)
	if got.Content != "帮我解释一下上面这条消息" {
		t.Errorf("Content = %q, want current message text", got.Content)
	}
	if got.Quote == nil {
		t.Fatal("Quote = nil, want the quoted message")
	}
	if got.Quote.Content != "被引用的原始消息" {
		t.Errorf("Quote.Content = %q, want %q", got.Quote.Content, "被引用的原始消息")
	}
	if got.Quote.MessageID != "quoted-text" {
		t.Errorf("Quote.MessageID = %q, want quoted-text", got.Quote.MessageID)
	}
	if got.Quote.SenderID != "user-2" {
		t.Errorf("Quote.SenderID = %q, want user-2", got.Quote.SenderID)
	}
	if got.Quote.IsBotMessage {
		t.Error("Quote.IsBotMessage = true, want false for a user quote")
	}
}

func TestStreamToIncoming_ReadsQuotedRichTextFromContent(t *testing.T) {
	data := &chatbot.BotCallbackDataModel{
		ConversationId:   "cid-group",
		ConversationType: "2",
		MsgId:            "current-rich",
		Msgtype:          "richText",
		SenderStaffId:    "user-1",
		ChatbotUserId:    "bot-1",
		Content: map[string]interface{}{
			"richText": []interface{}{
				map[string]interface{}{"text": "当前问题"},
			},
			"isReplyMsg": true,
			"repliedMsg": map[string]interface{}{
				"msgId":    "quoted-rich",
				"msgType":  "richText",
				"senderId": "bot-1",
				"content": map[string]interface{}{
					"richText": []interface{}{
						map[string]interface{}{"text": "引用第一段"},
						map[string]interface{}{"type": "picture", "downloadCode": "PIC"},
						map[string]interface{}{"text": "引用第二段"},
					},
				},
			},
		},
	}

	got := streamToIncoming(data, "client-app-key")
	if got.Content != "当前问题" {
		t.Errorf("Content = %q, want current rich text", got.Content)
	}
	if got.Quote == nil {
		t.Fatal("Quote = nil, want the quoted rich text")
	}
	if got.Quote.Content != "引用第一段\n引用第二段" {
		t.Errorf("Quote.Content = %q, want quoted text fragments", got.Quote.Content)
	}
	if got.Quote.MessageID != "quoted-rich" {
		t.Errorf("Quote.MessageID = %q, want quoted-rich", got.Quote.MessageID)
	}
	if !got.Quote.IsBotMessage {
		t.Error("Quote.IsBotMessage = false, want true for a bot quote")
	}
	if got.Quote.NonTextType != "" {
		t.Errorf("Quote.NonTextType = %q, want empty when text is present", got.Quote.NonTextType)
	}
}

func TestParseCallback_QuotedPictureSetsNonTextType(t *testing.T) {
	body := `{
		"conversationType": "2",
		"msgId": "current-text-2",
		"msgtype": "text",
		"senderStaffId": "user-1",
		"chatbotUserId": "bot-1",
		"text": {
			"content": "这张图是什么",
			"repliedMsg": {
				"msgId": "quoted-picture",
				"msgType": "picture",
				"senderId": "user-2",
				"content": {"downloadCode": "PIC-CODE"}
			}
		}
	}`

	got := parseCallbackBody(t, body)
	if got.Quote == nil {
		t.Fatal("Quote = nil, want the quoted picture")
	}
	if got.Quote.Content != "" {
		t.Errorf("Quote.Content = %q, want empty for a picture quote", got.Quote.Content)
	}
	if got.Quote.NonTextType != "image" {
		t.Errorf("Quote.NonTextType = %q, want image", got.Quote.NonTextType)
	}
}
