package core

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestParseWikiTarget(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    WikiTarget
		wantErr bool
	}{
		{
			name:  "space settings link",
			input: "https://company.feishu.cn/wiki/settings/6872045388593143841",
			want:  WikiTarget{Kind: WikiTargetSpace, Token: "6872045388593143841", Cloud: WikiCloudFeishu},
		},
		{
			name:  "space settings link with query and fragment",
			input: "https://company.feishu.cn/wiki/settings/spaceA?from=share&click_context=xyz#section",
			want:  WikiTarget{Kind: WikiTargetSpace, Token: "spaceA", Cloud: WikiCloudFeishu},
		},
		{
			name:  "space alternative path",
			input: "https://company.feishu.cn/wiki/space/spaceA",
			want:  WikiTarget{Kind: WikiTargetSpace, Token: "spaceA", Cloud: WikiCloudFeishu},
		},
		{
			name:  "node link",
			input: "https://company.feishu.cn/wiki/wikcnABCdef123",
			want:  WikiTarget{Kind: WikiTargetAuto, Token: "wikcnABCdef123", Cloud: WikiCloudFeishu},
		},
		{
			name:  "node link with query",
			input: "https://company.feishu.cn/wiki/wikcnABCdef123?sheet=abc123",
			want:  WikiTarget{Kind: WikiTargetAuto, Token: "wikcnABCdef123", Cloud: WikiCloudFeishu},
		},
		{
			name:  "bare space id",
			input: " 6872045388593143841 ",
			want:  WikiTarget{Kind: WikiTargetAuto, Token: "6872045388593143841"},
		},
		{
			name:  "bare node token",
			input: "wikcnABCdef123",
			want:  WikiTarget{Kind: WikiTargetAuto, Token: "wikcnABCdef123"},
		},
		{
			// A plain /wiki/{token} link does not say whether the token is a space
			// or a node, so it is resolved by lookup instead of guessed.
			name:  "lark node link keeps cloud",
			input: "https://company.larksuite.com/wiki/spaceA",
			want:  WikiTarget{Kind: WikiTargetAuto, Token: "spaceA", Cloud: WikiCloudLark},
		},
		{name: "empty", input: "   ", wantErr: true},
		{name: "non feishu host", input: "https://evil.example.com/wiki/wikcnABC", wantErr: true},
		{name: "host suffix spoof", input: "https://feishu.cn.evil.com/wiki/wikcnABC", wantErr: true},
		{name: "http scheme", input: "http://company.feishu.cn/wiki/wikcnABC", wantErr: true},
		{name: "non wiki path", input: "https://company.feishu.cn/drive/folder/abc", wantErr: true},
		{name: "too many path segments", input: "https://company.feishu.cn/wiki/settings/spaceA/extra", wantErr: true},
		{name: "invalid token characters", input: "https://company.feishu.cn/wiki/wikcn%20ABC", wantErr: true},
		{name: "settings without token", input: "https://company.feishu.cn/wiki/settings", wantErr: true},
		{name: "bare token with slash", input: "spaceA/nodeB", wantErr: true},
		{name: "port rejected", input: "https://company.feishu.cn:8443/wiki/wikcnABC", wantErr: true},
		{name: "userinfo rejected", input: "https://user@company.feishu.cn/wiki/wikcnABC", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseWikiTarget(tt.input)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %+v", got)
				}
				if !IsInvalidWikiTarget(err) {
					t.Fatalf("expected invalid-target sentinel, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

// newWikiTargetServer emulates the per-target detail endpoints and fails the
// test if the connector ever calls the space enumeration endpoint.
func newWikiTargetServer(
	t *testing.T, spaces map[string]WikiSpace, nodes map[string]WikiNode,
) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var listCalls atomic.Int64
	mux := http.NewServeMux()
	mux.HandleFunc("/open-apis/auth/v3/tenant_access_token/internal", func(w http.ResponseWriter, _ *http.Request) {
		writeTestJSON(w, TokenResponse{
			ApiResponse:       ApiResponse{Code: 0},
			TenantAccessToken: "fake-token",
			Expire:            7200,
		})
	})
	mux.HandleFunc("/open-apis/wiki/v2/spaces", func(w http.ResponseWriter, _ *http.Request) {
		listCalls.Add(1)
		writeTestJSON(w, WikiSpaceListResponse{ApiResponse: ApiResponse{Code: 0}})
	})
	mux.HandleFunc("/open-apis/wiki/v2/spaces/get_node", func(w http.ResponseWriter, r *http.Request) {
		node, ok := nodes[r.URL.Query().Get("token")]
		if !ok {
			writeTestJSON(w, WikiNodeInfoResponse{ApiResponse: ApiResponse{Code: 1663, Msg: "not found"}})
			return
		}
		writeTestJSON(w, WikiNodeInfoResponse{
			ApiResponse: ApiResponse{Code: 0},
			Data:        WikiNodeInfoData{Node: node},
		})
	})
	mux.HandleFunc("/open-apis/wiki/v2/spaces/", func(w http.ResponseWriter, r *http.Request) {
		rest := strings.TrimPrefix(r.URL.Path, "/open-apis/wiki/v2/spaces/")
		if strings.Contains(rest, "/") {
			http.NotFound(w, r)
			return
		}
		space, ok := spaces[rest]
		if !ok {
			writeTestJSON(w, WikiSpaceInfoResponse{ApiResponse: ApiResponse{Code: 131006, Msg: "no permission"}})
			return
		}
		writeTestJSON(w, WikiSpaceInfoResponse{
			ApiResponse: ApiResponse{Code: 0},
			Data:        WikiSpaceInfoData{Space: space},
		})
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts, &listCalls
}

func writeTestJSON(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func TestResolveWikiTargetNeverEnumeratesSpaces(t *testing.T) {
	spaces := map[string]WikiSpace{"spaceA": {SpaceID: "spaceA", Name: "Team A Wiki"}}
	nodes := map[string]WikiNode{
		"nodeX": {SpaceID: "spaceA", NodeToken: "nodeX", ObjToken: "objX", ObjType: "docx", Title: "Design"},
	}
	ts, listCalls := newWikiTargetServer(t, spaces, nodes)
	client := NewClient(&Config{AppID: "a", AppSecret: "s", BaseURL: ts.URL})

	t.Run("space target", func(t *testing.T) {
		got, err := client.ResolveWikiTarget(context.Background(), WikiTarget{Kind: WikiTargetSpace, Token: "spaceA"})
		if err != nil {
			t.Fatalf("resolve: %v", err)
		}
		if got.Kind != WikiTargetSpace || got.Space.Name != "Team A Wiki" {
			t.Fatalf("unexpected resolution: %+v", got)
		}
	})

	t.Run("node target carries the real space id", func(t *testing.T) {
		got, err := client.ResolveWikiTarget(context.Background(), WikiTarget{Kind: WikiTargetNode, Token: "nodeX"})
		if err != nil {
			t.Fatalf("resolve: %v", err)
		}
		if got.Kind != WikiTargetNode || got.Node.SpaceID != "spaceA" || got.Node.NodeToken != "nodeX" {
			t.Fatalf("unexpected resolution: %+v", got)
		}
	})

	t.Run("auto target prefers node", func(t *testing.T) {
		got, err := client.ResolveWikiTarget(context.Background(), WikiTarget{Kind: WikiTargetAuto, Token: "nodeX"})
		if err != nil {
			t.Fatalf("resolve: %v", err)
		}
		if got.Kind != WikiTargetNode {
			t.Fatalf("expected node, got %+v", got)
		}
	})

	t.Run("auto target falls back to space", func(t *testing.T) {
		got, err := client.ResolveWikiTarget(context.Background(), WikiTarget{Kind: WikiTargetAuto, Token: "spaceA"})
		if err != nil {
			t.Fatalf("resolve: %v", err)
		}
		if got.Kind != WikiTargetSpace {
			t.Fatalf("expected space, got %+v", got)
		}
	})

	if calls := listCalls.Load(); calls != 0 {
		t.Fatalf("ListWikiSpaces must never be called during target resolution, got %d calls", calls)
	}
}

func TestResolveWikiTargetUnavailable(t *testing.T) {
	ts, _ := newWikiTargetServer(t, nil, nil)
	client := NewClient(&Config{AppID: "a", AppSecret: "s", BaseURL: ts.URL})
	_, err := client.ResolveWikiTarget(context.Background(), WikiTarget{Kind: WikiTargetSpace, Token: "missing"})
	if err == nil {
		t.Fatal("expected an error for a space the app cannot read")
	}
}
