package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestSessionKindCreateAndList(t *testing.T) {
	for _, kind := range []string{"", "assistant"} {
		t.Run(kind, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/v1/sessions" {
					t.Errorf("unexpected path: %s", r.URL.Path)
				}
				w.Header().Set("Content-Type", "application/json")
				switch r.Method {
				case http.MethodPost:
					var request CreateSessionRequest
					if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
						t.Error(err)
					}
					if request.Kind != kind {
						t.Errorf("kind = %q, want %q", request.Kind, kind)
					}
					if err := json.NewEncoder(w).Encode(SessionResponse{
						Success: true, Data: Session{ID: "s", Kind: kind},
					}); err != nil {
						t.Error(err)
					}
				case http.MethodGet:
					if got := r.URL.Query().Get("kind"); got != kind {
						t.Errorf("kind = %q, want %q", got, kind)
					}
					if r.URL.Query().Get("page") != "2" || r.URL.Query().Get("page_size") != "20" {
						t.Error("missing pagination")
					}
					if err := json.NewEncoder(w).Encode(SessionListResponse{
						Success: true, Data: []Session{{ID: "s", Kind: kind}}, Total: 1,
					}); err != nil {
						t.Error(err)
					}
				default:
					t.Errorf("unexpected method: %s", r.Method)
				}
			}))
			defer server.Close()
			c := NewClient(server.URL)
			session, err := c.CreateSession(context.Background(), &CreateSessionRequest{Kind: kind})
			if err != nil {
				t.Fatal(err)
			}
			if session.Kind != kind {
				t.Errorf("created kind = %q, want %q", session.Kind, kind)
			}
			var opts []SessionListOptions
			if kind != "" {
				opts = append(opts, SessionListOptions{Kind: kind})
			}
			sessions, total, err := c.GetSessionsByTenant(context.Background(), 2, 20, opts...)
			if err != nil {
				t.Fatal(err)
			}
			if total != 1 || len(sessions) != 1 || sessions[0].Kind != kind {
				t.Errorf("unexpected sessions: %+v, total %d", sessions, total)
			}
		})
	}
}

func TestMessageListResponsePreservesCursorMetadata(t *testing.T) {
	for _, tc := range []struct {
		name, field string
	}{
		{"next page", `,"next_cursor":"opaque-next"`},
		{"end of history", `,"next_cursor":""`},
		{"legacy server", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"success":true,"data":[]` + tc.field + `}`
			var response MessageListResponse
			if err := json.Unmarshal([]byte(body), &response); err != nil {
				t.Fatal(err)
			}
			encoded, err := json.Marshal(response)
			if err != nil {
				t.Fatal(err)
			}
			var got, want map[string]json.RawMessage
			if err := json.Unmarshal(encoded, &got); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(body), &want); err != nil {
				t.Fatal(err)
			}
			if string(got["next_cursor"]) != string(want["next_cursor"]) {
				t.Fatalf("cursor metadata = %s, want %s", got["next_cursor"], want["next_cursor"])
			}
		})
	}
}

func TestLoadMessagesPageWire(t *testing.T) {
	before := time.Date(2026, 12, 2, 12, 34, 56, 123456789, time.FixedZone("fixture", 8*3600))
	zero := time.Time{}
	for _, tc := range []struct {
		name       string
		page       MessagePageOptions
		body       string
		wantBefore string
		wantError  bool
	}{
		{
			"cursor",
			MessagePageOptions{Limit: 20, Cursor: "opaque+/=?&"},
			`{"success":true,"data":[{"id":"m1"}],"next_cursor":"next"}`,
			"", false,
		},
		{
			"time filter",
			MessagePageOptions{Limit: 20, BeforeTime: &before},
			`{"success":true,"data":[],"next_cursor":"from-filter"}`,
			before.Format(time.RFC3339Nano), false,
		},
		{
			"zero time filter",
			MessagePageOptions{Limit: 20, BeforeTime: &zero},
			`{"success":true,"data":[],"next_cursor":""}`,
			zero.Format(time.RFC3339Nano), false,
		},
		{
			"cursor EOF",
			MessagePageOptions{Limit: 20, Cursor: "position"},
			`{"success":true,"data":[],"next_cursor":""}`,
			"", false,
		},
		{"legacy first page", MessagePageOptions{Limit: 20}, `{"success":true,"data":[]}`, "", false},
		{
			"cursor metadata missing",
			MessagePageOptions{Limit: 20, Cursor: "position"},
			`{"success":true,"data":[]}`,
			"", true,
		},
		{
			"cursor metadata null",
			MessagePageOptions{Limit: 20, Cursor: "position"},
			`{"success":true,"data":[],"next_cursor":null}`,
			"", true,
		},
		{
			"malformed cursor metadata",
			MessagePageOptions{Limit: 20},
			`{"success":true,"data":[],"next_cursor":42}`,
			"", true,
		},
		{"conflicting positions", MessagePageOptions{Limit: 20, Cursor: "position", BeforeTime: &before}, "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requested atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requested.Store(true)
				if r.Method != http.MethodGet || r.URL.Path != "/api/v1/messages/s1/load" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				}
				q := r.URL.Query()
				if q.Get("limit") != "20" || q.Get("cursor") != tc.page.Cursor ||
					q.Get("before_time") != tc.wantBefore || q.Get("resource_urls") != "public" {
					t.Errorf("unexpected query: %v", q)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			page, err := NewClient(server.URL).LoadMessagesPage(context.Background(), "s1", tc.page,
				ResourceURLOptions{ResourceURLs: ResourceURLModePublic})
			if (err != nil) != tc.wantError {
				t.Fatalf("LoadMessagesPage() error = %v, wantError %t", err, tc.wantError)
			}
			if err != nil {
				if page != nil {
					t.Fatal("error must not return a partial page")
				}
			} else {
				var expected MessageListResponse
				if err := json.Unmarshal([]byte(tc.body), &expected); err != nil {
					t.Fatal(err)
				}
				if (page.NextCursor == nil) != (expected.NextCursor == nil) ||
					(page.NextCursor != nil && *page.NextCursor != *expected.NextCursor) {
					t.Fatalf("cursor = %v, want %v", page.NextCursor, expected.NextCursor)
				}
			}
			if requested.Load() != (tc.body != "") {
				t.Fatalf("requested = %t, want %t", requested.Load(), tc.body != "")
			}
		})
	}
}

func TestLegacyLoadMessagesRetainsTimeAndResourceOptions(t *testing.T) {
	before := time.Date(2026, 12, 2, 12, 34, 56, 123456789, time.FixedZone("fixture", 8*3600))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("limit") != "7" || q.Get("before_time") != before.Format(time.RFC3339Nano) ||
			q.Get("resource_urls") != "public" || q.Has("cursor") {
			t.Errorf("legacy query changed: %v", q)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"data":[{"id":"legacy"}]}`))
	}))
	defer server.Close()
	messages, err := NewClient(server.URL).LoadMessages(context.Background(), "s1", 7, &before,
		ResourceURLOptions{ResourceURLs: ResourceURLModePublic})
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 1 || messages[0].ID != "legacy" {
		t.Fatalf("legacy messages changed: %v", messages)
	}
}
