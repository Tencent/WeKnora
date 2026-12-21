package dingtalk

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/open-dingtalk/dingtalk-stream-sdk-go/chatbot"

	"github.com/Tencent/WeKnora/internal/im"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/stretchr/testify/require"
)

type replyCaptureTransport func(*http.Request) (*http.Response, error)

func (f replyCaptureTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func captureReplyBody(t *testing.T, body *[]byte) {
	t.Helper()
	previousClient := httpClient
	t.Cleanup(func() { httpClient = previousClient })
	httpClient = &http.Client{Transport: replyCaptureTransport(func(req *http.Request) (*http.Response, error) {
		raw, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		*body = raw
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{"errcode":0}`)),
		}, nil
	})}
}

func TestSendReplyGroupQuotesAndMentionsAskerViaSessionWebhook(t *testing.T) {
	secutils.SetSSRFWhitelistFromRaw("oapi.dingtalk.com")
	t.Cleanup(secutils.ResetSSRFWhitelistForTest)

	var raw []byte
	captureReplyBody(t, &raw)

	const webhook = "https://oapi.dingtalk.com/robot/sendBySession?session=test-session"
	err := (&Adapter{}).SendReply(context.Background(), &im.IncomingMessage{
		Platform:  im.PlatformDingtalk,
		ChatType:  im.ChatTypeGroup,
		ChatID:    "conversation-1",
		UserID:    "staff-asker",
		MessageID: "msg-question-1",
		Extra: map[string]string{
			"session_webhook":         webhook,
			"sender_open_dingtalk_id": "$:LWCP_v1:$asker",
		},
	}, &im.ReplyMessage{Content: "the answer"})
	require.NoError(t, err)

	var body map[string]interface{}
	require.NoError(t, json.Unmarshal(raw, &body))
	require.Equal(t, "msg-question-1", body["referenceOpenMessageId"])
	require.Equal(t, "msg-question-1", body["repliedMessageId"])
	require.Equal(t, "$:LWCP_v1:$asker", body["srcMsgSendOpenDingTalkId"])

	at, ok := body["at"].(map[string]interface{})
	require.True(t, ok, "expected at metadata in reply: %s", raw)
	require.Equal(t, []interface{}{"staff-asker"}, at["atUserIds"])
	require.Equal(t, false, at["isAtAll"])

	markdown, ok := body["markdown"].(map[string]interface{})
	require.True(t, ok)
	text, _ := markdown["text"].(string)
	require.Contains(t, text, "@staff-asker")
	require.Contains(t, text, "the answer")
}

func TestSendReplyDirectOnlyQuotesOriginalQuestion(t *testing.T) {
	secutils.SetSSRFWhitelistFromRaw("oapi.dingtalk.com")
	t.Cleanup(secutils.ResetSSRFWhitelistForTest)

	var raw []byte
	captureReplyBody(t, &raw)

	const webhook = "https://oapi.dingtalk.com/robot/sendBySession?session=direct"
	err := (&Adapter{}).SendReply(context.Background(), &im.IncomingMessage{
		Platform:  im.PlatformDingtalk,
		ChatType:  im.ChatTypeDirect,
		UserID:    "staff-asker",
		MessageID: "msg-direct-1",
		Extra:     map[string]string{"session_webhook": webhook},
	}, &im.ReplyMessage{Content: "direct answer"})
	require.NoError(t, err)

	var body map[string]interface{}
	require.NoError(t, json.Unmarshal(raw, &body))
	require.Equal(t, "msg-direct-1", body["referenceOpenMessageId"])
	require.NotContains(t, body, "at")
	markdown, _ := body["markdown"].(map[string]interface{})
	text, _ := markdown["text"].(string)
	require.NotContains(t, text, "@staff-asker")
}

func setDisableQuoteAndMention(t *testing.T, adapter *Adapter) {
	t.Helper()
	field := reflect.ValueOf(adapter).Elem().FieldByName("disableQuoteAndMention")
	if !field.IsValid() {
		return
	}
	reflect.NewAt(field.Type(), unsafe.Pointer(field.UnsafeAddr())).Elem().SetBool(true)
}

func TestSendReplyQuoteAndMentionCanBeDisabledPerChannel(t *testing.T) {
	secutils.SetSSRFWhitelistFromRaw("oapi.dingtalk.com")
	t.Cleanup(secutils.ResetSSRFWhitelistForTest)

	var raw []byte
	captureReplyBody(t, &raw)

	const webhook = "https://oapi.dingtalk.com/robot/sendBySession?session=opt-out"
	adapter := &Adapter{}
	setDisableQuoteAndMention(t, adapter)
	err := adapter.SendReply(context.Background(), &im.IncomingMessage{
		Platform:  im.PlatformDingtalk,
		ChatType:  im.ChatTypeGroup,
		ChatID:    "conversation-1",
		UserID:    "staff-asker",
		MessageID: "msg-question-1",
		Extra:     map[string]string{"session_webhook": webhook},
	}, &im.ReplyMessage{Content: "plain answer"})
	require.NoError(t, err)

	var body map[string]interface{}
	require.NoError(t, json.Unmarshal(raw, &body))
	require.NotContains(t, body, "referenceOpenMessageId")
	require.NotContains(t, body, "repliedMessageId")
	require.NotContains(t, body, "at")
	markdown, _ := body["markdown"].(map[string]interface{})
	text, _ := markdown["text"].(string)
	require.NotContains(t, text, "@staff-asker")
	require.Contains(t, text, "plain answer")
}

func TestSendReplyOpenAPIGroupQuotesAndMentionsAsker(t *testing.T) {
	var raw []byte
	captureReplyBody(t, &raw)

	adapter := &Adapter{
		clientID:   "robot-code",
		token:      "cached-token",
		tokenExpAt: time.Now().Add(time.Hour),
	}
	err := adapter.SendReply(context.Background(), &im.IncomingMessage{
		Platform:  im.PlatformDingtalk,
		ChatType:  im.ChatTypeGroup,
		ChatID:    "conversation-1",
		UserID:    "staff-asker",
		MessageID: "msg-question-2",
		Extra: map[string]string{
			"sender_open_dingtalk_id": "$:LWCP_v1:$asker",
		},
	}, &im.ReplyMessage{Content: "openapi answer"})
	require.NoError(t, err)

	var body map[string]interface{}
	require.NoError(t, json.Unmarshal(raw, &body))
	require.Equal(t, "msg-question-2", body["referenceOpenMessageId"])
	require.Equal(t, "$:LWCP_v1:$asker", body["srcMsgSendOpenDingTalkId"])

	at, ok := body["at"].(map[string]interface{})
	require.True(t, ok, "expected at metadata in OpenAPI reply: %s", raw)
	require.Equal(t, []interface{}{"staff-asker"}, at["atUserIds"])

	msgParam, ok := body["msgParam"].(string)
	require.True(t, ok)
	var rendered map[string]string
	require.NoError(t, json.Unmarshal([]byte(msgParam), &rendered))
	require.Contains(t, rendered["text"], "@staff-asker")
	require.Contains(t, rendered["text"], "openapi answer")
}

func TestStreamToIncomingKeepsSenderOpenDingTalkID(t *testing.T) {
	incoming := streamToIncoming(&chatbot.BotCallbackDataModel{
		MsgId:    "msg-stream-1",
		Msgtype:  "text",
		SenderId: "$:LWCP_v1:$asker",
		Text:     chatbot.BotCallbackDataTextModel{Content: "question"},
	}, "robot-code")

	require.Equal(t, "$:LWCP_v1:$asker", incoming.Extra["sender_open_dingtalk_id"])
}
