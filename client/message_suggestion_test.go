package client

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFailedMessageSuggestionsRetainErrorCode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/sessions/s/messages/m/suggestions" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		response := `{"success":true,"data":{"id":"set-1","status":"failed",` +
			`"error_code":"model_error","questions":[]}}`
		if _, err := fmt.Fprint(w, response); err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()
	c := NewClient(srv.URL)
	for _, method := range []string{http.MethodPost, http.MethodGet} {
		var set *MessageSuggestionSet
		var err error
		if method == http.MethodPost {
			set, err = c.EnsureMessageSuggestions(context.Background(), "s", "m", false)
		} else {
			set, err = c.GetMessageSuggestions(context.Background(), "s", "m")
		}
		if err != nil {
			t.Fatal(err)
		}
		if set.Status != "failed" || set.ErrorCode != "model_error" {
			t.Errorf("%s returned %+v", method, set)
		}
	}
}
