package telegram

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/im"
)

func TestParseTelegramMessage_ForumTopicThread(t *testing.T) {
	msg := &telegramMsg{
		MessageID:       100,
		MessageThreadID: 42, // Forum topic ID
		IsTopicMessage:  true,
		From:            &telegramUser{ID: 1001, FirstName: "Alice"},
		Chat:            telegramChat{ID: -9999, Type: "supergroup"},
		Text:            "hello",
	}

	incoming := parseTelegramMessage(msg)
	if incoming == nil {
		t.Fatal("expected non-nil message")
	}

	if incoming.ThreadID != "42" {
		t.Errorf("ThreadID = %q, want %q", incoming.ThreadID, "42")
	}
}

func TestParseTelegramMessage_NonForumGroup(t *testing.T) {
	msg := &telegramMsg{
		MessageID:       200,
		MessageThreadID: 0, // not a Forum group
		From:            &telegramUser{ID: 1002, FirstName: "Bob"},
		Chat:            telegramChat{ID: -8888, Type: "group"},
		Text:            "hello",
	}

	incoming := parseTelegramMessage(msg)
	if incoming == nil {
		t.Fatal("expected non-nil message")
	}

	// Non-Forum groups: ThreadID should be empty
	if incoming.ThreadID != "" {
		t.Errorf("ThreadID = %q, want empty for non-Forum group", incoming.ThreadID)
	}
}

// A reply in a supergroup without topics carries message_thread_id too: the
// id of the reply chain. It is not a topic, and Telegram answers a send to it
// with "Bad Request: message thread not found".
func TestParseUpdate_ReplyChainIsNotATopic(t *testing.T) {
	parse := func(payload string) *im.IncomingMessage {
		t.Helper()
		var update telegramUpdate
		if err := json.Unmarshal([]byte(payload), &update); err != nil {
			t.Fatalf("unmarshal update: %v", err)
		}
		return parseUpdate(&update)
	}

	reply := parse(`{"update_id":1,"message":{"message_id":210,"message_thread_id":205,
		"from":{"id":1002,"first_name":"Bob"},"chat":{"id":-1008888,"type":"supergroup"},
		"reply_to_message":{"message_id":205},"text":"@weknora_bot and this one?"}}`)
	if reply.ThreadID != "" {
		t.Errorf("ThreadID = %q, want empty for a reply outside a forum topic", reply.ThreadID)
	}

	topic := parse(`{"update_id":2,"message":{"message_id":310,"message_thread_id":42,
		"is_topic_message":true,"from":{"id":1002,"first_name":"Bob"},
		"chat":{"id":-1009999,"type":"supergroup","is_forum":true},"text":"hello"}}`)
	if topic.ThreadID != "42" {
		t.Errorf("ThreadID = %q, want %q for a forum topic", topic.ThreadID, "42")
	}
}

func TestParseTelegramMessage_DirectMessage(t *testing.T) {
	msg := &telegramMsg{
		MessageID: 300,
		From:      &telegramUser{ID: 1003, FirstName: "Carol"},
		Chat:      telegramChat{ID: 1003, Type: "private"},
		Text:      "hi bot",
	}

	incoming := parseTelegramMessage(msg)
	if incoming == nil {
		t.Fatal("expected non-nil message")
	}

	if incoming.ThreadID != "" {
		t.Errorf("ThreadID = %q, want empty for DM", incoming.ThreadID)
	}
	if incoming.ChatType != im.ChatTypeDirect {
		t.Errorf("ChatType = %q, want %q", incoming.ChatType, im.ChatTypeDirect)
	}
}

// In a group, Telegram clients send a command picked from the bot's menu as
// "/command@botname". The command has to survive; only the address goes.
func TestParseTelegramMessage_GroupCommandAddressedToBot(t *testing.T) {
	tests := []struct {
		text string
		want string
	}{
		{"/help@weknora_bot", "/help"},
		{"/search@weknora_bot 报销流程", "/search 报销流程"},
		{"/search@weknora_bot\n报销流程", "/search 报销流程"},
		{"  /stop@weknora_bot  ", "/stop"},
		{"/stop", "/stop"},
		{"/search 报销流程", "/search 报销流程"},
		{"@weknora_bot 报销流程是什么", "报销流程是什么"},
		{"@weknora_bot\n报销流程是什么", "报销流程是什么"},
		{"报销流程是什么", "报销流程是什么"},
		{"报销找 @alice 还是 @bob", "报销找 @alice 还是 @bob"},
	}
	for _, tt := range tests {
		incoming := parseTelegramMessage(&telegramMsg{
			MessageID: 500,
			From:      &telegramUser{ID: 1005, FirstName: "Erin"},
			Chat:      telegramChat{ID: -6666, Type: "supergroup"},
			Text:      tt.text,
		})
		if incoming.Content != tt.want {
			t.Errorf("Content for %q = %q, want %q", tt.text, incoming.Content, tt.want)
		}
	}
}

// The question sent along with a photo or a document arrives as "caption",
// not "text".
func TestParseUpdate_CaptionIsTheQuestion(t *testing.T) {
	parse := func(payload string) *im.IncomingMessage {
		t.Helper()
		var update telegramUpdate
		if err := json.Unmarshal([]byte(payload), &update); err != nil {
			t.Fatalf("unmarshal update: %v", err)
		}
		return parseUpdate(&update)
	}

	photo := parse(`{"update_id":1,"message":{"message_id":600,
		"from":{"id":1006,"first_name":"Frank"},"chat":{"id":1006,"type":"private"},
		"photo":[{"file_id":"small","file_size":900,"width":90,"height":60},
			{"file_id":"large","file_size":90000,"width":1280,"height":853}],
		"caption":"这张发票能报销吗？"}}`)
	if photo.MessageType != im.MessageTypeImage || photo.FileKey != "large" {
		t.Errorf("photo parsed as %q with file %q", photo.MessageType, photo.FileKey)
	}
	if photo.Content != "这张发票能报销吗？" {
		t.Errorf("photo Content = %q, want the caption", photo.Content)
	}

	document := parse(`{"update_id":2,"message":{"message_id":601,
		"from":{"id":1006,"first_name":"Frank"},"chat":{"id":-1005555,"type":"supergroup"},
		"document":{"file_id":"doc-9","file_name":"合同.pdf","file_size":4096},
		"caption":"@weknora_bot 总结一下这份合同"}}`)
	if document.MessageType != im.MessageTypeFile {
		t.Errorf("document MessageType = %q, want %q", document.MessageType, im.MessageTypeFile)
	}
	if document.Content != "总结一下这份合同" {
		t.Errorf("document Content = %q, want the caption without the mention", document.Content)
	}

	bare := parse(`{"update_id":3,"message":{"message_id":602,
		"from":{"id":1006,"first_name":"Frank"},"chat":{"id":1006,"type":"private"},
		"document":{"file_id":"doc-10","file_name":"a.pdf","file_size":1}}}`)
	if bare.Content != "" {
		t.Errorf("Content = %q, want empty without a caption", bare.Content)
	}
}

func TestParseTelegramMessage_NilMessage(t *testing.T) {
	incoming := parseTelegramMessage(nil)
	if incoming != nil {
		t.Error("expected nil for nil message")
	}
}

func TestParseTelegramMessage_Document(t *testing.T) {
	msg := &telegramMsg{
		MessageID:       400,
		MessageThreadID: 7, // in a Forum topic
		IsTopicMessage:  true,
		From:            &telegramUser{ID: 1004, FirstName: "Dave"},
		Chat:            telegramChat{ID: -7777, Type: "supergroup"},
		Document: &telegramDoc{
			FileID:   "doc-123",
			FileName: "report.pdf",
			FileSize: 2048,
		},
	}

	incoming := parseTelegramMessage(msg)
	if incoming == nil {
		t.Fatal("expected non-nil message")
	}

	if incoming.ThreadID != "7" {
		t.Errorf("ThreadID = %q, want %q", incoming.ThreadID, "7")
	}
	if incoming.MessageType != im.MessageTypeFile {
		t.Errorf("MessageType = %q, want %q", incoming.MessageType, im.MessageTypeFile)
	}
}

func TestParseUpdate_NilMessage(t *testing.T) {
	update := &telegramUpdate{UpdateID: 1, Message: nil}
	incoming := parseUpdate(update)
	if incoming != nil {
		t.Error("expected nil for nil update.Message")
	}
}

type apiCall struct {
	method string
	body   map[string]any
}

type apiTransport func(*http.Request) (*http.Response, error)

func (f apiTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// stubBotAPI answers Bot API calls in place of api.telegram.org and records
// them. Like Telegram, it rejects a text over the message limit and a text
// that is blank; accept can reject further calls.
func stubBotAPI(t *testing.T, accept func(apiCall) bool) *[]apiCall {
	t.Helper()
	return stubBotAPIResponse(t, func(call apiCall) string {
		text, _ := call.body["text"].(string)
		tooLong := len(utf16.Encode([]rune(text))) > maxMessageUnits
		if tooLong || strings.TrimSpace(text) == "" || (accept != nil && !accept(call)) {
			return `{"ok":false,"description":"Bad Request"}`
		}
		return `{"ok":true,"result":{}}`
	})
}

func stubBotAPIResponse(t *testing.T, response func(apiCall) string) *[]apiCall {
	t.Helper()
	previous := httpClient
	t.Cleanup(func() { httpClient = previous })

	var calls []apiCall
	httpClient = &http.Client{Transport: apiTransport(func(r *http.Request) (*http.Response, error) {
		call := apiCall{method: path.Base(r.URL.Path)}
		if err := json.NewDecoder(r.Body).Decode(&call.body); err != nil {
			t.Errorf("decode %s body: %v", call.method, err)
		}
		calls = append(calls, call)

		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(response(call))),
		}, nil
	})}
	return &calls
}

func joinTexts(calls []apiCall) string {
	var text strings.Builder
	for _, call := range calls {
		part, _ := call.body["text"].(string)
		text.WriteString(part)
	}
	return text.String()
}

func TestSplitMessageTextKeepsEveryPartWithinTheLimit(t *testing.T) {
	for name, text := range map[string]string{
		"empty":           "",
		"short":           "short",
		"at the limit":    strings.Repeat("x", maxMessageUnits),
		"one over":        strings.Repeat("x", maxMessageUnits+1),
		"chinese":         strings.Repeat("图", 3*maxMessageUnits),
		"surrogate pairs": "x" + strings.Repeat("😀", maxMessageUnits),
		"lines":           strings.Repeat("中文答案 ✅\n", 1500),
	} {
		t.Run(name, func(t *testing.T) {
			parts := splitMessageText(text)
			if strings.Join(parts, "") != text {
				t.Fatal("text changed when splitting")
			}
			for _, part := range parts {
				if units := len(utf16.Encode([]rune(part))); units > maxMessageUnits || !utf8.ValidString(part) {
					t.Fatalf("part has %d UTF-16 units or is not valid UTF-8", units)
				}
			}
		})
	}
}

func TestSplitMessageTextSplitsOnlyWhenNeededAndPrefersLineBreaks(t *testing.T) {
	if parts := splitMessageText(strings.Repeat("x", maxMessageUnits)); len(parts) != 1 {
		t.Errorf("text at the limit split into %d parts", len(parts))
	}
	parts := splitMessageText(strings.Repeat("中文答案 ✅\n", 1500))
	if len(parts) < 2 {
		t.Fatalf("long text split into %d parts", len(parts))
	}
	for _, part := range parts[:len(parts)-1] {
		if !strings.HasSuffix(part, "\n") {
			t.Fatalf("part ends inside a line: %q", part[len(part)-16:])
		}
	}
}

func TestSendReplySplitsALongAnswer(t *testing.T) {
	calls := stubBotAPI(t, nil)
	answer := strings.Repeat("中文答案 ✅\n", 1500)

	err := NewWebhookAdapter("token", "").SendReply(context.Background(),
		&im.IncomingMessage{ChatID: "-100", ThreadID: "42"}, &im.ReplyMessage{Content: answer, IsFinal: true})
	if err != nil {
		t.Fatalf("SendReply: %v", err)
	}

	if len(*calls) < 2 || joinTexts(*calls) != im.FormatIMDisplayContent(answer, im.StreamDisplayFinal) {
		t.Fatalf("answer lost or duplicated across %d messages", len(*calls))
	}
	for _, call := range *calls {
		body := call.body
		if call.method != "sendMessage" || body["chat_id"] != "-100" || body["message_thread_id"] != float64(42) {
			t.Fatalf("part sent outside the chat or topic: %s %v", call.method, body)
		}
	}
}

func TestFinalizeStreamDoesNotSendABlankLastPart(t *testing.T) {
	calls := stubBotAPI(t, nil)
	streamID := startTestStream(t)

	err := NewWebhookAdapter("token", "").FinalizeStream(context.Background(),
		&im.IncomingMessage{ChatID: "-100"}, streamID, strings.Repeat("x", maxMessageUnits)+"\n\n")
	if err != nil {
		t.Fatalf("FinalizeStream: %v", err)
	}

	if len(*calls) != 1 || (*calls)[0].method != "editMessageText" {
		t.Fatalf("calls = %+v, want one edit of the placeholder", *calls)
	}
}

func TestSendMessageRetriesAPartTelegramCannotParseAsPlainText(t *testing.T) {
	calls := stubBotAPI(t, func(call apiCall) bool { return call.body["parse_mode"] == nil })

	err := NewWebhookAdapter("token", "").SendReply(context.Background(),
		&im.IncomingMessage{ChatID: "-100"}, &im.ReplyMessage{Content: "an *unclosed entity", IsFinal: true})
	if err != nil {
		t.Fatalf("SendReply: %v", err)
	}

	if len(*calls) != 2 || (*calls)[1].body["parse_mode"] != nil || (*calls)[1].body["text"] != "an *unclosed entity" {
		t.Fatalf("calls = %+v, want a Markdown attempt and a plain retry", *calls)
	}
}

func startTestStream(t *testing.T) string {
	t.Helper()
	const streamID = "-100:7"
	streamsMu.Lock()
	streams[streamID] = &streamState{msgID: "7", chatID: "-100", createdAt: time.Now()}
	streamsMu.Unlock()
	t.Cleanup(func() {
		streamsMu.Lock()
		delete(streams, streamID)
		streamsMu.Unlock()
	})
	return streamID
}

func TestFinalizeStreamSendsTheRestOfALongAnswer(t *testing.T) {
	calls := stubBotAPI(t, nil)
	streamID := startTestStream(t)
	answer := strings.Repeat("中文答案 ✅\n", 1500)

	err := NewWebhookAdapter("token", "").FinalizeStream(context.Background(),
		&im.IncomingMessage{ChatID: "-100", ThreadID: "42"}, streamID, answer)
	if err != nil {
		t.Fatalf("FinalizeStream: %v", err)
	}

	if len(*calls) < 2 || joinTexts(*calls) != answer {
		t.Fatalf("answer lost or duplicated across %d calls", len(*calls))
	}
	if first := (*calls)[0]; first.method != "editMessageText" || first.body["message_id"] != float64(7) {
		t.Fatalf("first part did not replace the placeholder: %s %v", first.method, first.body)
	}
	for _, call := range (*calls)[1:] {
		if call.method != "sendMessage" || call.body["message_thread_id"] != float64(42) {
			t.Fatalf("later part not sent to the topic: %s %v", call.method, call.body)
		}
	}
}

func TestFinalizeStreamReportsAPartItCouldNotSend(t *testing.T) {
	// The IM service resends the answer as a plain reply when FinalizeStream
	// fails, so a lost part must not be reported as success
	stubBotAPI(t, func(call apiCall) bool { return call.method != "sendMessage" })
	streamID := startTestStream(t)

	err := NewWebhookAdapter("token", "").FinalizeStream(context.Background(),
		&im.IncomingMessage{ChatID: "-100"}, streamID, strings.Repeat("x", maxMessageUnits+1))
	if err == nil {
		t.Fatal("FinalizeStream reported success with a part unsent")
	}
}

func TestFinalizeStreamReportsFailedPlaceholderEdit(t *testing.T) {
	for _, answer := range []string{"short answer", strings.Repeat("x", maxMessageUnits+1)} {
		calls := stubBotAPIResponse(t, func(call apiCall) string {
			if call.method == "editMessageText" {
				return `{"ok":false,"error_code":400,"description":"Bad Request: message to edit not found"}`
			}
			return `{"ok":true,"result":{}}`
		})
		streamID := startTestStream(t)
		err := NewWebhookAdapter("token", "").FinalizeStream(context.Background(),
			&im.IncomingMessage{ChatID: "-100"}, streamID, answer)
		if err == nil || !strings.Contains(err.Error(), "message to edit not found") {
			t.Fatalf("FinalizeStream must report the failed placeholder edit: %v", err)
		}
		if len(*calls) != 2 || (*calls)[0].body["parse_mode"] != "Markdown" ||
			(*calls)[1].method != "editMessageText" || (*calls)[1].body["parse_mode"] != nil {
			t.Fatalf("calls = %+v, want only the Markdown edit and its plain retry", *calls)
		}
	}
}

func TestFinalizeStreamAcceptsAnUnchangedPlaceholder(t *testing.T) {
	calls := stubBotAPIResponse(t, func(call apiCall) string {
		switch {
		case call.method != "editMessageText":
			return `{"ok":true,"result":{}}`
		case call.body["parse_mode"] == "Markdown":
			return `{"ok":false,"error_code":400,"description":"Bad Request: can't parse entities"}`
		default:
			return `{"ok":false,"error_code":400,"description":` +
				`"Bad Request: message is not modified: specified new message content is exactly the same"}`
		}
	})
	streamID := startTestStream(t)
	err := NewWebhookAdapter("token", "").FinalizeStream(context.Background(),
		&im.IncomingMessage{ChatID: "-100"}, streamID, strings.Repeat("x", maxMessageUnits)+"tail")
	if err != nil {
		t.Fatalf("FinalizeStream rejected an already delivered first part: %v", err)
	}
	if len(*calls) != 3 || (*calls)[2].method != "sendMessage" || (*calls)[2].body["text"] != "tail" {
		t.Fatalf("calls = %+v, want only one message after the edits", *calls)
	}
}
