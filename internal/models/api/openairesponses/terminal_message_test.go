package openairesponses

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestChatStreamTerminalMessages(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")
	const text = `{"type":"message","id":"msg_1","content":[{"type":"output_text","text":"Paris"}]}`
	const refusal = `{"type":"message","id":"msg_2","content":[{"type":"refusal","refusal":"No."}]}`
	const delta = `{"type":"response.output_text.delta","item_id":"msg_1","output_index":0,"delta":"Paris"}`
	for _, tc := range []struct {
		name, status, output, want, finish string
		events                             []string
	}{
		{"terminal text", "completed", text, "Paris", "stop", nil},
		{"terminal refusal", "completed", refusal, "No.", "stop", nil},
		{"partial answer", "incomplete", text, "Paris", "length", nil},
		{"no duplicate", "completed", text, "Paris", "stop", []string{delta}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			terminal := `{"type":"response.` + tc.status + `","response":{"status":"` + tc.status +
				`","output":[` + tc.output + `]}}`
			body := sseBody(append(tc.events, terminal)...)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = w.Write([]byte(body))
			}))
			defer server.Close()

			ch, err := newTestClient(t, server, false).ChatStream(
				context.Background(), []api.Message{{Role: "user", Content: "hi"}}, nil,
			)
			require.NoError(t, err)
			var answer string
			var final types.StreamResponse
			for ev := range ch {
				require.NotEqual(t, types.ResponseTypeError, ev.ResponseType, ev.Content)
				if ev.ResponseType == types.ResponseTypeAnswer {
					answer += ev.Content
				}
				final = ev
			}
			require.True(t, final.Done)
			require.Equal(t, tc.finish, final.FinishReason)
			require.Equal(t, tc.want, answer)
		})
	}
}
