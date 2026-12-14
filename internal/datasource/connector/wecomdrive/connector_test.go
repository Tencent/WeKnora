package wecomdrive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
)

// Exercise the real serialization, auth and result decoding without sending
// credentials or reading a user's actual Drive.
func mockDrive(t *testing.T, reply func(string, map[string]any) any) *Connector {
	t.Helper()
	return &Connector{newClient: func(id, secret string) *client {
		api := newClient(id, secret)
		api.http.Transport = clientTransport(func(req *http.Request) (*http.Response, error) {
			if req.URL.Path == authPath {
				return clientResponse(map[string]string{"token": "test-token"}), nil
			}
			var body map[string]string
			require.NoError(t, json.NewDecoder(req.Body).Decode(&body))
			var p map[string]any
			require.NoError(t, json.Unmarshal([]byte(body["payload"]), &p))
			result, err := json.Marshal(reply(strings.TrimPrefix(req.URL.Path, "/cli"), p))
			require.NoError(t, err)
			return clientGatewayResponse(fmt.Sprintf(`{"result":%q}`, result)), nil
		})
		return api
	}}
}

func config(ids ...string) *types.DataSourceConfig {
	return &types.DataSourceConfig{
		Credentials: map[string]any{"bot_id": "bot", "bot_secret": "secret"}, ResourceIDs: ids,
	}
}

func TestSelectionMustBeExplicit(t *testing.T) {
	calls := 0
	c := mockDrive(t, func(endpoint string, p map[string]any) any {
		calls++
		require.Equal(t, "/disk/files/list", endpoint)
		require.Equal(t, float64(1), p["limit"])
		return map[string]any{}
	})
	ctx := t.Context()
	invalid := [][]string{nil, {""}, {"space:"}, {"search:x"}, {"file:a", "folder: "}, {"doc:https://example.org"}}
	for _, ids := range invalid {
		require.ErrorIs(t, c.Validate(ctx, config(ids...)), datasource.ErrInvalidConfig)
		_, err := c.FetchAll(ctx, config("space:real"), ids)
		require.ErrorIs(t, err, datasource.ErrInvalidConfig)
	}
	require.ErrorIs(t, c.ValidateCredentials(ctx, &types.DataSourceConfig{}), datasource.ErrInvalidCredentials)
	require.Zero(t, calls)
	require.NoError(t, datasource.ValidateCredentials(ctx, c, config()))
	require.NoError(t, c.Validate(ctx, config("space:real")))
	require.Equal(t, 2, calls)
}

func TestDiscovery(t *testing.T) {
	c := mockDrive(t, func(endpoint string, p map[string]any) any {
		if endpoint == "/disk/files/search" {
			require.Equal(t, []any{"年度 规划"}, p["keywords"])
			return map[string]any{"files": []diskItem{
				{
					ID: "d", Name: "方案", Type: "word", DocID: "online",
					Path: "/知识库/草稿/方案", DocURL: "https://doc.weixin.qq.com/doc/x?key=secret",
				},
				{ID: "a", Name: "readme.TXT", Type: "file"},
				{ID: "x", Name: "temp.zip", Type: "file"},
				{ID: "p", Type: "ppt", Name: "演示"},
				{ID: "page", Type: "word", Name: "智能主页", DocID: "a1_legacy"},
			}}
		}
		require.Equal(t, "/disk/files/list", endpoint)
		switch p["scope"] {
		case "visible_spaces":
			return map[string]any{"files": []diskItem{{ID: "s", Name: "知识库", Type: "space"}}}
		case "folder_children":
			require.Equal(t, "s", p["folder_id"])
			return map[string]any{"files": []diskItem{{ID: "f", Name: "草稿", Type: "folder", FolderID: "s"}}}
		case "recent_files":
			entry := diskItem{ID: "r1", Name: "最近.xlsx", Type: "file"}
			if p["cursor"] == nil {
				return map[string]any{"files": []diskItem{entry}, "has_more": true, "next_cursor": "next"}
			}
			require.Equal(t, "next", p["cursor"])
			return map[string]any{"files": []diskItem{entry, {ID: "r2", Name: "最近", Type: "sheet"}}}
		}
		t.Fatalf("unexpected request %v", p)
		return nil
	})
	spaces, err := c.ListResources(t.Context(), config(), "spaces")
	require.NoError(t, err)
	require.Len(t, spaces, 1)
	require.Equal(t, "space:s", spaces[0].ExternalID)
	require.True(t, spaces[0].HasChildren)
	children, err := c.ListResources(t.Context(), config(), "space:s")
	require.NoError(t, err)
	require.Equal(t, "folder:f", children[0].ExternalID)
	require.True(t, children[0].HasChildren)
	files, err := c.ListResources(t.Context(), config(), "search: 年度 规划 ")
	require.NoError(t, err)
	require.Len(t, files, 2)
	require.Equal(t, "doc:d", files[0].ExternalID)
	require.Equal(t, "知识库/草稿", files[0].Metadata["path"])
	require.Empty(t, files[0].URL)
	recent, err := c.ListResources(t.Context(), config(), "")
	require.NoError(t, err)
	require.Len(t, recent, 2)
	require.Equal(t, "sheet:r2", recent[1].ExternalID)
}

func TestScopeAndPaginationAreCheckedBeforeIngest(t *testing.T) {
	for _, response := range []map[string]any{
		{"files": []diskItem{{ID: "other", Type: "file", Name: "secret.txt", FolderID: "unrelated"}}},
		{"has_more": true},
		{"has_more": true, "next_cursor": "loop"},
	} {
		calls := 0
		c := mockDrive(t, func(endpoint string, _ map[string]any) any {
			require.Equal(t, "/disk/files/list", endpoint)
			calls++
			require.LessOrEqual(t, calls, 2)
			return response
		})
		items, cur, err := c.FetchIncremental(t.Context(), config("folder:f"), nil)
		require.NoError(t, err)
		require.Len(t, items, 1)
		require.NotEmpty(t, items[0].Metadata["error"])
		require.Empty(t, items[0].Content)
		require.Empty(t, cur.ConnectorCursor)
	}
}

func TestNestedDriveIncremental(t *testing.T) {
	downloads := 0
	content := "first"
	name := "同名.PDF"
	c := mockDrive(t, func(endpoint string, p map[string]any) any {
		switch endpoint {
		case "/disk/files/list":
			if p["folder_id"] == "s" {
				return map[string]any{"files": []diskItem{{ID: "child", Type: "folder", FolderID: "s", Name: "资料"}}}
			}
			require.Equal(t, "child", p["folder_id"])
			return map[string]any{"files": []diskItem{
				{
					ID: "a", Type: "file", FolderID: "child", Name: name,
					Path: "/项目/资料/" + name, Updated: "2026-01-02 03:04:05", Size: 4,
				},
				{
					ID: "d", Type: "word", FolderID: "child", Name: "文档", DocID: "docid-1",
					Path: "项目/资料", DocURL: "https://doc.weixin.qq.com/doc/abc?token=secret",
				},
			}}
		case "/disk/files/download":
			require.Equal(t, "a", p["file_id"])
			downloads++
			return map[string]any{"file_path": map[string]string{"file_name": "ignored", "content": "JVBERg=="}}
		case "/doc/contents/get":
			require.Equal(t, "docid-1", p["docid"])
			require.Equal(t, "markdown", p["content_type"])
			return map[string]any{"content": content}
		}
		t.Fatalf("unexpected request %s", endpoint)
		return nil
	})
	cfg := config("space:s", "folder:child", "doc:d")
	first, cur, err := c.FetchIncremental(t.Context(), cfg, nil)
	require.NoError(t, err)
	require.Len(t, first, 2)
	require.Equal(t, "项目/资料/同名.PDF", first[0].FileName)
	require.Equal(t, "%PDF", string(first[0].Content))
	require.Equal(t, "2026-01-01 19:04:05", first[0].UpdatedAt.UTC().Format("2006-01-02 15:04:05"))
	require.Equal(t, "wecom_drive:d", first[1].ExternalID)
	require.Equal(t, "space:s", first[1].SourceResourceID)
	require.Equal(t, "项目/资料/文档.md", first[1].FileName)
	require.Equal(t, "https://doc.weixin.qq.com/doc/abc", first[1].Metadata["source_url"])
	require.Equal(t, "first", string(first[1].Content))
	require.Len(t, cur.ConnectorCursor, 2)
	baseline, err := cur.ToJSON()
	require.NoError(t, err)
	require.NotContains(t, string(baseline), "secret")
	require.NotContains(t, string(baseline), "first")
	items, old, err := c.FetchIncremental(t.Context(), cfg, cur)
	require.NoError(t, err)
	require.Empty(t, items)
	require.Equal(t, 1, downloads)
	content = "edited"
	items, next, err := c.FetchIncremental(t.Context(), cfg, old)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, "edited", string(items[0].Content))
	require.NotEqual(t, old.ConnectorCursor["doc:d"], next.ConnectorCursor["doc:d"])
	name = "Renamed.pdf"
	items, _, err = c.FetchIncremental(t.Context(), cfg, next)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, "项目/资料/Renamed.pdf", items[0].FileName)
	require.Equal(t, 2, downloads)
}

type ingestHandler struct {
	collector
	reject error
	saved  int
}

func (h *ingestHandler) Emit(ctx context.Context, item types.FetchedItem) error {
	if item.ExternalID == "wecom_drive:reject" || item.Metadata["error"] != "" {
		return h.reject
	}
	return h.collector.Emit(ctx, item)
}

func (h *ingestHandler) Checkpoint(_ context.Context, cur *types.SyncCursor) error {
	h.saved = len(cur.ConnectorCursor)
	return nil
}

func TestRejectedItemsRemainRetryable(t *testing.T) {
	c := mockDrive(t, func(endpoint string, p map[string]any) any {
		id := p["file_id"].(string)
		if endpoint == "/disk/files/get" {
			return map[string]any{"file": diskItem{ID: id, Type: "file", Name: id + ".txt"}}
		}
		require.Equal(t, "/disk/files/download", endpoint)
		if id == "denied" {
			return map[string]any{"error": map[string]any{"code": 401}}
		}
		return map[string]string{"file_content": "plain"}
	})
	h := &ingestHandler{reject: datasource.ErrItemIngestFailed}
	cfg := config("file:reject", "file:denied", "file:ok")
	cur, err := c.FetchStream(t.Context(), cfg, nil, h)
	require.NoError(t, err)
	require.Len(t, h.items, 1)
	require.Equal(t, "wecom_drive:ok", h.items[0].ExternalID)
	require.Equal(t, 1, h.saved)
	require.Len(t, cur.ConnectorCursor, 1)
	items, _, err := c.FetchIncremental(t.Context(), cfg, cur)
	require.NoError(t, err)
	require.Len(t, items, 2)
	require.Equal(t, "plain", string(items[0].Content))
	require.Contains(t, items[1].Metadata["error"], "401")
	h.reject = errors.New("quota exhausted")
	_, err = c.FetchStream(t.Context(), cfg, nil, h)
	require.ErrorIs(t, err, h.reject)
}

func TestPickerLabelsDoNotChangeScope(t *testing.T) {
	c := mockDrive(t, func(endpoint string, p map[string]any) any {
		switch endpoint {
		case "/disk/files/list":
			switch p["folder_id"] {
			case "s":
				return map[string]any{"files": []diskItem{
					{ID: "team", Name: "研发", Type: "folder", FolderID: "s"},
				}}
			case "team":
				return map[string]any{"files": []diskItem{
					{ID: "a", Name: "Readme.txt", Type: "file", FolderID: "team"},
				}}
			}
		case "/disk/files/get":
			require.Equal(t, "b", p["file_id"])
			return map[string]any{"file": diskItem{ID: "b", Name: "New.txt", Type: "file", Path: "项目/New.txt"}}
		case "/disk/files/download":
			return map[string]any{"file_content": "content"}
		}
		t.Fatalf("unexpected request %s %v", endpoint, p)
		return nil
	})
	cfg := config("space:s", "file:b")
	cfg.Settings = map[string]any{"wecom_names": map[string]any{
		"space:s":      map[string]any{"name": "团队"},
		"file:b":       map[string]any{"name": "Old.txt", "path": "old/path"},
		"folder:other": map[string]any{"name": "not selected"},
	}}
	items, err := c.FetchAll(t.Context(), cfg, cfg.ResourceIDs)
	require.NoError(t, err)
	require.Len(t, items, 2)
	require.Equal(t, "团队/研发/Readme.txt", items[0].FileName)
	require.Equal(t, "项目/New.txt", items[1].FileName)
}

func TestTemporaryFolderErrorRetainsFileFingerprint(t *testing.T) {
	denied := false
	c := mockDrive(t, func(endpoint string, p map[string]any) any {
		switch endpoint {
		case "/disk/files/list":
			if denied && p["folder_id"] == "a" {
				return map[string]any{"error": map[string]any{"code": 403}}
			}
			id := p["folder_id"].(string)
			return map[string]any{"files": []diskItem{{
				ID: "file-" + id, Type: "file", Name: "doc.txt", FolderID: id, Updated: "2026-01-02 03:04:05",
			}}}
		case "/disk/files/download":
			return map[string]string{"file_content": "content"}
		}
		t.Fatal(endpoint)
		return nil
	})
	cfg := config("folder:a", "folder:b")
	_, cursor, err := c.FetchIncremental(t.Context(), cfg, nil)
	require.NoError(t, err)
	require.Len(t, cursor.ConnectorCursor, 2)
	denied = true
	failed, partial, err := c.FetchIncremental(t.Context(), cfg, cursor)
	require.NoError(t, err)
	require.Len(t, failed, 1)
	require.Contains(t, failed[0].Metadata["error"], "403")
	denied = false
	retry, _, err := c.FetchIncremental(t.Context(), cfg, partial)
	require.NoError(t, err)
	require.Empty(t, retry)
}
