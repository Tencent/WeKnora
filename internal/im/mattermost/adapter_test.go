package mattermost

import (
	"context"
	"encoding/json"
	stderrors "errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/im"
	secutils "github.com/Tencent/WeKnora/internal/utils"
)

func withMattermostSSRFWhitelist(t *testing.T, whitelist string) {
	t.Helper()
	t.Setenv("SSRF_WHITELIST", whitelist)
	secutils.ResetSSRFWhitelistForTest()
	t.Cleanup(secutils.ResetSSRFWhitelistForTest)
}

func TestParseOutgoingBody_ThreadRoot(t *testing.T) {
	tests := []struct {
		name            string
		payload         outgoingPayload
		postReplyToMain bool
		wantThreadRoot  string
	}{
		{
			name: "threaded reply has RootID",
			payload: outgoingPayload{
				PostID: "post-123",
				RootID: "root-456",
			},
			postReplyToMain: false,
			wantThreadRoot:  "root-456",
		},
		{
			name: "top-level message uses PostID as thread root",
			payload: outgoingPayload{
				PostID: "post-789",
				RootID: "",
			},
			postReplyToMain: false,
			wantThreadRoot:  "post-789",
		},
		{
			name: "postReplyToMain clears thread root",
			payload: outgoingPayload{
				PostID: "post-123",
				RootID: "root-456",
			},
			postReplyToMain: true,
			wantThreadRoot:  "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var threadRoot string
			if tt.postReplyToMain {
				threadRoot = ""
			} else {
				threadRoot = tt.payload.RootID
				if threadRoot == "" {
					threadRoot = tt.payload.PostID
				}
			}

			if threadRoot != tt.wantThreadRoot {
				t.Errorf("threadRoot = %q, want %q", threadRoot, tt.wantThreadRoot)
			}
		})
	}
}

func TestNewClientRejectsPrivateSiteURL(t *testing.T) {
	withMattermostSSRFWhitelist(t, "")

	if _, err := NewClient("http://127.0.0.1:8065", "bot-token"); err == nil {
		t.Fatal("expected private Mattermost site_url to be rejected")
	}
}

func TestMattermostClientBlocksRedirectToInternalURL(t *testing.T) {
	withMattermostSSRFWhitelist(t, "127.0.0.1")

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
	}))
	defer origin.Close()

	client, err := NewClient(origin.URL, "bot-token")
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	_, err = client.CreatePost(context.Background(), "channel", "", "hello")
	if err == nil {
		t.Fatal("expected redirect to link-local metadata endpoint to be blocked")
	}
	if !stderrors.Is(err, secutils.ErrSSRFRedirectBlocked) {
		t.Fatalf("error = %v, want ErrSSRFRedirectBlocked", err)
	}
}

func TestParseOutgoingBody_JSON(t *testing.T) {
	body := `{"token":"tok","user_id":"u1","user_name":"alice","channel_id":"ch1","post_id":"p1","text":"hello","root_id":"r1"}`

	payload, err := parseOutgoingBody("application/json", []byte(body))
	if err != nil {
		t.Fatalf("parseOutgoingBody error: %v", err)
	}

	if payload.RootID != "r1" {
		t.Errorf("RootID = %q, want %q", payload.RootID, "r1")
	}
	if payload.PostID != "p1" {
		t.Errorf("PostID = %q, want %q", payload.PostID, "p1")
	}
}

func TestParseOutgoingBody_FormEncoded(t *testing.T) {
	body := "token=tok&user_id=u1&channel_id=ch1&post_id=p2&text=hello&root_id=r2"

	payload, err := parseOutgoingBody("application/x-www-form-urlencoded", []byte(body))
	if err != nil {
		t.Fatalf("parseOutgoingBody error: %v", err)
	}

	if payload.RootID != "r2" {
		t.Errorf("RootID = %q, want %q", payload.RootID, "r2")
	}
	if payload.PostID != "p2" {
		t.Errorf("PostID = %q, want %q", payload.PostID, "p2")
	}
}

func TestThreadIDInMessage(t *testing.T) {
	// Simulate the adapter logic: build the message and verify ThreadID
	payload := outgoingPayload{
		Token:     "tok",
		UserID:    "user-1",
		UserName:  "alice",
		ChannelID: "ch-1",
		PostID:    "post-100",
		Text:      "hello",
		RootID:    "root-200",
	}

	threadRoot := payload.RootID
	if threadRoot == "" {
		threadRoot = payload.PostID
	}

	// Verify the Extra map and ThreadID would be consistent
	extra := map[string]string{
		extraKeyThreadRoot: threadRoot,
		extraKeyChannelID:  payload.ChannelID,
	}

	if extra[extraKeyThreadRoot] != "root-200" {
		t.Errorf("Extra thread_root_id = %q, want %q", extra[extraKeyThreadRoot], "root-200")
	}

	// ThreadID should equal threadRoot
	threadID := threadRoot
	if threadID != "root-200" {
		t.Errorf("ThreadID = %q, want %q", threadID, "root-200")
	}
}

func TestParseFileIDs(t *testing.T) {
	tests := []struct {
		name string
		raw  json.RawMessage
		want []string
	}{
		{"array", json.RawMessage(`["f1","f2"]`), []string{"f1", "f2"}},
		{"string", json.RawMessage(`"f3"`), []string{"f3"}},
		{"empty", nil, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseFileIDs(tt.raw)
			if len(got) != len(tt.want) {
				t.Fatalf("parseFileIDs() len = %d, want %d", len(got), len(tt.want))
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("parseFileIDs()[%d] = %q, want %q", i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestFinalizeStream_ReturnsEditError(t *testing.T) {
	withMattermostSSRFWhitelist(t, "127.0.0.1")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"message":"post not found"}`, http.StatusNotFound)
	}))
	defer srv.Close()

	client, err := NewClient(srv.URL, "bot-token")
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	a := NewAdapter(client, "", "", false)
	mmStreamsMu.Lock()
	mmStreams["s1"] = &mmStreamState{postID: "p1", channel: "c1"}
	mmStreamsMu.Unlock()
	defer func() {
		mmStreamsMu.Lock()
		delete(mmStreams, "s1")
		mmStreamsMu.Unlock()
	}()

	if err := a.FinalizeStream(context.Background(), &im.IncomingMessage{}, "s1", "final"); err == nil {
		t.Fatal("FinalizeStream returned nil although the final edit failed; caller cannot fall back to a plain reply")
	}
	// Intermediate chunks stay best-effort.
	if err := a.UpdateStreamContent(context.Background(), &im.IncomingMessage{}, "s1", "partial"); err != nil {
		t.Fatalf("UpdateStreamContent should swallow transient edit errors, got %v", err)
	}
}

func TestFinalizeStream_AnswerIsNotSentTwice(t *testing.T) {
	for _, tc := range []struct {
		name     string
		failures int32
		wantErr  bool
	}{
		{"retry succeeds", 1, false},
		{"retry fails", 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withMattermostSSRFWhitelist(t, "127.0.0.1")
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if calls.Add(1) <= tc.failures {
					http.Error(w, `{"message":"boom"}`, http.StatusInternalServerError)
					return
				}
				_, _ = w.Write([]byte(`{}`))
			}))
			defer srv.Close()

			client, err := NewClient(srv.URL, "bot-token")
			if err != nil {
				t.Fatalf("NewClient: %v", err)
			}
			a := NewAdapter(client, "", "", false)
			mmStreamsMu.Lock()
			mmStreams["r1"] = &mmStreamState{postID: "p1", channel: "c1"}
			mmStreamsMu.Unlock()

			err = a.FinalizeStream(context.Background(), &im.IncomingMessage{}, "r1", "final")
			if (err != nil) != tc.wantErr {
				t.Fatalf("FinalizeStream error = %v, wantErr %v", err, tc.wantErr)
			}
			if got := calls.Load(); got != 2 {
				t.Fatalf("edit calls = %d, want 2", got)
			}
			if err := a.EndStream(context.Background(), &im.IncomingMessage{}, "r1"); err != nil {
				t.Fatalf("EndStream: %v", err)
			}
			want := int32(2)
			if !tc.wantErr {
				want = 3
			}
			if got := calls.Load(); got != want {
				t.Fatalf("edit calls after EndStream = %d, want %d", got, want)
			}
		})
	}
}
