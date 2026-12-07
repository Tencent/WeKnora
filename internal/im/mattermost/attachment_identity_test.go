package mattermost

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAttachmentMustBelongToVerifiedPost(t *testing.T) {
	for _, tc := range []struct {
		name, post, user, channel, root, files string
		status                                 int
		ok                                     bool
	}{
		{"valid", "p", "u", "c", "", `["f"]`, 200, true},
		{"wrong sender", "p", "other", "c", "", `["f"]`, 200, false},
		{"wrong channel", "p", "u", "other", "", `["f"]`, 200, false},
		{"wrong thread", "p", "u", "c", "other", `["f"]`, 200, false},
		{"unrelated second file", "p", "u", "c", "", `["f","other"]`, 200, false},
		{"invalid path", "../p", "u", "c", "", `["f"]`, 200, false},
		{"post unavailable", "p", "u", "c", "", `["f"]`, 403, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/posts/p" {
					http.NotFound(w, r)
					return
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(`{"id":"p","user_id":"u","channel_id":"c","root_id":"r","file_ids":["f"]}`))
			}))
			defer server.Close()
			a := NewAdapter(&Client{baseURL: server.URL, httpClient: server.Client()}, "token", "bot", false)
			body, err := json.Marshal(outgoingPayload{
				Token: "token", PostID: tc.post, UserID: tc.user, ChannelID: tc.channel,
				RootID: tc.root, FileIDsRaw: json.RawMessage(tc.files),
			})
			require.NoError(t, err)
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
			ctx.Request.Header.Set("Content-Type", "application/json")
			require.NoError(t, a.VerifyCallback(ctx))
			msg, err := a.ParseCallback(ctx)
			if !tc.ok {
				require.Error(t, err)
				require.Nil(t, msg)
				return
			}
			require.NoError(t, err)
			require.Equal(t, "f", msg.FileKey)
			require.Equal(t, "r", msg.ThreadID)
		})
	}
}
