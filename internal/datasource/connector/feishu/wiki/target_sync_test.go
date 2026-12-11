package wiki

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/datasource/connector/feishu/core"
)

// multiTargetServer serves two wiki spaces, each with a top-level node and a
// nested child under it. It records which spaces had their node list read, so a
// test can prove a node-level selection only traverses what it selects.
func newMultiTargetServer(t *testing.T) *multiTargetServer {
	t.Helper()
	s := &multiTargetServer{listRead: map[string]int{}}
	nodesBySpace := map[string][]core.WikiNode{
		// Space 1: root node A (has a child A1).
		"space1": {
			{
				NodeToken: "nodeA", ObjToken: "objA", ObjType: "docx",
				Title: "Doc A", ObjEditTime: "100", HasChild: true,
			},
			{
				NodeToken: "nodeA1", ParentNodeID: "nodeA", ObjToken: "objA1",
				ObjType: "docx", Title: "Doc A1", ObjEditTime: "110",
			},
		},
		// Space 2: a single root node B.
		"space2": {
			{NodeToken: "nodeB", ObjToken: "objB", ObjType: "docx", Title: "Doc B", ObjEditTime: "200"},
		},
	}
	nodeByToken := map[string]core.WikiNode{}
	for spaceID, nodes := range nodesBySpace {
		for _, node := range nodes {
			node.SpaceID = spaceID
			nodeByToken[node.NodeToken] = node
		}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/open-apis/auth/v3/tenant_access_token/internal", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, core.TokenResponse{
			ApiResponse:       core.ApiResponse{Code: 0},
			TenantAccessToken: "fake-token",
			Expire:            7200,
		})
	})
	// A space root lists only top-level nodes; a child listing is scoped by
	// parent_node_token, exactly like the provider.
	serveNodes := func(spaceID string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			s.listRead[spaceID]++
			parent := r.URL.Query().Get("parent_node_token")
			items := []core.WikiNode{}
			for _, node := range nodesBySpace[spaceID] {
				if node.ParentNodeID == parent {
					items = append(items, node)
				}
			}
			writeJSON(w, core.WikiNodeListResponse{
				ApiResponse: core.ApiResponse{Code: 0},
				Data:        core.WikiNodeListData{Items: items},
			})
		}
	}
	mux.HandleFunc("/open-apis/wiki/v2/spaces/space1/nodes", serveNodes("space1"))
	mux.HandleFunc("/open-apis/wiki/v2/spaces/space2/nodes", serveNodes("space2"))
	// Node-level resource IDs ("space1:nodeA") are resolved through get_node.
	mux.HandleFunc("/open-apis/wiki/v2/spaces/get_node", func(w http.ResponseWriter, r *http.Request) {
		node, ok := nodeByToken[r.URL.Query().Get("token")]
		if !ok {
			writeJSON(w, core.WikiNodeInfoResponse{
				ApiResponse: core.ApiResponse{Code: 131005, Msg: "node not found"},
			})
			return
		}
		writeJSON(w, core.WikiNodeInfoResponse{
			ApiResponse: core.ApiResponse{Code: 0},
			Data:        core.WikiNodeInfoData{Node: node},
		})
	})
	// Document export: one ticket, immediately complete, so every docx node
	// streams through with content.
	mux.HandleFunc("/open-apis/drive/v1/export_tasks", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, core.ExportTaskCreateResponse{
			ApiResponse: core.ApiResponse{Code: 0},
			Data:        core.ExportTaskCreateData{Ticket: "ticket-target"},
		})
	})
	mux.HandleFunc("/open-apis/drive/v1/export_tasks/ticket-target", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, core.ExportTaskStatusResponse{
			ApiResponse: core.ApiResponse{Code: 0},
			Data: core.ExportTaskStatusData{Result: core.ExportTaskResult{
				FileToken: "ft-target", JobStatus: 0, FileName: "exported.docx",
			}},
		})
	})
	downloadPath := "/open-apis/drive/v1/export_tasks/file/ft-target/download"
	mux.HandleFunc(downloadPath, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte("fake-docx-content"))
	})

	s.server = httptest.NewServer(mux)
	s.cfg = &core.Config{AppID: "test-app-id", AppSecret: "test-app-secret", BaseURL: s.server.URL}
	t.Cleanup(s.server.Close)
	return s
}

type multiTargetServer struct {
	server   *httptest.Server
	cfg      *core.Config
	listRead map[string]int
}

// A data source may name several targets: a whole space, a node inside it and a
// node in another space. Sync must visit every space, and preserving the existing
// resource-ID format ("space_id" / "space_id:node_token") means overlapping roots
// keep a single logical identity per document.
func TestFetchStream_MultipleExplicitTargets(t *testing.T) {
	s := newMultiTargetServer(t)
	c := NewConnector(core.RegionFeishu)

	// Space-level target plus a node-level target under the same space: the node
	// is already covered by the space root, so it must not be exported twice.
	h := &recordingHandler{}
	_, err := c.FetchStream(
		context.Background(),
		makeConfig(s.cfg, []string{"space1", "space1:nodeA", "space2"}),
		nil,
		h,
	)
	if err != nil {
		t.Fatalf("FetchStream() error: %v", err)
	}

	seen := map[string]int{}
	for _, item := range h.emitted {
		seen[item.ExternalID]++
	}
	for _, id := range []string{"nodeA", "nodeA1", "nodeB"} {
		if seen[id] == 0 {
			t.Errorf("target %s was not synced; emitted %v", id, seen)
		}
		if seen[id] > 1 {
			t.Errorf("target %s was exported %d times; overlapping roots must dedupe", id, seen[id])
		}
	}
	if s.listRead["space1"] == 0 || s.listRead["space2"] == 0 {
		t.Errorf("expected both spaces to be traversed, got %v", s.listRead)
	}
}

// Overlapping targets must still record the document under every selected root,
// so a later root's deletion detection does not treat the document as missing.
func TestFetchStream_OverlappingTargetsKeepCursorForEveryRoot(t *testing.T) {
	s := newMultiTargetServer(t)
	c := NewConnector(core.RegionFeishu)

	h := &recordingHandler{}
	next, err := c.FetchStream(
		context.Background(),
		makeConfig(s.cfg, []string{"space1", "space1:nodeA"}),
		nil,
		h,
	)
	if err != nil {
		t.Fatalf("FetchStream() error: %v", err)
	}

	var fc core.FeishuCursor
	b, _ := json.Marshal(next.ConnectorCursor)
	_ = json.Unmarshal(b, &fc)
	for _, root := range []string{"space1", "space1:nodeA"} {
		if got := fc.SpaceNodeTimes[root]["nodeA"]; got != "100" {
			t.Errorf("cursor for root %q did not record nodeA (got %q)", root, got)
		}
	}
}

// The same multi-target source incrementally skips documents whose recorded edit
// time is unchanged, while still emitting newly changed ones.
func TestFetchStream_MultipleExplicitTargetsIncremental(t *testing.T) {
	s := newMultiTargetServer(t)
	c := NewConnector(core.RegionFeishu)

	cursor := makeStreamCursor(t, map[string]map[string]string{
		"space1": {"nodeA": "100", "nodeA1": "110"},
		"space2": {"nodeB": "150"}, // stale: nodeB is now 200
	})

	h := &recordingHandler{}
	next, err := c.FetchStream(
		context.Background(),
		makeConfig(s.cfg, []string{"space1", "space2"}),
		cursor,
		h,
	)
	if err != nil {
		t.Fatalf("FetchStream() error: %v", err)
	}

	ids := map[string]bool{}
	for _, item := range h.emitted {
		ids[item.ExternalID] = true
	}
	if ids["nodeA"] || ids["nodeA1"] {
		t.Errorf("unchanged documents were re-emitted: %v", ids)
	}
	if !ids["nodeB"] {
		t.Errorf("changed document nodeB was not emitted: %v", ids)
	}

	var fc core.FeishuCursor
	b, _ := json.Marshal(next.ConnectorCursor)
	_ = json.Unmarshal(b, &fc)
	if got := fc.SpaceNodeTimes["space2"]["nodeB"]; got != "200" {
		t.Errorf("cursor did not advance nodeB to 200, got %q", got)
	}
	if got := fc.SpaceNodeTimes["space1"]["nodeA"]; got != "100" {
		t.Errorf("cursor unexpectedly changed nodeA edit time, got %q", got)
	}
}

// A node-level target alone syncs only that node (and, because the engine
// descends into children, its descendants) — never a sibling space.
func TestFetchStream_NodeTargetScopesTraversal(t *testing.T) {
	s := newMultiTargetServer(t)
	c := NewConnector(core.RegionFeishu)

	h := &recordingHandler{}
	if _, err := c.FetchStream(
		context.Background(),
		makeConfig(s.cfg, []string{"space1:nodeA"}),
		nil,
		h,
	); err != nil {
		t.Fatalf("FetchStream() error: %v", err)
	}

	emitted := map[string]bool{}
	for _, item := range h.emitted {
		emitted[item.ExternalID] = true
	}
	if !emitted["nodeA"] || !emitted["nodeA1"] {
		t.Fatalf("expected the node target and its child to be synced, got %v", emitted)
	}
	if emitted["nodeB"] {
		t.Errorf("node-scoped sync leaked a document from another space: %v", emitted)
	}
	if s.listRead["space2"] != 0 {
		t.Errorf("node-scoped sync read another space's node list %d times", s.listRead["space2"])
	}
}

// The resource-ID helpers keep the persisted format stable across the new
// target flow: "space_id" for a space, "space_id:node_token" for a node.
func TestWikiResourceIDFormat(t *testing.T) {
	if got := makeWikiNodeResourceID("space1", "nodeA"); got != "space1:nodeA" {
		t.Errorf("makeWikiNodeResourceID() = %q, want space1:nodeA", got)
	}
	spaceID, nodeToken := parseWikiResourceID("space1:nodeA")
	if spaceID != "space1" || nodeToken != "nodeA" {
		t.Errorf("parseWikiResourceID(space1:nodeA) = %q,%q", spaceID, nodeToken)
	}
	spaceID, nodeToken = parseWikiResourceID("space1")
	if spaceID != "space1" || nodeToken != "" {
		t.Errorf("parseWikiResourceID(space1) = %q,%q; want space1,\"\"", spaceID, nodeToken)
	}
}
