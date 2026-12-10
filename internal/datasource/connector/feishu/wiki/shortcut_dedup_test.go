package wiki

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/datasource/connector/feishu/core"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestWikiShortcutDedupPartialAndRecovery(t *testing.T) {
	origin := core.WikiNode{NodeToken: "origin", ObjToken: "doc", ObjType: "docx", NodeType: "origin"}
	shortcut := core.WikiNode{NodeToken: "shortcut", ObjToken: "doc", ObjType: "docx", NodeType: "shortcut", OriginNodeID: "origin"}
	child := core.WikiNode{NodeToken: "child", ObjToken: "child-doc", ObjType: "docx", NodeType: "origin"}
	copyChild := core.WikiNode{NodeToken: "copy-child", ObjToken: "child-doc", ObjType: "docx", NodeType: "shortcut", OriginNodeID: "child"}
	for _, name := range []string{"complete", "unrelated-directory-failed"} {
		t.Run(name, func(t *testing.T) {
			nodes := dedupeWikiObjects([]core.WikiNode{shortcut, origin, copyChild, child}, nil)
			require.True(t, nodes[0].ListingOnly)
			require.False(t, nodes[1].ListingOnly)
			require.True(t, nodes[2].ListingOnly)
			require.False(t, nodes[3].ListingOnly)
		})
	}
	// Failed origin enumeration: keep the accessible shortcut child.
	nodes := dedupeWikiObjects([]core.WikiNode{origin, shortcut, copyChild}, nil)
	require.False(t, nodes[2].ListingOnly)
	// Recovery must keep that published identity; no delete/recreate on origin return.
	prior := map[string]bool{"origin": true, "copy-child": true}
	nodes = dedupeWikiObjects([]core.WikiNode{origin, shortcut, child, copyChild}, prior)
	require.True(t, nodes[2].ListingOnly)
	require.False(t, nodes[3].ListingOnly)
	// Historical duplicate remains listed for deletion/checkpoint protection.
	prior["shortcut"] = true
	nodes = dedupeWikiObjects([]core.WikiNode{origin, shortcut}, prior)
	require.Len(t, nodes, 2)
	require.True(t, nodes[1].ListingOnly)
}

func TestWikiShortcutSyncRecoveryDoesNotRepublishOrDelete(t *testing.T) {
	var phase atomic.Int32
	origin := core.WikiNode{NodeToken: "origin", ObjToken: "document", ObjType: "file", NodeType: "origin", HasChild: true, Title: "root.pdf", ObjEditTime: "100"}
	shortcut := origin
	shortcut.NodeToken = "shortcut"
	shortcut.NodeType = "shortcut"
	shortcut.OriginNodeID = "origin"
	child := core.WikiNode{NodeToken: "child", ObjToken: "child-document", ObjType: "file", NodeType: "origin", Title: "child.pdf", ObjEditTime: "100"}
	copyChild := child
	copyChild.NodeToken = "copy-child"
	copyChild.NodeType = "shortcut"
	copyChild.OriginNodeID = "child"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "tenant_access_token"):
			writeJSON(w, core.TokenResponse{TenantAccessToken: "test-token", Expire: 7200})
		case strings.HasSuffix(r.URL.Path, "/nodes"):
			parent := r.URL.Query().Get("parent_node_token")
			nodes := []core.WikiNode{origin, shortcut}
			if parent == "origin" {
				if phase.Load() == 0 {
					w.WriteHeader(403)
					fmt.Fprint(w, `{"code":131006}`)
					return
				}
				nodes = []core.WikiNode{child}
			} else if parent == "shortcut" {
				nodes = []core.WikiNode{copyChild}
			}
			writeJSON(w, core.WikiNodeListResponse{Data: core.WikiNodeListData{Items: nodes}})
		case strings.HasSuffix(r.URL.Path, "/download"):
			fmt.Fprint(w, "%PDF-1.4 controlled fixture")
		default:
			t.Errorf("unexpected fixture endpoint %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	// Repeated/overlapping roots must not publish the same node a second time.
	cfg := makeConfig(&core.Config{AppID: "shortcut-test", AppSecret: "synthetic", BaseURL: server.URL}, []string{"space1", "space1"})
	connector := NewConnector(core.RegionFeishu)
	first, cursor, err := connector.FetchIncremental(context.Background(), cfg, nil)
	require.NoError(t, err)
	published := map[string]bool{}
	for _, item := range first {
		if len(item.Content) > 0 {
			require.False(t, published[item.ExternalID], "overlapping roots must not republish the same object")
			published[item.ExternalID] = true
		}
	}
	require.Equal(t, map[string]bool{"origin": true, "copy-child": true}, published)
	phase.Store(1)
	for i := 0; i < 2; i++ {
		var items []types.FetchedItem
		items, cursor, err = connector.FetchIncremental(context.Background(), cfg, cursor)
		require.NoError(t, err)
		for _, item := range items {
			require.False(t, item.IsDeleted)
			require.Empty(t, item.Content, "unchanged canonical identity must not republish")
		}
		times := newWikiOps(core.RegionFeishu, cursor).DecodeCursorTimes(cursor.ConnectorCursor)["space1"]
		require.Contains(t, times, "copy-child")
		require.NotContains(t, times, "child")
	}
}
