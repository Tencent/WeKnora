package mattermost

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// An outgoing webhook fired by a trigger word sends the post whole, trigger
// included. Mattermost keeps a post that starts with "/" for its own slash
// commands, so behind the trigger word is the only place a user can type
// "/stop" or "/clear" for the bot.
func TestParseCallback_DropsTheTriggerWord(t *testing.T) {
	tests := []struct {
		name    string
		text    string
		trigger string
		want    string
	}{
		{"command behind the trigger", "@weknora /stop", "@weknora", "/stop"},
		{"question behind the trigger", "#ask  报销流程是什么？", "#ask", "报销流程是什么？"},
		{"line break after the trigger", "@weknora\n/search 报销", "@weknora", "/search 报销"},
		{"trigger differs in case", "@WeKnora /clear", "@weknora", "/clear"},
		{"no trigger word configured", "@weknora /stop", "", "@weknora /stop"},
		{"starts-with trigger is part of the first word", "!help me with this", "!", "!help me with this"},
		{"trigger word alone", "@weknora", "@weknora", "@weknora"},
		{"trigger later in the post", "ask @weknora now", "@weknora", "ask @weknora now"},
	}

	adapter := NewAdapter(nil, "tok", "", true)
	parse := func(t *testing.T, contentType, body string) string {
		t.Helper()
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		c.Request.Header.Set("Content-Type", contentType)
		msg, err := adapter.ParseCallback(c)
		if err != nil || msg == nil {
			t.Fatalf("ParseCallback = %v, %v", msg, err)
		}
		return msg.Content
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			form := url.Values{
				"token": {"tok"}, "user_id": {"u1"}, "channel_id": {"ch1"}, "post_id": {"p1"},
				"text": {tt.text}, "trigger_word": {tt.trigger},
			}
			if got := parse(t, "application/x-www-form-urlencoded", form.Encode()); got != tt.want {
				t.Errorf("form Content = %q, want %q", got, tt.want)
			}

			payload, err := json.Marshal(map[string]string{
				"token": "tok", "user_id": "u1", "channel_id": "ch1", "post_id": "p1",
				"text": tt.text, "trigger_word": tt.trigger,
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := parse(t, "application/json", string(payload)); got != tt.want {
				t.Errorf("JSON Content = %q, want %q", got, tt.want)
			}
		})
	}
}
