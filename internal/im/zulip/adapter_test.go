package zulip

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Tencent/WeKnora/internal/im"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func allowLocalZulip(t *testing.T) {
	t.Helper()
	t.Setenv("SSRF_WHITELIST", "127.0.0.1,localhost")
	utils.ResetSSRFWhitelistForTest()
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
}

func callbackContext(body string) *gin.Context {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/callback", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	return c
}

func callbackBody(kind, recipients string) string {
	if recipients == "" {
		recipients = `"team"`
	}
	return `{"token":"secret","bot_email":"bot@example.com","bot_full_name":"Helper",` +
		`"data":"@**Helper|42** question with literal @**Helper**",` +
		`"message":{"id":100,"sender_id":5,"sender_email":"alice@example.com",` +
		`"sender_full_name":"Alice","type":"` + kind + `","stream_id":9,"subject":"topic / 中文",` +
		`"display_recipient":` + recipients + `}}`
}

func testAdapter() *Adapter {
	return &Adapter{client: &Client{baseURL: "https://example.com/api/v1", email: "bot@example.com"}, token: "secret"}
}

func TestZulipCallbacksPreserveTopicAndRecipients(t *testing.T) {
	adapter := testAdapter()
	ctx := callbackContext(callbackBody("stream", ""))
	require.NoError(t, adapter.VerifyCallback(ctx))
	message, err := adapter.ParseCallback(ctx)
	require.NoError(t, err)
	require.Equal(t, im.PlatformZulip, message.Platform)
	require.Equal(t, im.ChatTypeGroup, message.ChatType)
	require.Equal(t, "question with literal @**Helper**", message.Content)
	require.Equal(t, "9", message.Extra["stream_id"])
	require.Equal(t, "topic / 中文", message.Extra["topic"])
	require.NotEmpty(t, message.ThreadID)
	require.LessOrEqual(t, len(message.ThreadID), 128)
	caseVariant, err := adapter.ParseCallback(callbackContext(strings.ReplaceAll(
		callbackBody("stream", ""), "topic / 中文", "TOPIC / 中文")))
	require.NoError(t, err)
	require.Equal(t, message.ThreadID, caseVariant.ThreadID, "Zulip topic identity ignores case")
	require.Equal(t, "TOPIC / 中文", caseVariant.Extra["topic"], "replies retain the provider spelling")

	ctx = callbackContext(callbackBody("private", `[{"id":42},{"id":7},{"id":5},{"id":7}]`))
	direct, err := adapter.ParseCallback(ctx)
	require.NoError(t, err)
	require.Equal(t, im.ChatTypeDirect, direct.ChatType)
	require.Equal(t, "[5,7,42]", direct.Extra["recipients"])
	require.LessOrEqual(t, len(direct.ChatID), 128)
	require.Empty(t, direct.ThreadID)
	other, err := adapter.ParseCallback(callbackContext(callbackBody("private", `[{"id":42},{"id":8}]`)))
	require.NoError(t, err)
	require.NotEqual(t, direct.ChatID, other.ChatID, "group DMs with different members must not share history")
	otherServer := testAdapter()
	otherServer.client.baseURL = "https://other.example.com/api/v1"
	foreign, err := otherServer.ParseCallback(callbackContext(callbackBody("stream", "")))
	require.NoError(t, err)
	require.NotEqual(t, message.ChatID, foreign.ChatID, "numeric Zulip IDs are only server-local")
	require.NotEqual(t, message.UserID, foreign.UserID)
	require.NotEqual(t, message.MessageID, foreign.MessageID,
		"the IM deduplication store is global, while Zulip message IDs are organization-local")
	repeated, err := adapter.ParseCallback(callbackContext(callbackBody("stream", "")))
	require.NoError(t, err)
	require.Equal(t, message.MessageID, repeated.MessageID, "replayed callbacks must still deduplicate")
	require.True(t, strings.HasPrefix(message.MessageID, "zulip:"))
}

func TestZulipRejectsInvalidCallbacksAndAvoidsSelfReplies(t *testing.T) {
	adapter := testAdapter()
	for _, body := range []string{
		`{`, strings.ReplaceAll(callbackBody("stream", ""), `"secret"`, `"wrong"`),
		strings.ReplaceAll(callbackBody("stream", ""), `"bot@example.com"`, `"another@example.com"`),
		strings.Repeat("x", (4<<20)+1),
	} {
		require.Error(t, adapter.VerifyCallback(callbackContext(body)))
	}
	require.Error(t, (&Adapter{}).VerifyCallback(callbackContext(`{}`)))
	self := strings.ReplaceAll(callbackBody("stream", ""), `"alice@example.com"`, `"bot@example.com"`)
	message, err := adapter.ParseCallback(callbackContext(self))
	require.NoError(t, err)
	require.Nil(t, message)
	for _, body := range []string{
		strings.ReplaceAll(callbackBody("stream", ""), `"stream_id":9`, `"stream_id":0`),
		callbackBody("private", `[]`), callbackBody("private", `[{"id":-1}]`),
	} {
		_, err := adapter.ParseCallback(callbackContext(body))
		require.Error(t, err)
	}
}

func TestZulipStreamingAndPlainRepliesUseConfiguredRESTServer(t *testing.T) {
	allowLocalZulip(t)
	var mu sync.Mutex
	var methods, contents, recipients, topics []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		email, key, ok := r.BasicAuth()
		require.True(t, ok)
		require.Equal(t, "bot@example.com", email)
		require.Equal(t, "api-secret", key)
		require.NoError(t, r.ParseForm())
		mu.Lock()
		methods = append(methods, r.Method+" "+r.URL.Path)
		contents = append(contents, r.FormValue("content"))
		recipients = append(recipients, r.FormValue("to"))
		topics = append(topics, r.FormValue("topic"))
		mu.Unlock()
		_, _ = io.WriteString(w, `{"result":"success","msg":"","id":123}`)
	}))
	defer server.Close()
	client, err := NewClient(server.URL+"/zulip/", "bot@example.com", "api-secret")
	require.NoError(t, err)
	adapter := &Adapter{client: client, token: "secret"}
	message, err := adapter.ParseCallback(callbackContext(callbackBody("stream", "")))
	require.NoError(t, err)
	message.Extra["response_url"] = "https://evil.example/never-used"
	id, err := adapter.StartStream(t.Context(), message)
	require.NoError(t, err)
	require.Equal(t, "123", id)
	require.NoError(t, adapter.UpdateStreamContent(t.Context(), message, id, "partial 中文"))
	require.NoError(t, adapter.FinalizeStream(t.Context(), message, id, "final answer"))
	require.NoError(t, adapter.EndStream(t.Context(), message, id))
	direct, err := adapter.ParseCallback(callbackContext(callbackBody("private", `[{"id":42},{"id":5}]`)))
	require.NoError(t, err)
	require.NoError(t, adapter.SendReply(t.Context(), direct, &im.ReplyMessage{Content: "direct answer"}))
	require.Equal(t, []string{
		"POST /zulip/api/v1/messages", "PATCH /zulip/api/v1/messages/123",
		"PATCH /zulip/api/v1/messages/123", "POST /zulip/api/v1/messages",
	}, methods)
	require.Equal(t, []string{"partial 中文", "final answer", "direct answer"}, contents[1:])
	require.Equal(t, []string{"9", "", "", "[5,42]"}, recipients)
	require.Equal(t, "topic / 中文", topics[0])
	require.Error(t, client.edit(t.Context(), "../other", "text"))
}

func TestZulipHTTPFailuresCancellationAndRedirects(t *testing.T) {
	allowLocalZulip(t)
	for _, tc := range []struct {
		name, body string
		status     int
	}{
		{"http", `{"api_key":"do-not-expose"}`, 401},
		{"api_error", `{"result":"error","msg":"do-not-expose"}`, 200},
		{"malformed", `{`, 200},
		{"missing_id", `{"result":"success"}`, 200},
		{"redirect", ``, 307},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/replayed" {
					t.Error("must not follow redirects")
				}
				w.Header().Set("Location", "/replayed")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			client, err := NewClient(server.URL, "bot@example.com", "key")
			require.NoError(t, err)
			_, err = client.send(t.Context(), &im.IncomingMessage{
				ChatType: im.ChatTypeGroup, Extra: map[string]string{"stream_id": "9", "topic": "test"},
			}, "answer")
			require.Error(t, err)
			require.NotContains(t, err.Error(), "do-not-expose")
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			_, err = client.request(ctx, http.MethodPost, "/messages", nil)
			require.ErrorIs(t, err, context.Canceled)
		})
	}
}

func TestZulipFactoryAndURLValidation(t *testing.T) {
	allowLocalZulip(t)
	credentials, err := json.Marshal(map[string]string{
		"site_url": "http://127.0.0.1:8000", "bot_email": "bot@example.com",
		"api_key": "key", "outgoing_token": "token",
	})
	require.NoError(t, err)
	channel := &im.IMChannel{Credentials: credentials}
	adapter, stop, err := NewFactory()(t.Context(), channel, nil)
	require.NoError(t, err)
	require.Equal(t, im.PlatformZulip, adapter.Platform())
	stop()
	channel.Mode = "websocket"
	_, _, err = NewFactory()(t.Context(), channel, nil)
	require.Error(t, err)
	for _, endpoint := range []string{
		"file:///tmp/x", "https://user:secret@example.com", "https://example.com?x=1", "https://example.com#x",
		"http://192.168.254.254",
	} {
		_, err := NewClient(endpoint, "bot@example.com", "key")
		require.Error(t, err)
	}
}
