package wiki

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource/connector/feishu/core"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestWikiShortcutHistoricalIdentityAcrossRoots(t *testing.T) {
	revision := "100"
	denied := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "tenant_access_token"):
			writeJSON(w, core.TokenResponse{TenantAccessToken: "synthetic", Expire: 7200})
		case strings.HasSuffix(r.URL.Path, "/nodes"):
			n := core.WikiNode{NodeToken: "original", ObjToken: "object", ObjType: "file", NodeType: "origin", Title: "test.txt", ObjEditTime: revision}
			if strings.Contains(r.URL.Path, "/shortcut-root/") {
				n.NodeToken = "shortcut"
				n.NodeType = "shortcut"
				n.OriginNodeID = "original"
			} else if denied {
				w.WriteHeader(403)
				return
			}
			writeJSON(w, core.WikiNodeListResponse{Data: core.WikiNodeListData{Items: []core.WikiNode{n}}})
		case strings.HasSuffix(r.URL.Path, "/download"):
			_, _ = w.Write([]byte("controlled revision " + revision))
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	cfg := makeConfig(&core.Config{AppID: "roots", AppSecret: "synthetic", BaseURL: server.URL}, []string{"shortcut-root"})
	conn := NewConnector(core.RegionFeishu)
	items, cursor, err := conn.FetchIncremental(context.Background(), cfg, nil)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, "shortcut", items[0].ExternalID)
	// The published shortcut lives in the later root, even though the original
	// is now visible in the first root. Reopening the connector models restart.
	cfg.ResourceIDs = []string{"original-root", "shortcut-root"}
	for _, roots := range [][]string{cfg.ResourceIDs, {"shortcut-root", "original-root"}} {
		cfg.ResourceIDs = roots
		items, cursor, err = NewConnector(core.RegionFeishu).FetchIncremental(context.Background(), cfg, cursor)
		require.NoError(t, err)
		require.Empty(t, items, "root order must neither publish a second identity nor delete history")
	}
	revision = "200"
	items, cursor, err = conn.FetchIncremental(context.Background(), cfg, cursor)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, "shortcut", items[0].ExternalID)
	require.Contains(t, string(items[0].Content), "200")
	denied = true
	items, _, err = conn.FetchIncremental(context.Background(), cfg, cursor)
	// A fatal root denial may stop this run, but it must not emit deletions.
	if err == nil {
		for _, item := range items {
			require.False(t, item.IsDeleted)
		}
	}
	denied = false
	items, _, err = conn.FetchIncremental(context.Background(), cfg, cursor)
	require.NoError(t, err)
	require.Empty(t, items)
	// Historical duplicates are retained and both receive newer content.
	cursor = (wikiOps{}).EncodeCursor(map[string]map[string]string{"original-root": {"original": "200"}, "shortcut-root": {"shortcut": "200"}}, time.Now())
	revision = "300"
	items, _, err = conn.FetchIncremental(context.Background(), cfg, cursor)
	require.NoError(t, err)
	require.Len(t, items, 2)
	seen := map[string]bool{}
	for _, item := range items {
		require.False(t, item.IsDeleted)
		require.Contains(t, string(item.Content), "300")
		seen[item.ExternalID] = true
	}
	require.Equal(t, map[string]bool{"original": true, "shortcut": true}, seen)
	// Interrupt before the engine's checkpoint cadence. A fresh process starts
	// from the last durable cursor and retries the same existing identities.
	cfg.ResourceIDs = []string{"original-root", "shortcut-root"}
	h := &recordingHandler{emitErr: func(item types.FetchedItem) error {
		if item.ExternalID == "shortcut" {
			return errors.New("controlled interruption")
		}
		return nil
	}}
	_, err = conn.FetchStream(context.Background(), cfg, cursor, h)
	require.ErrorContains(t, err, "controlled interruption")
	require.Empty(t, h.checkpoints)
	items, _, err = NewConnector(core.RegionFeishu).FetchIncremental(context.Background(), cfg, cursor)
	require.NoError(t, err)
	require.Len(t, items, 2)
	require.Equal(t, "original", items[0].ExternalID)
	require.Equal(t, "shortcut", items[1].ExternalID)
	// The previously published original becomes inaccessible. A proven
	// shortcut may update that same identity, never create a second record.
	cursor = (wikiOps{}).EncodeCursor(map[string]map[string]string{"original-root": {"original": "200"}}, time.Now())
	denied = true
	items, cursor, err = conn.FetchIncremental(context.Background(), cfg, cursor)
	require.NoError(t, err)
	var content []types.FetchedItem
	for _, item := range items {
		require.False(t, item.IsDeleted)
		if len(item.Content) > 0 {
			content = append(content, item)
		}
	}
	require.Len(t, content, 1)
	require.Equal(t, "original", content[0].ExternalID)
	denied = false
	items, _, err = NewConnector(core.RegionFeishu).FetchIncremental(context.Background(), cfg, cursor)
	require.NoError(t, err)
	require.Empty(t, items, "restoring original access must preserve identity and the latest acknowledged revision")
}
