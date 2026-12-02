package feishu

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/im"
	"github.com/gin-gonic/gin"
)

func TestFeishuThreadID_ThreadedReply(t *testing.T) {
	// Simulate: message is a reply in a thread (root_id is set)
	msg := &feishuMessage{
		MessageID: "msg-reply-1",
		RootID:    "msg-root-1",
		ParentID:  "msg-parent-1",
	}

	threadID := msg.RootID
	if threadID == "" {
		threadID = msg.MessageID
	}

	if threadID != "msg-root-1" {
		t.Errorf("threadID = %q, want %q", threadID, "msg-root-1")
	}
}

func TestFeishuThreadID_TopLevelMessage(t *testing.T) {
	// Simulate: top-level message (root_id is empty)
	msg := &feishuMessage{
		MessageID: "msg-top-1",
		RootID:    "",
		ParentID:  "",
	}

	threadID := msg.RootID
	if threadID == "" {
		threadID = msg.MessageID
	}

	if threadID != "msg-top-1" {
		t.Errorf("threadID = %q, want %q (should use MessageID as fallback)", threadID, "msg-top-1")
	}
}

func TestFeishuMessageStruct_JSONFields(t *testing.T) {
	// Verify the struct fields exist and have correct zero values
	msg := feishuMessage{}
	if msg.RootID != "" {
		t.Errorf("RootID zero value = %q, want empty", msg.RootID)
	}
	if msg.ParentID != "" {
		t.Errorf("ParentID zero value = %q, want empty", msg.ParentID)
	}
	if msg.MessageID != "" {
		t.Errorf("MessageID zero value = %q, want empty", msg.MessageID)
	}
}

func TestParseCallbackGroupMentionGate(t *testing.T) {
	t.Setenv("FEISHU_IGNORE_MENTION_ALL", "")
	useTestHTTPClient(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/open-apis/auth/v3/tenant_access_token/internal":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0, "tenant_access_token": "test-token", "expire": 7200,
			})
		case "/open-apis/bot/v3/info":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0, "msg": "ok",
				"bot": map[string]any{"open_id": "ou_this_bot"},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	adapter, err := NewAdapter(testRegion(srv.URL), "app", "secret", "", "", "")
	if err != nil {
		t.Fatalf("NewAdapter: %v", err)
	}

	gin.SetMode(gin.TestMode)

	tests := []struct {
		name     string
		mentions string
		text     string
		kind     string
		wantNil  bool
	}{
		{
			name:     "no mention",
			mentions: `[]`,
			wantNil:  true,
		},
		{
			name:     "mentions a different bot",
			mentions: `[{"key":"@_user_1","mentioned_type":"bot","id":{"open_id":"ou_other_bot"}}]`,
			wantNil:  true,
		},
		{
			name:     "everyone broadcast also mentions this bot",
			mentions: `[{"key":"@_user_1","mentioned_type":"bot","id":{"open_id":"ou_this_bot"}}]`,
			text:     "@//_all/ @_user_1 hello",
			wantNil:  true,
		},
		{
			name:     "rich broadcast also mentions this bot",
			mentions: `[{"key":"@_user_1","mentioned_type":"bot","id":{"open_id":"ou_this_bot"}}]`,
			text:     `{"content":[[{"tag":"at","user_id":"all"},{"tag":"text","text":"hello"}]]}`,
			kind:     "post", wantNil: true,
		},
		{
			name:     "mentions this bot",
			mentions: `[{"key":"@_user_1","mentioned_type":"bot","id":{"open_id":"ou_this_bot"}}]`,
			wantNil:  false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			content := test.text
			if content == "" {
				content = "@_user_1 hello"
			}
			encoded, _ := json.Marshal(map[string]string{"text": content})
			if test.kind == "post" {
				encoded = []byte(test.text)
			}
			kind := test.kind
			if kind == "" {
				kind = "text"
			}
			quoted, _ := json.Marshal(string(encoded))
			body := `{"header":{"event_type":"im.message.receive_v1"},"event":{"message":{` +
				`"message_id":"om_1","message_type":"` + kind + `","chat_type":"group","chat_id":"oc_group",` +
				`"content":` + string(quoted) + `,"mentions":` + test.mentions + `}}}`
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewBufferString(body))
			ctx.Request.Header.Set("Content-Type", "application/json")

			got, err := adapter.ParseCallback(ctx)
			if err != nil {
				t.Fatalf("ParseCallback: %v", err)
			}
			if test.wantNil && got != nil {
				t.Fatalf("ParseCallback() = %+v, want nil", got)
			}
			if !test.wantNil {
				if got == nil {
					t.Fatal("ParseCallback() returned nil, want message mentioning this bot")
				}
				if got.ChatType != im.ChatTypeGroup || got.Content != "hello" {
					t.Fatalf("ParseCallback() = %+v, want group message with content \"hello\"", got)
				}
			}
		})
	}

	body := `{"header":{"event_type":"im.message.receive_v1"},"event":{"message":{` +
		`"message_id":"om_2","message_type":"text","chat_type":"group","chat_id":"oc_group",` +
		`"content":"{\"text\":\"@_user_1 @_user_2 hello\"}",` +
		`"mentions":[{"key":"@_user_1","name":"王五","mentioned_type":"user","id":{"open_id":"ou_person"}},` +
		`{"key":"@_user_2","mentioned_type":"bot","id":{"open_id":"ou_this_bot"}}]}}}`
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewBufferString(body))
	got, err := adapter.ParseCallback(ctx)
	if err != nil || got == nil || got.Content != "@王五 hello" {
		t.Fatalf("ParseCallback() = %+v, %v; want person mention before bot", got, err)
	}
}

func TestParseCallbackResolvesDirectMentions(t *testing.T) {
	adapter := &Adapter{region: RegionFeishu}
	gin.SetMode(gin.TestMode)
	tests := []struct {
		name    string
		msgType string
		content string
		want    string
	}{
		{"text", "text", `{"text":"@_user_1 能获取到信息吗？"}`, "@李朝盛 能获取到信息吗？"},
		{"post", "post", `{"content":[[{"tag":"at","user_id":"ou_person"},` +
			`{"tag":"text","text":" 能获取到信息吗？"}]]}`, "@李朝盛 能获取到信息吗？"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body, err := json.Marshal(map[string]any{
				"header": map[string]any{"event_type": "im.message.receive_v1"},
				"event": map[string]any{"message": map[string]any{
					"message_id": "om_1", "message_type": tt.msgType, "chat_type": "p2p",
					"content": tt.content,
					"mentions": []map[string]any{{
						"key": "@_user_1", "name": "李朝盛",
						"mentioned_type": "user", "id": map[string]string{"open_id": "ou_person"},
					}},
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
			got, err := adapter.ParseCallback(ctx)
			if err != nil || got == nil || got.Content != tt.want {
				t.Fatalf("ParseCallback() = %+v, %v; want content %q", got, err, tt.want)
			}
		})
	}
}

func TestImageCacheKey_StripsQuery(t *testing.T) {
	cases := map[string]string{
		"https://host/a.png?sig=1&t=2": "https://host/a.png",
		"https://host/a.png":           "https://host/a.png",
	}
	for in, want := range cases {
		if got := imageCacheKey(in); got != want {
			t.Errorf("imageCacheKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestResolveMarkdownImages_NoImageUnchanged(t *testing.T) {
	a := &Adapter{region: RegionFeishu}
	in := "hello **world** [link](https://example.com)"
	if got := a.resolveMarkdownImages(context.Background(), "tok", in); got != in {
		t.Errorf("content without image was modified: %q", got)
	}
}

func TestResolveMarkdownImages_FallbackToLinkOnFailure(t *testing.T) {
	a := &Adapter{region: RegionFeishu}
	// A direct-IP loopback URL fails SSRF validation before any network call,
	// so the image must degrade to a plain markdown link (never left as ![]()).
	in := "see ![diagram](http://127.0.0.1/x.png) here"
	got := a.resolveMarkdownImages(context.Background(), "tok", in)
	if strings.Contains(got, "![") {
		t.Errorf("failed image should not remain as image markdown: %q", got)
	}
	if !strings.Contains(got, "[diagram](http://127.0.0.1/x.png)") {
		t.Errorf("expected link fallback with alt text, got: %q", got)
	}
}

func TestResolveMarkdownImages_InternalHandleFallsBackToPlainText(t *testing.T) {
	a := &Adapter{region: RegionFeishu}
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "resource handle",
			in:   "see ![diagram](resource://Zb2IrqfTdlCFkbUqFtmS5A) here",
			want: "see diagram here",
		},
		{
			name: "local scheme",
			in:   "see ![shot](local://10000/exports/a.png) here",
			want: "see shot here",
		},
		{
			name: "empty alt uses region label",
			in:   "![](resource://Zb2IrqfTdlCFkbUqFtmS5A)",
			want: "图片",
		},
		{
			name: "mixed internal and failed http",
			in:   "![diagram](resource://Zb2IrqfTdlCFkbUqFtmS5A) and ![x](http://127.0.0.1/x.png)",
			want: "diagram and [x](http://127.0.0.1/x.png)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := a.resolveMarkdownImages(context.Background(), "tok", tt.in)
			if got != tt.want {
				t.Errorf("fallback = %q, want %q", got, tt.want)
			}
			if strings.Contains(got, "![") {
				t.Errorf("failed image should not remain as image markdown: %q", got)
			}
			if strings.Contains(got, "resource://") || strings.Contains(got, "local://") {
				t.Errorf("internal scheme must not remain in card markdown: %q", got)
			}
		})
	}
}

func TestResolveMarkdownImages_UppercaseHTTPSchemeStillUploads(t *testing.T) {
	a := &Adapter{region: RegionFeishu}
	// IM rewrite may emit HTTPS://; loopback still fails SSRF and must degrade
	// to a link rather than being treated as a non-HTTP handle.
	got := a.resolveMarkdownImages(context.Background(), "tok", "![](HTTPS://127.0.0.1/x.png)")
	want := "[图片](HTTPS://127.0.0.1/x.png)"
	if got != want {
		t.Errorf("uppercase scheme fallback = %q, want %q", got, want)
	}
}

// An image with no alt text falls back to the region's own label, so Lark users
// do not get a Chinese link label.
func TestResolveMarkdownImages_FallbackLabelFollowsRegion(t *testing.T) {
	for _, region := range []Region{RegionFeishu, RegionLark} {
		a := &Adapter{region: region}
		got := a.resolveMarkdownImages(context.Background(), "tok", "![](http://127.0.0.1/x.png)")
		want := "[" + region.ImageFallbackLabel + "](http://127.0.0.1/x.png)"
		if got != want {
			t.Errorf("%s fallback = %q, want %q", region.Label, got, want)
		}
	}
}

func TestEndStreamFinalizesCardSummary(t *testing.T) {
	useTestHTTPClient(t)
	type recordedRequest struct {
		method        string
		path          string
		authorization string
		sequence      int
		content       string
		settings      string
		statePresent  bool
	}
	var requests []recordedRequest

	const cardID = "card-final-summary"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0, "tenant_access_token": "test-token", "expire": 7200,
			})
			return
		}

		var body struct {
			Sequence int    `json:"sequence"`
			Content  string `json:"content"`
			Settings string `json:"settings"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode %s: %v", r.URL.Path, err)
		}
		feishuStreamsMu.Lock()
		_, statePresent := feishuStreams[cardID]
		feishuStreamsMu.Unlock()
		requests = append(requests, recordedRequest{
			method: r.Method, path: r.URL.Path, authorization: r.Header.Get("Authorization"),
			sequence: body.Sequence, content: body.Content, settings: body.Settings,
			statePresent: statePresent,
		})
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "msg": "ok"})
	}))
	defer srv.Close()

	adapter, _ := NewAdapter(testRegion(srv.URL), "app", "secret", "", "", "")
	feishuStreamsMu.Lock()
	feishuStreams[cardID] = &feishuStreamState{}
	feishuStreamsMu.Unlock()
	t.Cleanup(func() {
		feishuStreamsMu.Lock()
		delete(feishuStreams, cardID)
		feishuStreamsMu.Unlock()
	})

	ctx := context.Background()
	if err := adapter.UpdateStreamContent(ctx, nil, cardID, "progress"); err != nil {
		t.Fatalf("UpdateStreamContent: %v", err)
	}
	const finalContent = "  最终\n回答  ✅  "
	if err := adapter.FinalizeStream(ctx, nil, cardID, finalContent); err != nil {
		t.Fatalf("FinalizeStream: %v", err)
	}
	if err := adapter.EndStream(ctx, nil, cardID); err != nil {
		t.Fatalf("EndStream: %v", err)
	}

	if len(requests) != 3 {
		t.Fatalf("CardKit request count = %d, want 3", len(requests))
	}
	for i, request := range requests {
		if request.authorization != "Bearer test-token" {
			t.Errorf("request %d Authorization = %q", i, request.authorization)
		}
		if request.sequence != i+1 {
			t.Errorf("request %d sequence = %d, want %d", i, request.sequence, i+1)
		}
	}
	if requests[1].content != finalContent {
		t.Errorf("final content = %q, want %q", requests[1].content, finalContent)
	}
	if requests[2].method != http.MethodPatch || requests[2].path != "/open-apis/cardkit/v1/cards/"+cardID+"/settings" {
		t.Errorf("final request = %s %s", requests[2].method, requests[2].path)
	}
	if !requests[2].statePresent {
		t.Error("stream state removed before final settings were delivered")
	}
	feishuStreamsMu.Lock()
	_, remaining := feishuStreams[cardID]
	feishuStreamsMu.Unlock()
	if remaining {
		t.Error("stream state retained after successful final settings")
	}

	var settings struct {
		Config *struct {
			StreamingMode *bool `json:"streaming_mode"`
			Summary       struct {
				Content string `json:"content"`
			} `json:"summary"`
		} `json:"config"`
	}
	if err := json.Unmarshal([]byte(requests[2].settings), &settings); err != nil {
		t.Fatalf("decode final settings: %v", err)
	}
	if settings.Config == nil || settings.Config.StreamingMode == nil || *settings.Config.StreamingMode {
		t.Fatalf("final settings did not disable streaming under config: %s", requests[2].settings)
	}
	if settings.Config.Summary.Content != "最终 回答 ✅" {
		t.Errorf("summary = %q, want %q", settings.Config.Summary.Content, "最终 回答 ✅")
	}

	if err := adapter.EndStream(ctx, nil, "missing-card"); err == nil {
		t.Fatal("EndStream missing state succeeded")
	}
	if len(requests) != 3 {
		t.Fatalf("missing state must not send a guessed sequence: request count = %d", len(requests))
	}
}

func TestEndStreamSummaryUsesLastSuccessfulContent(t *testing.T) {
	useTestHTTPClient(t)
	const cardID = "card-failed-final-content"
	var finalSettings string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0, "tenant_access_token": "test-token", "expire": 7200,
			})
			return
		}

		var body struct {
			Content  string `json:"content"`
			Settings string `json:"settings"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode %s: %v", r.URL.Path, err)
			return
		}
		if body.Content == "failed final content" {
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 1, "msg": "rejected"})
			return
		}
		if r.Method == http.MethodPatch {
			finalSettings = body.Settings
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "msg": "ok"})
	}))
	defer srv.Close()

	adapter, _ := NewAdapter(testRegion(srv.URL), "app", "secret", "", "", "")
	feishuStreamsMu.Lock()
	feishuStreams[cardID] = &feishuStreamState{}
	feishuStreamsMu.Unlock()
	t.Cleanup(func() {
		feishuStreamsMu.Lock()
		delete(feishuStreams, cardID)
		feishuStreamsMu.Unlock()
	})

	ctx := context.Background()
	if err := adapter.UpdateStreamContent(ctx, nil, cardID, "visible progress"); err != nil {
		t.Fatalf("UpdateStreamContent: %v", err)
	}
	if err := adapter.FinalizeStream(ctx, nil, cardID, "failed final content"); err == nil {
		t.Fatal("FinalizeStream succeeded, want CardKit rejection")
	}
	if err := adapter.EndStream(ctx, nil, cardID); err != nil {
		t.Fatalf("EndStream: %v", err)
	}

	var settings struct {
		Config struct {
			Summary struct {
				Content string `json:"content"`
			} `json:"summary"`
		} `json:"config"`
	}
	if err := json.Unmarshal([]byte(finalSettings), &settings); err != nil {
		t.Fatalf("decode final settings: %v", err)
	}
	if settings.Config.Summary.Content != "visible progress" {
		t.Errorf("summary = %q, want last successful content", settings.Config.Summary.Content)
	}
}

func TestEndStreamFinalizeOnlyUsesFinalContent(t *testing.T) {
	useTestHTTPClient(t)
	const cardID = "card-full-output"
	var finalSettings string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0, "tenant_access_token": "test-token", "expire": 7200,
			})
			return
		}
		var body struct {
			Settings string `json:"settings"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode %s: %v", r.URL.Path, err)
			return
		}
		if r.Method == http.MethodPatch {
			finalSettings = body.Settings
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "msg": "ok"})
	}))
	defer srv.Close()

	adapter, _ := NewAdapter(testRegion(srv.URL), "app", "secret", "", "", "")
	feishuStreamsMu.Lock()
	feishuStreams[cardID] = &feishuStreamState{}
	feishuStreamsMu.Unlock()
	t.Cleanup(func() {
		feishuStreamsMu.Lock()
		delete(feishuStreams, cardID)
		feishuStreamsMu.Unlock()
	})

	ctx := context.Background()
	if err := adapter.FinalizeStream(ctx, nil, cardID, "最终答案"); err != nil {
		t.Fatalf("FinalizeStream: %v", err)
	}
	if err := adapter.EndStream(ctx, nil, cardID); err != nil {
		t.Fatalf("EndStream: %v", err)
	}
	assertStreamingClosed(t, finalSettings, "最终答案")
}

func TestEndStreamOmitsEmptySummary(t *testing.T) {
	useTestHTTPClient(t)
	const cardID = "card-empty-summary"
	var finalSettings string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0, "tenant_access_token": "test-token", "expire": 7200,
			})
			return
		}
		var body struct {
			Settings string `json:"settings"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode %s: %v", r.URL.Path, err)
			return
		}
		if r.Method == http.MethodPatch {
			finalSettings = body.Settings
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "msg": "ok"})
	}))
	defer srv.Close()

	adapter, _ := NewAdapter(testRegion(srv.URL), "app", "secret", "", "", "")
	feishuStreamsMu.Lock()
	feishuStreams[cardID] = &feishuStreamState{}
	feishuStreamsMu.Unlock()
	t.Cleanup(func() {
		feishuStreamsMu.Lock()
		delete(feishuStreams, cardID)
		feishuStreamsMu.Unlock()
	})

	if err := adapter.EndStream(context.Background(), nil, cardID); err != nil {
		t.Fatalf("EndStream: %v", err)
	}
	assertStreamingClosed(t, finalSettings, "")
}

func TestCardSummaryPreview(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "collapse whitespace", in: "  最终\n回答\t✅  ", want: "最终 回答 ✅"},
		{name: "image keeps alt only", in: "![架构图](https://cdn.example/a.png?sig=secret) 说明", want: "架构图 说明"},
		{
			name: "resource image keeps alt only",
			in:   "![diagram](resource://Zb2IrqfTdlCFkbUqFtmS5A) 说明",
			want: "diagram 说明",
		},
		{name: "link keeps text only", in: "见 [文档](https://cdn.example/a.png?sig=secret) 说明", want: "见 文档 说明"},
		{name: "unicode limit", in: strings.Repeat("界", 121), want: strings.Repeat("界", 120)},
		{name: "empty", in: " \n\t ", want: ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := cardSummaryPreview(test.in); got != test.want {
				t.Errorf("cardSummaryPreview() = %q, want %q", got, test.want)
			}
		})
	}
}

type cardSettings struct {
	Config *struct {
		StreamingMode *bool `json:"streaming_mode"`
		Summary       *struct {
			Content string `json:"content"`
		} `json:"summary"`
	} `json:"config"`
}

func decodeCardSettings(t *testing.T, raw string) cardSettings {
	t.Helper()
	var settings cardSettings
	if err := json.Unmarshal([]byte(raw), &settings); err != nil {
		t.Fatalf("decode settings %q: %v", raw, err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &top); err != nil {
		t.Fatalf("decode settings map %q: %v", raw, err)
	}
	if _, ok := top["streaming_mode"]; ok {
		t.Fatalf("streaming_mode must be nested under config: %s", raw)
	}
	return settings
}

func assertStreamingClosed(t *testing.T, raw, wantSummary string) {
	t.Helper()
	settings := decodeCardSettings(t, raw)
	if settings.Config == nil || settings.Config.StreamingMode == nil || *settings.Config.StreamingMode {
		t.Fatalf("settings did not disable streaming under config: %s", raw)
	}
	if wantSummary == "" {
		if settings.Config.Summary != nil {
			t.Fatalf("settings included empty summary: %s", raw)
		}
		return
	}
	if settings.Config.Summary == nil || settings.Config.Summary.Content != wantSummary {
		t.Fatalf("summary = %v, want %q in %s", settings.Config.Summary, wantSummary, raw)
	}
}
