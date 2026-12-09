package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCreateSessionWithApprovedProjectDirectory(t *testing.T) {
	for _, dir := range []string{"/Users/dev/My Project", ""} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			got, present := body["project_dir"]
			if got != dir || present != (dir != "") {
				t.Errorf("project_dir = %q, present = %t, want %q", got, present, dir)
			}
			response := map[string]any{
				"success": true,
				"data":    map[string]string{"id": "s", "host_workspace_dir": got},
			}
			if err := json.NewEncoder(w).Encode(response); err != nil {
				t.Error(err)
			}
		}))
		session, err := NewClient(srv.URL).CreateSession(context.Background(), &CreateSessionRequest{ProjectDir: dir})
		srv.Close()
		if err != nil {
			t.Fatal(err)
		}
		if session.HostWorkspaceDir != dir {
			t.Errorf("host workspace = %q, want %q", session.HostWorkspaceDir, dir)
		}
	}
}
