package wiki

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/datasource/connector/feishu/core"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/stretchr/testify/require"
)

func snapshotNodeClient(
	t *testing.T, lookup func(string) (core.WikiNode, int),
) (context.Context, *core.Client, *atomic.Int32) {
	t.Helper()
	t.Setenv("SSRF_WHITELIST", "127.0.0.1,localhost")
	utils.ResetSSRFWhitelistForTest()
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	calls := &atomic.Int32{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/open-apis/wiki/v2/spaces/get_node" || r.Header.Get("Authorization") != "Bearer test-user" {
			t.Errorf("unexpected source proof endpoint or identity: %s", r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		node, status := lookup(r.URL.Query().Get("token"))
		if status != http.StatusOK {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"code":1069902,"msg":"permission denied"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(core.WikiNodeInfoResponse{
			Data: core.WikiNodeInfoData{Node: node},
		})
	}))
	t.Cleanup(server.Close)
	client := core.NewClient(&core.Config{BaseURL: server.URL, AppID: "snapshot-test", AppSecret: "unused"})
	ctx := core.WithUserIdentity(context.Background(), func(context.Context) (string, error) {
		return "test-user", nil
	})
	return ctx, client, calls
}

func TestWikiCurrentNodeUsesLiveBoundedAncestryInsteadOfWholeTree(t *testing.T) {
	for _, root := range []string{"space", "space:root", "space:target"} {
		t.Run(root, func(t *testing.T) {
			nodes := map[string]core.WikiNode{
				"target": {SpaceID: "space", NodeToken: "target", ParentNodeID: "parent", ObjToken: "live-doc"},
				"parent": {SpaceID: "space", NodeToken: "parent", ParentNodeID: "root"},
				"root":   {SpaceID: "space", NodeToken: "root"},
			}
			ctx, client, calls := snapshotNodeClient(t, func(token string) (core.WikiNode, int) {
				return nodes[token], http.StatusOK
			})
			node, err := (wikiOps{}).CurrentNode(ctx, client, root, "target")
			require.NoError(t, err)
			require.Equal(t, "live-doc", node.ObjToken)
			expected := int32(1)
			if root == "space:root" {
				expected = 3
			}
			require.Equal(t, expected, calls.Load(), "only node/ancestor metadata, never the full inventory")
		})
	}
}

func TestWikiCurrentNodeRejectsUnconfirmedMembershipWithoutFallback(t *testing.T) {
	for _, mode := range []string{
		"outside_root", "foreign_space", "missing_space", "wrong_node", "cycle", "denied", "deep",
	} {
		t.Run(mode, func(t *testing.T) {
			var depth atomic.Int32
			ctx, client, calls := snapshotNodeClient(t, func(token string) (core.WikiNode, int) {
				node := core.WikiNode{SpaceID: "space", NodeToken: token}
				switch mode {
				case "outside_root":
					node.ParentNodeID = ""
				case "foreign_space":
					node.SpaceID = "other"
				case "missing_space":
					node.SpaceID = ""
				case "wrong_node":
					node.NodeToken = "other"
				case "cycle":
					node.ParentNodeID = "target"
				case "denied":
					return node, http.StatusForbidden
				case "deep":
					node.ParentNodeID = "ancestor-" + strconv.Itoa(int(depth.Add(1)))
				}
				return node, http.StatusOK
			})
			_, err := (wikiOps{}).CurrentNode(ctx, client, "space:root", "target")
			require.Error(t, err)
			require.LessOrEqual(t, calls.Load(), int32(65), "cyclic/deep paths cannot cause unbounded requests")
			if mode == "denied" {
				require.ErrorIs(t, err, core.ErrPermission)
				require.EqualValues(t, 1, calls.Load(), "permission refusal must not be retried via inventory")
			}
		})
	}
}

func TestWikiCurrentNodeRechecksLaterMoveAndDoesNotUseCachedAncestry(t *testing.T) {
	var moved atomic.Bool
	ctx, client, _ := snapshotNodeClient(t, func(token string) (core.WikiNode, int) {
		node := core.WikiNode{SpaceID: "space", NodeToken: token}
		if token == "target" && !moved.Load() {
			node.ParentNodeID = "root"
		}
		return node, http.StatusOK
	})
	_, err := (wikiOps{}).CurrentNode(ctx, client, "space:root", "target")
	require.NoError(t, err)
	moved.Store(true)
	_, err = (wikiOps{}).CurrentNode(ctx, client, "space:root", "target")
	require.Error(t, err, "an earlier valid root proof cannot authorize a moved document")
}
