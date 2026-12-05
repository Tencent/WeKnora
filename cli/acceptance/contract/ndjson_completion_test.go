package contract_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sdk "github.com/Tencent/WeKnora/client"
	"github.com/stretchr/testify/require"
)

func TestNDJSONChatStreamCompletion(t *testing.T) {
	const (
		answer      = "data: {\"response_type\":\"answer\",\"content\":\"partial\",\"done\":true}\n\n"
		complete    = "data: {\"response_type\":\"complete\",\"done\":true}\n\n"
		title       = "data: {\"response_type\":\"session_title\",\"content\":\"Title\"}\n\n"
		stop        = "data: {\"response_type\":\"stop\",\"done\":true}\n\n"
		serverError = "data: {\"response_type\":\"error\",\"content\":\"failed\",\"done\":true}\n\n"
	)
	for _, command := range []struct {
		name string
		path string
		args []string
	}{
		{
			name: "chat",
			path: "/api/v1/knowledge-chat/sess_test",
			args: []string{"chat", "question", "--kb", "f28025e0-1a55-401b-a992-682bdece9251"},
		},
		{"ask", "/api/v1/agent-chat/sess_test", []string{"session", "ask", "question", "--agent", "agent_test"}},
	} {
		for _, scenario := range []struct {
			name      string
			wire      string
			exitCode  int
			errorType string
			events    []string
		}{
			{"empty", "", 1, "local.sse_stream_aborted", []string{"init"}},
			{"answer then EOF", answer, 1, "local.sse_stream_aborted", []string{"init", "answer"}},
			{
				name:   "complete then title",
				wire:   answer + complete + title,
				events: []string{"init", "answer", "complete", "session_title"},
			},
			{"explicit stop", answer + stop, 0, "", []string{"init", "answer", "stop"}},
			{"server error", answer + serverError, 7, "server.error", []string{"init", "answer", "error"}},
		} {
			t.Run(command.name+"/"+scenario.name, func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method != http.MethodPost || r.URL.Path != command.path {
						http.NotFound(w, r)
						return
					}
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = w.Write([]byte(scenario.wire))
				}))
				defer server.Close()

				factory := newTestFactory(t, server, sdk.NewClient(server.URL))
				args := append(command.args, "--session", "sess_test", "--format", "ndjson")
				stdout, stderr, exitCode := runCmd(t, factory, args...)
				require.Equal(t, scenario.exitCode, exitCode, "stdout: %s\nstderr: %s", stdout, stderr)
				if scenario.errorType == "" {
					require.Empty(t, stderr)
				} else {
					require.Contains(t, stderr, scenario.errorType)
				}

				lines := strings.Split(strings.TrimSpace(stdout), "\n")
				require.Len(t, lines, len(scenario.events))
				for i, line := range lines {
					var event struct {
						Type         string `json:"type"`
						ResponseType string `json:"response_type"`
						Content      string `json:"content"`
					}
					require.NoError(t, json.Unmarshal([]byte(line), &event))
					if i == 0 {
						require.Equal(t, scenario.events[i], event.Type)
						continue
					}
					require.Equal(t, scenario.events[i], event.ResponseType)
					if event.ResponseType == "answer" {
						require.Equal(t, "partial", event.Content)
					}
				}
			})
		}
	}
}
