package wiki

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource/connector/feishu/core"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestWikiShortcutPublishedHistorySurvivesMissingCursor(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		both, denied, cursor bool
	}{
		{name: "published-shortcut-without-cursor"},
		{name: "historical-duplicates-partial-cursor", both: true, cursor: true},
		{name: "historical-duplicates-origin-denied", both: true, denied: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			revision, denied := "200", tc.denied
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.Contains(r.URL.Path, "tenant_access_token"):
					writeJSON(w, core.TokenResponse{TenantAccessToken: "synthetic", Expire: 7200})
				case strings.HasSuffix(r.URL.Path, "/nodes"):
					n := core.WikiNode{NodeToken: "original", ObjToken: "object", ObjType: "file", NodeType: "origin", Title: "test.txt", ObjEditTime: revision}
					if strings.Contains(r.URL.Path, "/shortcut-root/") {
						n.NodeToken, n.NodeType, n.OriginNodeID = "shortcut", "shortcut", "original"
					} else if denied {
						w.WriteHeader(403)
						return
					}
					writeJSON(w, core.WikiNodeListResponse{Data: core.WikiNodeListData{Items: []core.WikiNode{n}}})
				case strings.HasSuffix(r.URL.Path, "/download"):
					_, _ = w.Write([]byte("current body revision " + revision))
				default:
					t.Errorf("unexpected endpoint %s", r.URL.Path)
					w.WriteHeader(404)
				}
			}))
			defer server.Close()
			history := []types.WikiPublishedIdentity{{ExternalID: "shortcut", ResourceID: "shortcut-root", ObjType: "file", ObjToken: "object"}}
			if tc.both {
				history = append(history, types.WikiPublishedIdentity{ExternalID: "original", ResourceID: "original-root", ObjType: "file", ObjToken: "object"})
			}
			ctx := core.WithWikiIdentityHistory(context.Background(), history)
			var cursor *types.SyncCursor
			if tc.cursor {
				cursor = (wikiOps{}).EncodeCursor(map[string]map[string]string{"original-root": {"original": "100"}}, time.Now())
			}
			cfg := makeConfig(&core.Config{AppID: tc.name, AppSecret: "synthetic", BaseURL: server.URL}, []string{"original-root", "shortcut-root"})
			items, next, err := NewConnector(core.RegionFeishu).FetchIncremental(ctx, cfg, cursor)
			require.NoError(t, err)
			seen := map[string]bool{}
			for _, item := range items {
				require.False(t, item.IsDeleted)
				if len(item.Content) > 0 {
					require.Contains(t, string(item.Content), "200")
					require.False(t, seen[item.ExternalID], "publish each existing identity once")
					seen[item.ExternalID] = true
				}
			}
			expected := map[string]bool{"shortcut": true}
			if tc.both {
				expected["original"] = true
			}
			require.Equal(t, expected, seen)
			if tc.denied {
				// The first fallback updated metadata to the accessible root. Its
				// older root affiliation must survive in the checkpoint as identity
				// evidence, without acknowledging a revision from the denied root.
				for i := range history {
					history[i].ResourceID = "shortcut-root"
				}
				ctx = core.WithWikiIdentityHistory(context.Background(), history)
				revision = "300"
				items, next, err = NewConnector(core.RegionFeishu).FetchIncremental(ctx, cfg, next)
				require.NoError(t, err)
				updated := map[string]bool{}
				for _, item := range items {
					require.False(t, item.IsDeleted)
					if len(item.Content) > 0 {
						require.Contains(t, string(item.Content), "300")
						updated[item.ExternalID] = true
					}
				}
				require.Equal(t, expected, updated)
				denied = false
			}
			cfg.ResourceIDs = []string{"shortcut-root", "original-root"}
			items, _, err = NewConnector(core.RegionFeishu).FetchIncremental(ctx, cfg, next)
			require.NoError(t, err)
			require.Empty(t, items, "acknowledged history must not republish after restart, root reorder or restored access")
		})
	}
}

func TestWikiIdentityHistoryDoesNotClaimRevisionOrDeleteRemovedScope(t *testing.T) {
	history := []types.WikiPublishedIdentity{
		{ExternalID: "old", ResourceID: "removed", ObjType: "file", ObjToken: "object"},
		{ExternalID: "kept", ResourceID: "selected", ObjType: "file", ObjToken: "other"},
	}
	ctx := core.WithWikiIdentityHistory(context.Background(), history)
	history[0].ExternalID = "changed-after-binding"
	ops := newWikiOpsWithHistory(ctx, core.RegionFeishu, nil, "selected")
	require.True(t, ops.prior["old"], "context history is an isolated snapshot")
	require.Equal(t, map[string]map[string]string{"selected": {"kept": wikiIdentityOnlyRevision}}, ops.IdentityHistoryTimes())
	require.NotEmpty(t, wikiIdentityOnlyRevision, "an empty provider timestamp must not match an unacknowledged identity")
}
