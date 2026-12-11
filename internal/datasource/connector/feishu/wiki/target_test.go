package wiki

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/datasource/connector/feishu/core"
	"github.com/Tencent/WeKnora/internal/types"
)

// targetWikiServer serves the per-target detail endpoints and counts any call to
// the space enumeration endpoint, so a test can prove nothing was listed.
type targetWikiServer struct {
	server    *httptest.Server
	listCalls atomic.Int64
	// requests records request paths in order for assertions about which reads
	// each resolution performed.
	requests []string
}

func newTargetWikiServer(
	t *testing.T, spaces map[string]core.WikiSpace, nodes map[string]core.WikiNode,
) *targetWikiServer {
	t.Helper()
	s := &targetWikiServer{}
	mux := http.NewServeMux()
	mux.HandleFunc("/open-apis/auth/v3/tenant_access_token/internal", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, core.TokenResponse{
			ApiResponse:       core.ApiResponse{Code: 0},
			TenantAccessToken: "fake-token",
			Expire:            7200,
		})
	})
	mux.HandleFunc("/open-apis/wiki/v2/spaces", func(w http.ResponseWriter, _ *http.Request) {
		s.listCalls.Add(1)
		writeJSON(w, core.WikiSpaceListResponse{ApiResponse: core.ApiResponse{Code: 0}})
	})
	mux.HandleFunc("/open-apis/wiki/v2/spaces/get_node", func(w http.ResponseWriter, r *http.Request) {
		s.requests = append(s.requests, r.URL.Path+"?token="+r.URL.Query().Get("token"))
		node, ok := nodes[r.URL.Query().Get("token")]
		if !ok {
			writeJSON(w, core.WikiNodeInfoResponse{ApiResponse: core.ApiResponse{Code: 1663, Msg: "not found"}})
			return
		}
		writeJSON(w, core.WikiNodeInfoResponse{
			ApiResponse: core.ApiResponse{Code: 0},
			Data:        core.WikiNodeInfoData{Node: node},
		})
	})
	mux.HandleFunc("/open-apis/wiki/v2/spaces/", func(w http.ResponseWriter, r *http.Request) {
		s.requests = append(s.requests, r.URL.Path)
		if strings.HasSuffix(r.URL.Path, "/nodes") {
			spaceID := strings.TrimSuffix(
				strings.TrimPrefix(r.URL.Path, "/open-apis/wiki/v2/spaces/"), "/nodes",
			)
			parent := r.URL.Query().Get("parent_node_token")
			items := []core.WikiNode{}
			for _, node := range nodes {
				if node.SpaceID == spaceID && node.ParentNodeID == parent {
					items = append(items, node)
				}
			}
			writeJSON(w, core.WikiNodeListResponse{
				ApiResponse: core.ApiResponse{Code: 0},
				Data:        core.WikiNodeListData{Items: items},
			})
			return
		}
		spaceID := strings.TrimPrefix(r.URL.Path, "/open-apis/wiki/v2/spaces/")
		if strings.Contains(spaceID, "/") {
			http.NotFound(w, r)
			return
		}
		space, ok := spaces[spaceID]
		if !ok {
			writeJSON(w, core.WikiSpaceInfoResponse{ApiResponse: core.ApiResponse{Code: 131006, Msg: "no permission"}})
			return
		}
		writeJSON(w, core.WikiSpaceInfoResponse{
			ApiResponse: core.ApiResponse{Code: 0},
			Data:        core.WikiSpaceInfoData{Space: space},
		})
	})
	s.server = httptest.NewServer(mux)
	t.Cleanup(s.server.Close)
	return s
}

func targetTestConfig(serverURL string, resourceIDs []string) *types.DataSourceConfig {
	return &types.DataSourceConfig{
		Type:        types.ConnectorTypeFeishu,
		ResourceIDs: resourceIDs,
		Credentials: map[string]interface{}{
			"app_id":     "cli_target_test",
			"app_secret": "target-secret",
			"base_url":   serverURL,
		},
	}
}

func TestResolveResourceTargetsRequiresSystemMode(t *testing.T) {
	conn := NewConnector(core.RegionFeishu)
	cfg := targetTestConfig("https://open.feishu.cn", nil)

	// Custom-app mode is unchanged and does not offer target resolution: it may
	// list its own spaces, so it must not silently serve this API.
	_, err := conn.ResolveResourceTargets(context.Background(), cfg, types.ResourceTargetRequest{Input: "spaceA"})
	if !errors.Is(err, datasource.ErrResourceTargetModeUnsupported) {
		t.Fatalf("expected ErrResourceTargetModeUnsupported, got %v", err)
	}

	larkConn := NewConnector(core.RegionLark)
	larkCfg := &types.DataSourceConfig{
		Type:     types.ConnectorTypeLark,
		Settings: map[string]interface{}{"credential_source": types.CredentialSourceSystem},
	}
	if _, err := larkConn.ResolveResourceTargets(
		context.Background(), larkCfg, types.ResourceTargetRequest{Input: "spaceA"},
	); err == nil {
		t.Fatal("lark must never serve system target resolution")
	}
}

func TestResolveResourceTargetsRejectsAmbiguousRequest(t *testing.T) {
	provider := &wikiTestSystemCredProvider{appID: "cli", secret: "s"}
	srv := newTargetWikiServer(t, nil, nil)
	region := core.Region{
		ConnectorType: types.ConnectorTypeFeishu,
		OpenBaseURL:   srv.server.URL,
		WebBaseURL:    core.RegionFeishu.WebBaseURL,
		Label:         "Feishu",
	}
	conn := NewConnectorWithCredentials(region, provider)
	cfg := testSystemWikiConfig(nil)

	for _, req := range []types.ResourceTargetRequest{
		{},
		{Input: "spaceA", ResourceIDs: []string{"spaceA"}},
	} {
		if _, err := conn.ResolveResourceTargets(context.Background(), cfg, req); !errors.Is(
			err, datasource.ErrResourceTargetQueryAmbiguous,
		) {
			t.Fatalf("request %+v: expected ambiguity error, got %v", req, err)
		}
	}
	if srv.listCalls.Load() != 0 {
		t.Fatal("an ambiguous request must not reach the provider")
	}
}

func TestResolveResourceTargetsByInput(t *testing.T) {
	provider := &wikiTestSystemCredProvider{appID: "cli", secret: "s"}
	srv := newTargetWikiServer(t,
		map[string]core.WikiSpace{
			"spaceA": {SpaceID: "spaceA", Name: "Team A Wiki", Description: "team a"},
		},
		map[string]core.WikiNode{
			"nodeX": {
				SpaceID: "spaceA", NodeToken: "nodeX", ObjToken: "objX",
				ObjType: "docx", Title: "Design Doc", HasChild: true, ObjEditTime: "1700000000",
			},
		},
	)
	region := core.Region{
		ConnectorType: types.ConnectorTypeFeishu,
		OpenBaseURL:   srv.server.URL,
		WebBaseURL:    core.RegionFeishu.WebBaseURL,
		Label:         "Feishu",
	}
	conn := NewConnectorWithCredentials(region, provider)
	cfg := testSystemWikiConfig(nil)

	tests := []struct {
		name       string
		input      string
		wantScope  string
		wantID     string
		wantName   string
		wantParent string
	}{
		{
			name:      "space settings URL",
			input:     "https://company.feishu.cn/wiki/settings/spaceA",
			wantScope: "space",
			wantID:    "spaceA",
			wantName:  "Team A Wiki",
		},
		{
			name:      "space settings URL with query",
			input:     "https://company.feishu.cn/wiki/settings/spaceA?from=im#top",
			wantScope: "space",
			wantID:    "spaceA",
			wantName:  "Team A Wiki",
		},
		{
			name:      "bare space id",
			input:     "spaceA",
			wantScope: "space",
			wantID:    "spaceA",
			wantName:  "Team A Wiki",
		},
		{
			name:       "node URL",
			input:      "https://company.feishu.cn/wiki/nodeX",
			wantScope:  "node",
			wantID:     "spaceA:nodeX",
			wantName:   "Design Doc",
			wantParent: "spaceA",
		},
		{
			name:       "bare node token",
			input:      "nodeX",
			wantScope:  "node",
			wantID:     "spaceA:nodeX",
			wantName:   "Design Doc",
			wantParent: "spaceA",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resolution, err := conn.ResolveResourceTargets(
				context.Background(), cfg, types.ResourceTargetRequest{Input: tt.input},
			)
			if err != nil {
				t.Fatalf("resolve: %v", err)
			}
			if len(resolution.Unresolved) != 0 {
				t.Fatalf("unexpected unresolved entries: %+v", resolution.Unresolved)
			}
			if len(resolution.Resources) != 1 {
				t.Fatalf("expected exactly one resource, got %+v", resolution.Resources)
			}
			got := resolution.Resources[0]
			if got.ExternalID != tt.wantID || got.ScopeType != tt.wantScope || got.Name != tt.wantName {
				t.Fatalf("unexpected resource: %+v", got)
			}
			if tt.wantParent != "" && got.ParentID != tt.wantParent {
				t.Fatalf("parent = %q, want %q", got.ParentID, tt.wantParent)
			}
			if tt.wantScope == "space" && !got.HasChildren {
				t.Fatal("a space target must be expandable")
			}
		})
	}

	if calls := srv.listCalls.Load(); calls != 0 {
		t.Fatalf("resolution must never enumerate spaces, got %d list calls", calls)
	}
}

func TestResolveResourceTargetsRejectsForeignInput(t *testing.T) {
	provider := &wikiTestSystemCredProvider{appID: "cli", secret: "s"}
	srv := newTargetWikiServer(t, nil, nil)
	region := core.Region{
		ConnectorType: types.ConnectorTypeFeishu,
		OpenBaseURL:   srv.server.URL,
		WebBaseURL:    core.RegionFeishu.WebBaseURL,
		Label:         "Feishu",
	}
	conn := NewConnectorWithCredentials(region, provider)
	cfg := testSystemWikiConfig(nil)

	tests := []struct {
		name  string
		input string
	}{
		{name: "non feishu domain", input: "https://example.com/wiki/spaceA"},
		{name: "lookalike domain", input: "https://feishu.cn.attacker.test/wiki/spaceA"},
		{name: "drive link", input: "https://company.feishu.cn/drive/folder/fld123"},
		{name: "garbage token", input: "not a token"},
		{name: "lark link in feishu system mode", input: "https://company.larksuite.com/wiki/settings/spaceA"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := conn.ResolveResourceTargets(
				context.Background(), cfg, types.ResourceTargetRequest{Input: tt.input},
			)
			if err == nil {
				t.Fatal("expected rejection")
			}
			if !errors.Is(err, datasource.ErrResourceTargetInvalid) {
				t.Fatalf("expected invalid-target error, got %v", err)
			}
			if datasource.ResourceTargetReason(err) != "invalid" {
				t.Fatalf("expected reason=invalid, got %q", datasource.ResourceTargetReason(err))
			}
		})
	}
	if len(srv.requests) != 0 {
		t.Fatalf("foreign input must be rejected before any provider call, got %v", srv.requests)
	}
}

func TestResolveResourceTargetsUnavailableTarget(t *testing.T) {
	provider := &wikiTestSystemCredProvider{appID: "cli", secret: "s"}
	srv := newTargetWikiServer(t, nil, nil)
	region := core.Region{
		ConnectorType: types.ConnectorTypeFeishu,
		OpenBaseURL:   srv.server.URL,
		WebBaseURL:    core.RegionFeishu.WebBaseURL,
		Label:         "Feishu",
	}
	conn := NewConnectorWithCredentials(region, provider)

	_, err := conn.ResolveResourceTargets(
		context.Background(), testSystemWikiConfig(nil),
		types.ResourceTargetRequest{Input: "https://company.feishu.cn/wiki/settings/spaceA"},
	)
	if err == nil {
		t.Fatal("expected unavailable error")
	}
	if !errors.Is(err, datasource.ErrResourceTargetUnavailable) {
		t.Fatalf("expected ErrResourceTargetUnavailable, got %v", err)
	}
	if reason := datasource.ResourceTargetReason(err); reason != "forbidden" {
		t.Fatalf("expected reason=forbidden, got %q", reason)
	}
	// The provider message names no other space, and neither may the error.
	if strings.Contains(err.Error(), "spaceB") {
		t.Fatalf("error leaked another space: %v", err)
	}
}

func TestResolveResourceTargetsRestoresSavedIDs(t *testing.T) {
	provider := &wikiTestSystemCredProvider{appID: "cli", secret: "s"}
	srv := newTargetWikiServer(t,
		map[string]core.WikiSpace{
			"spaceA": {SpaceID: "spaceA", Name: "Team A Wiki"},
		},
		map[string]core.WikiNode{
			"nodeX": {SpaceID: "spaceA", NodeToken: "nodeX", ObjToken: "objX", ObjType: "docx", Title: "Design"},
		},
	)
	region := core.Region{
		ConnectorType: types.ConnectorTypeFeishu,
		OpenBaseURL:   srv.server.URL,
		WebBaseURL:    core.RegionFeishu.WebBaseURL,
		Label:         "Feishu",
	}
	conn := NewConnectorWithCredentials(region, provider)

	resolution, err := conn.ResolveResourceTargets(
		context.Background(), testSystemWikiConfig(nil),
		types.ResourceTargetRequest{ResourceIDs: []string{
			"spaceA", "spaceA:nodeX", "spaceA:nodeX", "spaceGone", "spaceA:nodeGone",
		}},
	)
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if len(resolution.Resources) != 2 {
		t.Fatalf("expected 2 resolved resources, got %+v", resolution.Resources)
	}
	if resolution.Resources[0].ExternalID != "spaceA" || resolution.Resources[0].ScopeType != "space" {
		t.Fatalf("unexpected space resource: %+v", resolution.Resources[0])
	}
	if resolution.Resources[1].ExternalID != "spaceA:nodeX" || resolution.Resources[1].ScopeType != "node" {
		t.Fatalf("unexpected node resource: %+v", resolution.Resources[1])
	}
	if len(resolution.Unresolved) != 2 {
		t.Fatalf("expected 2 unresolved entries, got %+v", resolution.Unresolved)
	}
	for _, unresolved := range resolution.Unresolved {
		if unresolved.Reason == "" {
			t.Fatalf("unresolved entry must carry a reason: %+v", unresolved)
		}
	}
	// The saved IDs must survive so the caller can keep showing them.
	ids := []string{resolution.Unresolved[0].ResourceID, resolution.Unresolved[1].ResourceID}
	if !strings.Contains(strings.Join(ids, ","), "spaceGone") ||
		!strings.Contains(strings.Join(ids, ","), "spaceA:nodeGone") {
		t.Fatalf("original IDs were not preserved: %v", ids)
	}
	if srv.listCalls.Load() != 0 {
		t.Fatal("restore must never enumerate spaces")
	}
}

func TestResolveResourceTargetsRejectsOversizedBatch(t *testing.T) {
	provider := &wikiTestSystemCredProvider{appID: "cli", secret: "s"}
	conn := NewConnectorWithCredentials(core.RegionFeishu, provider)
	ids := make([]string, datasource.MaxResolveResourceTargets+1)
	for i := range ids {
		ids[i] = "space" + strings.Repeat("x", i%3)
	}
	_, err := conn.ResolveResourceTargets(
		context.Background(), testSystemWikiConfig(nil),
		types.ResourceTargetRequest{ResourceIDs: ids},
	)
	if !errors.Is(err, datasource.ErrResourceTargetInvalid) {
		t.Fatalf("expected invalid-target error for an oversized batch, got %v", err)
	}
}

func TestListResourcesSystemModeRefusesRootListing(t *testing.T) {
	provider := &wikiTestSystemCredProvider{appID: "cli", secret: "s"}
	srv := newTargetWikiServer(t,
		map[string]core.WikiSpace{"spaceA": {SpaceID: "spaceA", Name: "Team A Wiki"}},
		map[string]core.WikiNode{
			"nodeX": {SpaceID: "spaceA", NodeToken: "nodeX", ObjToken: "objX", ObjType: "docx", Title: "Design"},
		},
	)
	region := core.Region{
		ConnectorType: types.ConnectorTypeFeishu,
		OpenBaseURL:   srv.server.URL,
		WebBaseURL:    core.RegionFeishu.WebBaseURL,
		Label:         "Feishu",
	}
	conn := NewConnectorWithCredentials(region, provider)
	cfg := testSystemWikiConfig([]string{"spaceA"})

	if _, err := conn.ListResources(context.Background(), cfg, ""); !errors.Is(
		err, datasource.ErrWikiTargetRequired,
	) {
		t.Fatalf("expected ErrWikiTargetRequired, got %v", err)
	}
	if srv.listCalls.Load() != 0 {
		t.Fatal("a refused root listing must not reach the provider")
	}

	// Explicit child listing remains available: the user named the space.
	nodes, err := conn.ListResources(context.Background(), cfg, "spaceA")
	if err != nil {
		t.Fatalf("explicit child listing: %v", err)
	}
	if len(nodes) != 1 || nodes[0].ExternalID != "spaceA:nodeX" {
		t.Fatalf("unexpected children: %+v", nodes)
	}
}

// A child listing for a parent the source never named is an enumeration path:
// the platform app is tenant-wide, so accepting an arbitrary space_id would let
// a caller browse spaces the user did not select. The same rule applies to nodes
// outside a selected node's subtree, even within a selected space.
func TestListResourcesSystemModeRejectsUnselectedParent(t *testing.T) {
	provider := &wikiTestSystemCredProvider{appID: "cli", secret: "s"}
	srv := newTargetWikiServer(t,
		map[string]core.WikiSpace{
			"spaceA": {SpaceID: "spaceA", Name: "Team A Wiki"},
			"spaceB": {SpaceID: "spaceB", Name: "Team B Wiki"},
		},
		map[string]core.WikiNode{
			"nodeX":  {SpaceID: "spaceA", NodeToken: "nodeX", ObjToken: "objX", ObjType: "docx", Title: "Design"},
			"nodeX1": {SpaceID: "spaceA", NodeToken: "nodeX1", ParentNodeID: "nodeX", ObjToken: "objX1"},
			"nodeY":  {SpaceID: "spaceA", NodeToken: "nodeY", ObjToken: "objY", ObjType: "docx", Title: "Other"},
		},
	)
	region := core.Region{
		ConnectorType: types.ConnectorTypeFeishu,
		OpenBaseURL:   srv.server.URL,
		WebBaseURL:    core.RegionFeishu.WebBaseURL,
		Label:         "Feishu",
	}
	conn := NewConnectorWithCredentials(region, provider)

	spaceCfg := testSystemWikiConfig([]string{"spaceA"})
	if _, err := conn.ListResources(context.Background(), spaceCfg, "spaceB"); !errors.Is(
		err, datasource.ErrWikiTargetNotSelected,
	) {
		t.Fatalf("expected ErrWikiTargetNotSelected for an unselected space, got %v", err)
	}

	// A saved resource_ids list naming no target must not fall through to a
	// listing either.
	if _, err := conn.ListResources(
		context.Background(), testSystemWikiConfig(nil), "spaceA",
	); !errors.Is(err, datasource.ErrWikiTargetNotSelected) {
		t.Fatalf("expected ErrWikiTargetNotSelected for an empty selection, got %v", err)
	}

	// A node target covers its own subtree, and only that subtree.
	nodeCfg := testSystemWikiConfig([]string{"spaceA:nodeX"})
	children, err := conn.ListResources(context.Background(), nodeCfg, "spaceA:nodeX")
	if err != nil {
		t.Fatalf("selected node subtree must be listable: %v", err)
	}
	if len(children) != 1 || children[0].ExternalID != "spaceA:nodeX1" {
		t.Fatalf("unexpected subtree children: %+v", children)
	}
	if _, err := conn.ListResources(context.Background(), nodeCfg, "spaceA:nodeY"); !errors.Is(
		err, datasource.ErrWikiTargetNotSelected,
	) {
		t.Fatalf("expected ErrWikiTargetNotSelected for a sibling node, got %v", err)
	}
}

// ResolveResourceTargets stays open: the user may name any target the platform
// application can read. Only the unnamed-root enumeration is refused.
func TestResolveResourceTargetsAcceptsAnyReadableTarget(t *testing.T) {
	provider := &wikiTestSystemCredProvider{appID: "cli", secret: "s"}
	srv := newTargetWikiServer(t,
		map[string]core.WikiSpace{
			"spaceA": {SpaceID: "spaceA", Name: "Team A Wiki"},
			"spaceB": {SpaceID: "spaceB", Name: "Team B Wiki"},
		},
		nil,
	)
	region := core.Region{
		ConnectorType: types.ConnectorTypeFeishu,
		OpenBaseURL:   srv.server.URL,
		WebBaseURL:    core.RegionFeishu.WebBaseURL,
		Label:         "Feishu",
	}
	conn := NewConnectorWithCredentials(region, provider)

	// The source currently names spaceA; naming spaceB still resolves, because
	// the user explicitly asked for it rather than enumerating.
	resolution, err := conn.ResolveResourceTargets(
		context.Background(), testSystemWikiConfig([]string{"spaceA"}),
		types.ResourceTargetRequest{Input: "https://company.feishu.cn/wiki/settings/spaceB"},
	)
	if err != nil {
		t.Fatalf("resolve an explicitly named target: %v", err)
	}
	if len(resolution.Resources) != 1 || resolution.Resources[0].ExternalID != "spaceB" {
		t.Fatalf("unexpected resolution: %+v", resolution.Resources)
	}
	if srv.listCalls.Load() != 0 {
		t.Fatal("resolution must never enumerate spaces")
	}
}

// GetWikiSpace must not adopt a response that fails to confirm the asked-for
// identity: a provider answering with another (or no) space_id is an upstream
// fault, not a valid resolution.
func TestGetWikiSpaceRejectsUnconfirmedIdentity(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "empty space id", body: `{"code":0,"data":{"space":{"name":"Someone"}}}`},
		{name: "different space id", body: `{"code":0,"data":{"space":{"space_id":"spaceB","name":"Other"}}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/tenant_access_token/internal") {
					writeJSON(w, core.TokenResponse{
						ApiResponse: core.ApiResponse{Code: 0}, TenantAccessToken: "t", Expire: 7200,
					})
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()

			client := core.NewClient(&core.Config{AppID: "a", AppSecret: "s", BaseURL: srv.URL})
			_, err := client.GetWikiSpace(context.Background(), "spaceA")
			if err == nil {
				t.Fatal("expected an unconfirmed-identity error")
			}
			if !errors.Is(err, core.ErrWikiIdentityUnconfirmed) {
				t.Fatalf("expected ErrWikiIdentityUnconfirmed, got %v", err)
			}
		})
	}
}

func TestListResourcesCustomModeKeepsRootListing(t *testing.T) {
	nodes := []core.WikiNode{
		{NodeToken: "nt1", ObjToken: "obj1", ObjType: "docx", Title: "Doc 1", ObjEditTime: "100"},
	}
	server, cfg := fakeFeishu(nodes)
	defer server.Close()

	conn := NewConnector(core.RegionFeishu)
	resources, err := conn.ListResources(context.Background(), makeConfig(cfg, nil), "")
	if err != nil {
		t.Fatalf("custom mode root listing must keep working: %v", err)
	}
	if len(resources) != 1 || resources[0].ExternalID != "space1" {
		t.Fatalf("unexpected resources: %+v", resources)
	}
}

// TestResolveResourceTargetsJSONShape pins the wire contract: only the named
// target is returned, and no credential material is present.
func TestResolveResourceTargetsJSONShape(t *testing.T) {
	provider := &wikiTestSystemCredProvider{appID: "cli", secret: "top-secret"}
	srv := newTargetWikiServer(t,
		map[string]core.WikiSpace{"spaceA": {SpaceID: "spaceA", Name: "Team A Wiki"}},
		nil,
	)
	region := core.Region{
		ConnectorType: types.ConnectorTypeFeishu,
		OpenBaseURL:   srv.server.URL,
		WebBaseURL:    core.RegionFeishu.WebBaseURL,
		Label:         "Feishu",
	}
	conn := NewConnectorWithCredentials(region, provider)
	resolution, err := conn.ResolveResourceTargets(
		context.Background(), testSystemWikiConfig(nil),
		types.ResourceTargetRequest{Input: "spaceA"},
	)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	raw, err := json.Marshal(resolution)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	body := string(raw)
	for _, forbidden := range []string{"top-secret", "cli_target_test", "app_secret", "app_id"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("response contains %q: %s", forbidden, body)
		}
	}
	if !strings.Contains(body, `"scope_type":"space"`) {
		t.Fatalf("response must carry scope_type: %s", body)
	}
}
