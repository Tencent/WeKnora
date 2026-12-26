package wiki

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Tencent/WeKnora/internal/datasource/connector/feishu/core"
)

// linkEntryServer builds a fake Feishu API server for the document-link entry
// tests: spaces returns the configured list, get_node dispatches to getNode
// (recording each requested token and obj_type), and any /nodes listing is
// answered by nodes (nil = empty listing).
type linkEntryServer struct {
	mux      *http.ServeMux
	mu       sync.Mutex
	getNodes []string
	// objTypes records the obj_type query param per requested token.
	objTypes map[string]string
}

func newLinkEntryServer(
	t *testing.T,
	spaces []core.WikiSpace,
	getNode func(w http.ResponseWriter, r *http.Request, token string),
	nodes http.HandlerFunc,
) (*httptest.Server, *core.Config, *linkEntryServer) {
	t.Helper()
	les := &linkEntryServer{mux: http.NewServeMux(), objTypes: map[string]string{}}

	les.mux.HandleFunc("/open-apis/auth/v3/tenant_access_token/internal", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, core.TokenResponse{
			ApiResponse:       core.ApiResponse{Code: 0},
			TenantAccessToken: "fake-token",
			Expire:            7200,
		})
	})
	les.mux.HandleFunc("/open-apis/wiki/v2/spaces", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, core.WikiSpaceListResponse{
			ApiResponse: core.ApiResponse{Code: 0},
			Data:        core.WikiSpaceListData{Items: spaces},
		})
	})
	les.mux.HandleFunc("/open-apis/wiki/v2/spaces/get_node", func(w http.ResponseWriter, r *http.Request) {
		token := r.URL.Query().Get("token")
		les.mu.Lock()
		les.getNodes = append(les.getNodes, token)
		les.objTypes[token] = r.URL.Query().Get("obj_type")
		les.mu.Unlock()
		getNode(w, r, token)
	})
	les.mux.HandleFunc("/open-apis/wiki/v2/spaces/", func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/nodes") {
			http.NotFound(w, r)
			return
		}
		if nodes == nil {
			writeJSON(w, core.WikiNodeListResponse{ApiResponse: core.ApiResponse{Code: 0}})
			return
		}
		nodes(w, r)
	})

	ts := httptest.NewServer(les.mux)
	t.Cleanup(ts.Close)
	cfg := &core.Config{AppID: "test-app-id", AppSecret: "test-app-secret", BaseURL: ts.URL}
	return ts, cfg, les
}

func TestResolveResources(t *testing.T) {
	spaces := []core.WikiSpace{{SpaceID: "space1", Name: "Test Space"}}
	_, cfg, srv := newLinkEntryServer(t, spaces, func(w http.ResponseWriter, r *http.Request, token string) {
		switch token {
		case "nodetok":
			writeJSON(w, core.WikiNodeInfoResponse{
				ApiResponse: core.ApiResponse{Code: 0},
				Data: core.WikiNodeInfoData{Node: core.WikiNode{
					SpaceID: "space1", NodeToken: "nodetok", ObjToken: "obj1",
					ObjType: "docx", Title: "入职指南", HasChild: true,
				}},
			})
		case "doccn1":
			if got := r.URL.Query().Get("obj_type"); got != "docx" {
				writeJSON(w, core.ApiResponse{Code: 131002, Msg: "param err: obj_type=" + got})
				return
			}
			writeJSON(w, core.WikiNodeInfoResponse{
				ApiResponse: core.ApiResponse{Code: 0},
				Data: core.WikiNodeInfoData{Node: core.WikiNode{
					SpaceID: "space1", NodeToken: "nodetok2", ObjToken: "doccn1",
					ObjType: "docx", Title: "云文档",
				}},
			})
		case "gone":
			writeJSON(w, core.ApiResponse{Code: 131005, Msg: "node not found"})
		case "secret":
			w.WriteHeader(http.StatusBadRequest)
			writeJSON(w, core.ApiResponse{Code: 131006, Msg: "node permission denied"})
		case "standalone":
			writeJSON(w, core.ApiResponse{Code: 131005, Msg: "document is not in wiki"})
		default:
			writeJSON(w, core.ApiResponse{Code: 131005, Msg: "node not found"})
		}
	}, nil)

	c := NewConnector(core.RegionFeishu)
	refs := []string{
		"https://acme.feishu.cn/wiki/nodetok",
		"https://acme.feishu.cn/docx/doccn1",
		"https://acme.feishu.cn/wiki/gone",
		"https://acme.feishu.cn/wiki/secret",
		"https://acme.feishu.cn/docx/standalone",
		"not/a/valid/ref/extra",
		"https://acme.feishu.cn/wiki/nodetok", // duplicate of the first ref
	}
	got, err := c.ResolveResources(context.Background(), makeConfig(cfg, nil), refs)
	if err != nil {
		t.Fatalf("ResolveResources() error: %v", err)
	}
	if len(got) != 6 {
		t.Fatalf("len(results) = %d, want 6 (duplicate ref resolved once): %+v", len(got), got)
	}

	if got[0].Resource == nil || got[0].Error != nil {
		t.Fatalf("ref 0: want a resolved resource, got %+v", got[0])
	}
	res := got[0].Resource
	if res.ExternalID != "space1:nodetok" || res.Name != "入职指南" || res.Type != "wiki_node" {
		t.Errorf("ref 0 resource = %+v", res)
	}
	if res.ParentID != "" {
		t.Errorf("resolved resource must be a picker root, ParentID = %q", res.ParentID)
	}
	if !res.HasChildren {
		t.Error("resolved resource must keep has_children from the node")
	}
	if res.URL != "https://feishu.cn/wiki/nodetok" {
		t.Errorf("URL = %q", res.URL)
	}

	if got[1].Resource == nil || got[1].Resource.ExternalID != "space1:nodetok2" {
		t.Fatalf("ref 1: want resource space1:nodetok2, got %+v", got[1])
	}
	if srv.objTypes["doccn1"] != "docx" {
		t.Errorf("obj_type for docx link = %q, want docx", srv.objTypes["doccn1"])
	}
	if srv.objTypes["nodetok"] != "" {
		t.Errorf("wiki node lookup must omit obj_type, got %q", srv.objTypes["nodetok"])
	}

	wantCodes := map[int]string{
		2: "feishu_node_not_found",
		3: "feishu_node_forbidden",
		4: "feishu_doc_not_in_wiki",
		5: "feishu_link_invalid",
	}
	for idx, want := range wantCodes {
		if got[idx].Error == nil {
			t.Errorf("ref %d: want error %s, got %+v", idx, want, got[idx])
			continue
		}
		if got[idx].Error.Code != want {
			t.Errorf("ref %d error code = %q, want %q", idx, got[idx].Error.Code, want)
		}
		if got[idx].Resource != nil {
			t.Errorf("ref %d: success and error must be exclusive", idx)
		}
	}
}

func TestListResources_ImplicitRootForInaccessibleSpace(t *testing.T) {
	spaces := []core.WikiSpace{{SpaceID: "space1", Name: "Test Space"}}
	_, cfg, srv := newLinkEntryServer(t, spaces, func(w http.ResponseWriter, r *http.Request, token string) {
		switch token {
		case "n2":
			writeJSON(w, core.WikiNodeInfoResponse{
				ApiResponse: core.ApiResponse{Code: 0},
				Data: core.WikiNodeInfoData{Node: core.WikiNode{
					SpaceID: "space2", NodeToken: "n2", ObjToken: "obj2",
					ObjType: "docx", Title: "被授权文档", HasChild: true,
				}},
			})
		default:
			writeJSON(w, core.ApiResponse{Code: 131005, Msg: "node not found"})
		}
	}, nil)

	c := NewConnector(core.RegionFeishu)
	config := makeConfig(cfg, []string{
		"space1:n1",   // space1 is accessible → listed through the normal tree
		"space2:n2",   // space2 is not accessible → implicit root
		"space3:gone", // inaccessible and unresolved → skipped without failing
	})
	got, err := c.ListResources(context.Background(), config, "")
	if err != nil {
		t.Fatalf("ListResources() error: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("len(resources) = %d, want 2 (space1 + implicit root n2): %+v", len(got), got)
	}
	if got[1].ExternalID != "space2:n2" || got[1].Name != "被授权文档" || got[1].ParentID != "" {
		t.Errorf("implicit root = %+v", got[1])
	}
	// The accessible space's selection must not trigger a get_node call.
	for _, tok := range srv.getNodes {
		if tok == "n1" {
			t.Errorf("accessible-space selection n1 must not be resolved via get_node")
		}
	}
}

func TestWikiOpsList_DirPrefixFallsBackToRootNodeTitle(t *testing.T) {
	_, cfg, _ := newLinkEntryServer(t, nil, func(w http.ResponseWriter, r *http.Request, token string) {
		writeJSON(w, core.WikiNodeInfoResponse{
			ApiResponse: core.ApiResponse{Code: 0},
			Data: core.WikiNodeInfoData{Node: core.WikiNode{
				SpaceID: "space2", NodeToken: "root", ObjToken: "obj-root",
				ObjType: "docx", Title: "入职指南", HasChild: true,
			}},
		})
	}, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("parent_node_token") != "root" {
			writeJSON(w, core.WikiNodeListResponse{ApiResponse: core.ApiResponse{Code: 0}})
			return
		}
		writeJSON(w, core.WikiNodeListResponse{
			ApiResponse: core.ApiResponse{Code: 0},
			Data: core.WikiNodeListData{Items: []core.WikiNode{{
				SpaceID: "space2", NodeToken: "kid", ParentNodeID: "root",
				ObjType: "docx", Title: "子文档",
			}}},
		})
	})
	client := core.NewClient(cfg)

	ops := &wikiOps{region: core.RegionFeishu}
	nodes, partial, err := ops.List(context.Background(), client, "space2:root")
	if err != nil || partial != nil {
		t.Fatalf("List() err=%v partial=%v", err, partial)
	}
	if len(nodes) != 2 {
		t.Fatalf("len(nodes) = %d, want root + kid: %+v", len(nodes), nodes)
	}
	if got := ops.DirPath(core.WikiNode{NodeToken: "root"}); got != "入职指南" {
		t.Errorf("root dir prefix = %q, want 入职指南", got)
	}
	// The child document lives in the root folder (its parent's title is the
	// folder, and the root title must not be duplicated).
	if got := ops.DirPath(core.WikiNode{NodeToken: "kid"}); got != "入职指南" {
		t.Errorf("child dir prefix = %q, want 入职指南", got)
	}
}

func TestFetchStream_DeletedNodeRequiresConfirmation(t *testing.T) {
	spaces := []core.WikiSpace{{SpaceID: "space1", Name: "Test Space"}}
	_, cfg, _ := newLinkEntryServer(t, spaces, func(w http.ResponseWriter, r *http.Request, token string) {
		switch token {
		case "vanished-ok":
			writeJSON(w, core.WikiNodeInfoResponse{
				ApiResponse: core.ApiResponse{Code: 0},
				Data: core.WikiNodeInfoData{Node: core.WikiNode{
					SpaceID: "space1", NodeToken: "vanished-ok", ObjType: "docx", Title: "仍在",
				}},
			})
		case "vanished-gone":
			writeJSON(w, core.ApiResponse{Code: 131005, Msg: "node not found"})
		case "vanished-denied":
			writeJSON(w, core.ApiResponse{Code: 131006, Msg: "node permission denied"})
		default:
			w.WriteHeader(http.StatusBadRequest)
			writeJSON(w, core.ApiResponse{Code: 131001, Msg: "rpc fail"})
		}
	}, nil)

	c := NewConnector(core.RegionFeishu)
	cursor := makeStreamCursor(t, map[string]map[string]string{"space1": {
		"vanished-ok":     "1",
		"vanished-gone":   "1",
		"vanished-denied": "1",
		"vanished-err":    "1",
	}})
	h := &recordingHandler{}
	next, err := c.FetchStream(context.Background(), makeConfig(cfg, []string{"space1"}), cursor, h)
	if err != nil {
		t.Fatalf("FetchStream() error: %v", err)
	}

	deleted := map[string]bool{}
	errored := map[string]bool{}
	for _, it := range h.emitted {
		if it.IsDeleted {
			deleted[it.ExternalID] = true
			continue
		}
		if it.Metadata["error"] != "" {
			errored[it.ExternalID] = true
		}
	}
	if len(deleted) != 1 || !deleted["vanished-gone"] {
		t.Errorf("deleted = %v, want only vanished-gone (confirmed not found)", deleted)
	}
	if len(errored) != 1 || !errored["vanished-err"] {
		t.Errorf("errored = %v, want only vanished-err (confirmation failed)", errored)
	}

	var fc core.FeishuCursor
	b, _ := json.Marshal(next.ConnectorCursor)
	_ = json.Unmarshal(b, &fc)
	entries := fc.SpaceNodeTimes["space1"]
	if _, ok := entries["vanished-gone"]; ok {
		t.Error("confirmed-deleted node must be removed from the cursor")
	}
	for _, tok := range []string{"vanished-ok", "vanished-denied", "vanished-err"} {
		if _, ok := entries[tok]; !ok {
			t.Errorf("unconfirmed node %q must stay in the cursor (retry / not deleted)", tok)
		}
	}
}
