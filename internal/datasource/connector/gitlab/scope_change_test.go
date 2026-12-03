package gitlab

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"github.com/xuri/excelize/v2"
)

func TestGitLabExpandedScopeImportsUnchangedFiles(t *testing.T) {
	for _, mode := range []string{"incremental", "stream"} {
		t.Run(mode, func(t *testing.T) {
			allowLocalGitLabServer(t)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/v4/projects/1":
					_, _ = fmt.Fprint(w, `{"id":1,"name":"docs","default_branch":"main"}`)
				case "/api/v4/projects/1/repository/commits/main":
					_, _ = fmt.Fprint(w, `{"id":"unchanged"}`)
				case "/api/v4/projects/1/repository/tree":
					p := r.URL.Query().Get("path")
					_, _ = fmt.Fprintf(w, `[{"type":"blob","path":%q}]`, p+"/guide.md")
				default:
					_, _ = fmt.Fprint(w, "# guide")
				}
			}))
			defer server.Close()
			cfg := &types.DataSourceConfig{
				Credentials: map[string]interface{}{"base_url": server.URL, "access_token": "token"},
				Settings: map[string]interface{}{"projects": []interface{}{
					map[string]interface{}{"project_id": "1", "ref": "main", "paths": []interface{}{"old"}},
				}},
			}
			fetch := func(old *types.SyncCursor) ([]types.FetchedItem, *types.SyncCursor) {
				if mode == "stream" {
					h := &gitLabStreamRecorder{}
					next, err := NewConnector().FetchStream(context.Background(), cfg, old, h)
					require.NoError(t, err)
					return h.items, next
				}
				items, next, err := NewConnector().FetchIncremental(context.Background(), cfg, old)
				require.NoError(t, err)
				return items, next
			}
			items, next := fetch(nil)
			require.Len(t, items, 1)
			proj := cfg.Settings["projects"].([]interface{})[0].(map[string]interface{})
			proj["paths"] = []interface{}{"old", "added"}
			items, _ = fetch(next)
			found := false
			for _, item := range items {
				found = found || item.Metadata["gitlab_path"] == "added/guide.md"
			}
			require.True(t, found, "newly selected unchanged files must be imported")
		})
	}
}

// TestGitLabExpandedScopeWithNewCommitImportsAddedAndChangedOnce verifies that
// expanding paths in the same sync window as a new commit imports existing
// untouched files under the newly selected root, emits diff changes and
// deletions, and does not duplicate files touched in the newly added root.
func TestGitLabExpandedScopeWithNewCommitImportsAddedAndChangedOnce(t *testing.T) {
	for _, mode := range []string{"incremental", "stream"} {
		t.Run(mode, func(t *testing.T) {
			allowLocalGitLabServer(t)
			head := "c1"
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/v4/projects/1":
					_, _ = fmt.Fprint(w, `{"id":1,"name":"docs","default_branch":"main"}`)
				case "/api/v4/projects/1/repository/commits/main":
					_, _ = fmt.Fprintf(w, `{"id":%q}`, head)
				case "/api/v4/projects/1/repository/compare":
					_, _ = fmt.Fprint(w, `{"diffs":[
						{"old_path":"old/removed.md","new_path":"old/removed.md","deleted_file":true},
						{"old_path":"old/updated.md","new_path":"old/updated.md"},
						{"old_path":"added/touched.md","new_path":"added/touched.md"}
					]}`)
				case "/api/v4/projects/1/repository/tree":
					switch r.URL.Query().Get("path") {
					case "old":
						_, _ = fmt.Fprint(w, `[{"type":"blob","path":"old/updated.md"}]`)
					case "added":
						_, _ = fmt.Fprint(w, `[
							{"type":"blob","path":"added/touched.md"},
							{"type":"blob","path":"added/existing.md"}
						]`)
					default:
						http.NotFound(w, r)
					}
				default:
					_, _ = fmt.Fprint(w, "# content")
				}
			}))
			defer server.Close()

			proj := map[string]interface{}{
				"project_id": "1",
				"ref":        "main",
				"paths":      []interface{}{"old"},
			}
			cfg := &types.DataSourceConfig{
				Credentials: map[string]interface{}{"base_url": server.URL, "access_token": "token"},
				Settings:    map[string]interface{}{"projects": []interface{}{proj}},
			}
			fetch := func(old *types.SyncCursor) ([]types.FetchedItem, *types.SyncCursor) {
				if mode == "stream" {
					h := &gitLabStreamRecorder{}
					next, err := NewConnector().FetchStream(context.Background(), cfg, old, h)
					require.NoError(t, err)
					return h.items, next
				}
				items, next, err := NewConnector().FetchIncremental(context.Background(), cfg, old)
				require.NoError(t, err)
				return items, next
			}

			items, cursor1 := fetch(nil)
			require.Len(t, items, 1)

			// Advance HEAD and expand directory selection before the next sync.
			head = "c2"
			proj["paths"] = []interface{}{"old", "added"}
			items, cursor2 := fetch(cursor1)

			seen := map[string]int{}
			deleted := map[string]bool{}
			for _, item := range items {
				p := item.Metadata["gitlab_path"]
				if item.IsDeleted {
					deleted[p] = true
				} else {
					seen[p]++
				}
			}
			require.True(t, deleted["old/removed.md"], "deleted file in previous scope must be emitted")
			require.Equal(t, 1, seen["old/updated.md"], "updated file in previous scope must be emitted once")
			require.Equal(t, 1, seen["added/touched.md"], "touched file in added scope must not be duplicated")
			require.Equal(t, 1, seen["added/existing.md"], "untouched file in added scope must be imported")
			require.Len(t, seen, 3)

			// A third sync with unchanged commit and scope must emit nothing.
			items, _ = fetch(cursor2)
			require.Empty(t, items, "unchanged commit and scope must remain incremental")
		})
	}
}

// TestGitLabWidenedScopeToWholeRepoImportsRootAndKeepsDeletions verifies that
// widening from specific paths to the whole repository imports root files,
// keeps deletions from the commit diff, and records whole-repo coverage.
func TestGitLabWidenedScopeToWholeRepoImportsRootAndKeepsDeletions(t *testing.T) {
	for _, mode := range []string{"incremental", "stream"} {
		t.Run(mode, func(t *testing.T) {
			allowLocalGitLabServer(t)
			head := "c1"
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/v4/projects/1":
					_, _ = fmt.Fprint(w, `{"id":1,"name":"docs","default_branch":"main"}`)
				case "/api/v4/projects/1/repository/commits/main":
					_, _ = fmt.Fprintf(w, `{"id":%q}`, head)
				case "/api/v4/projects/1/repository/compare":
					_, _ = fmt.Fprint(w, `{"diffs":[
						{"old_path":"old/removed.md","new_path":"old/removed.md","deleted_file":true},
						{"old_path":"old/guide.md","new_path":"old/guide.md"}
					]}`)
				case "/api/v4/projects/1/repository/tree":
					switch r.URL.Query().Get("path") {
					case "old":
						_, _ = fmt.Fprint(w, `[{"type":"blob","path":"old/guide.md"}]`)
					case "":
						_, _ = fmt.Fprint(w, `[
							{"type":"blob","path":"README.md"},
							{"type":"blob","path":"old/guide.md"}
						]`)
					default:
						http.NotFound(w, r)
					}
				default:
					_, _ = fmt.Fprint(w, "# content")
				}
			}))
			defer server.Close()

			proj := map[string]interface{}{
				"project_id": "1",
				"ref":        "main",
				"paths":      []interface{}{"old"},
			}
			cfg := &types.DataSourceConfig{
				Credentials: map[string]interface{}{"base_url": server.URL, "access_token": "token"},
				Settings:    map[string]interface{}{"projects": []interface{}{proj}},
			}
			fetch := func(old *types.SyncCursor) ([]types.FetchedItem, *types.SyncCursor) {
				if mode == "stream" {
					h := &gitLabStreamRecorder{}
					next, err := NewConnector().FetchStream(context.Background(), cfg, old, h)
					require.NoError(t, err)
					return h.items, next
				}
				items, next, err := NewConnector().FetchIncremental(context.Background(), cfg, old)
				require.NoError(t, err)
				return items, next
			}

			items, cursor1 := fetch(nil)
			require.Len(t, items, 1)

			// Widen to whole repository while a new commit deletes old/removed.md.
			head = "c2"
			proj["paths"] = []interface{}{}
			items, cursor2 := fetch(cursor1)

			seen := map[string]int{}
			deleted := map[string]bool{}
			for _, item := range items {
				p := item.Metadata["gitlab_path"]
				if item.IsDeleted {
					deleted[p] = true
				} else {
					seen[p]++
				}
			}
			require.True(t, deleted["old/removed.md"])
			require.Equal(t, 1, seen["README.md"])
			require.Equal(t, 1, seen["old/guide.md"])
			require.Len(t, seen, 2)

			items, _ = fetch(cursor2)
			require.Empty(t, items, "whole-repo cursor must cover future unchanged syncs")
		})
	}
}

// TestGitLabLegacyCursorWithoutPathsReimportsOnce pins the upgrade path:
// cursors written before paths were recorded carry no scope information,
// so the next sync re-imports the current selection once (upsert by
// ExternalID) and records the scope; the sync after that is incremental.
func TestGitLabLegacyCursorWithoutPathsReimportsOnce(t *testing.T) {
	allowLocalGitLabServer(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v4/projects/1":
			_, _ = fmt.Fprint(w, `{"id":1,"name":"docs","default_branch":"main"}`)
		case "/api/v4/projects/1/repository/commits/main":
			_, _ = fmt.Fprint(w, `{"id":"unchanged"}`)
		case "/api/v4/projects/1/repository/tree":
			p := r.URL.Query().Get("path")
			_, _ = fmt.Fprintf(w, `[{"type":"blob","path":%q}]`, p+"/guide.md")
		default:
			_, _ = fmt.Fprint(w, "# guide")
		}
	}))
	defer server.Close()
	cfg := &types.DataSourceConfig{
		Credentials: map[string]interface{}{"base_url": server.URL, "access_token": "token"},
		Settings: map[string]interface{}{"projects": []interface{}{
			map[string]interface{}{"project_id": "1", "ref": "main", "paths": []interface{}{"old"}},
		}},
	}
	legacy := &types.SyncCursor{ConnectorCursor: map[string]interface{}{
		"projects": map[string]interface{}{"1": "unchanged"},
	}}
	items, next, err := NewConnector().FetchIncremental(context.Background(), cfg, legacy)
	require.NoError(t, err)
	require.Len(t, items, 1, "legacy cursor must re-import the current selection once")
	items, _, err = NewConnector().FetchIncremental(context.Background(), cfg, next)
	require.NoError(t, err)
	require.Empty(t, items, "selection unchanged after scope was recorded")
}

func TestGitLabDocumentTypeChangeAtSameCommit(t *testing.T) {
	allowLocalGitLabServer(t)
	workbook := testPolicyWorkbook(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/projects/1":
			fmt.Fprint(w, `{"id":1,"name":"docs","default_branch":"main"}`)
		case "/api/v4/projects/1/repository/commits/main":
			fmt.Fprint(w, `{"id":"unchanged"}`)
		case "/api/v4/projects/1/repository/tree":
			fmt.Fprint(w, `[{"type":"blob","path":"tables/a.xlsx"}]`)
		case "/api/v4/projects/1/repository/files/tables/a.xlsx/raw":
			_, _ = w.Write(workbook)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	for _, mode := range []string{"incremental", "stream"} {
		t.Run(mode, func(t *testing.T) {
			project := map[string]any{"project_id": "1"}
			cfg := &types.DataSourceConfig{
				Credentials: map[string]any{"base_url": server.URL, "access_token": "token"},
				Settings:    map[string]any{"projects": []any{project}},
			}
			fetch := func(old *types.SyncCursor) ([]types.FetchedItem, *types.SyncCursor) {
				if mode == "stream" {
					h := &gitLabStreamRecorder{}
					next, err := NewConnector().FetchStream(context.Background(), cfg, old, h)
					require.NoError(t, err)
					return h.items, next
				}
				items, next, err := NewConnector().FetchIncremental(context.Background(), cfg, old)
				require.NoError(t, err)
				return items, next
			}
			items, cursor := fetch(nil)
			require.Len(t, items, 1)
			original := items[0]
			require.NotContains(t, original.Metadata, types.MetaKeyGitLabDocumentType)
			project["path_types"] = map[string]any{"tables": "config"}
			items, cursor = fetch(cursor)
			require.Len(t, items, 1)
			require.Equal(t, original.ExternalID, items[0].ExternalID)
			require.True(t, bytes.Equal(workbook, items[0].Content), "workbook bytes changed")
			require.Equal(t, "config", items[0].Metadata[types.MetaKeyGitLabDocumentType])
			require.True(t, items[0].RetryOnFailure)
			items, cursor = fetch(cursor)
			require.Len(t, items, 0)
			delete(project, "path_types")
			items, cursor = fetch(cursor)
			require.Len(t, items, 1)
			require.Equal(t, original, items[0])
			items, _ = fetch(cursor)
			require.Empty(t, items)
		})
	}
}

func TestGitLabConfigKeysTravelWithConfigWorkbook(t *testing.T) {
	allowLocalGitLabServer(t)
	workbook := testPolicyWorkbook(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/projects/1":
			fmt.Fprint(w, `{"id":1,"name":"docs","default_branch":"main"}`)
		case "/api/v4/projects/1/repository/commits/main":
			fmt.Fprint(w, `{"id":"c1"}`)
		case "/api/v4/projects/1/repository/tree":
			fmt.Fprint(w, `[{"type":"blob","path":"tables/a.xlsx"}]`)
		case "/api/v4/projects/1/repository/files/tables/a.xlsx/raw":
			_, _ = w.Write(workbook)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	cfg := &types.DataSourceConfig{
		Credentials: map[string]interface{}{"base_url": server.URL, "access_token": "token"},
		Settings: map[string]interface{}{"projects": []interface{}{map[string]interface{}{
			"project_id": "1", "path_types": map[string]interface{}{"tables": "config"},
			"config_keys": map[string]interface{}{"tables/a.xlsx": map[string]interface{}{"Sheet1": []interface{}{"角色ID"}}},
		}}},
	}
	h := &gitLabStreamRecorder{}
	_, err := NewConnector().FetchStream(context.Background(), cfg, nil, h)
	require.NoError(t, err)
	require.Len(t, h.items, 1)
	require.Equal(t, `{"Sheet1":["角色ID"]}`, h.items[0].Metadata[types.MetaKeyGitLabConfigKeys])
	require.True(t, h.items[0].RetryOnFailure)
}

func testPolicyWorkbook(t *testing.T) []byte {
	t.Helper()
	if path := os.Getenv("WEKNORA_POLICY_TEST_XLSX"); path != "" {
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		return data
	}
	f := excelize.NewFile()
	t.Cleanup(func() { require.NoError(t, f.Close()) })
	require.NoError(t, f.SetCellStr("Sheet1", "A1", "角色ID"))
	require.NoError(t, f.SetCellInt("Sheet1", "A2", 1234))
	data, err := f.WriteToBuffer()
	require.NoError(t, err)
	return data.Bytes()
}

func TestGitLabDocumentTypeChangeScansOnlyAffectedPaths(t *testing.T) {
	allowLocalGitLabServer(t)
	var registrations, reqs, pricing []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v4/projects/1":
			_, _ = fmt.Fprint(w, `{"id":1,"name":"docs","default_branch":"main"}`)
		case "/api/v4/projects/1/repository/commits/main":
			_, _ = fmt.Fprint(w, `{"id":"unchanged"}`)
		case "/api/v4/projects/1/repository/tree":
			switch r.URL.Query().Get("path") {
			case "registrations":
				registrations = append(registrations, "registrations")
				_, _ = fmt.Fprint(w, `[{"type":"blob","path":"registrations/a.xlsx"}]`)
			case "pricing":
				pricing = append(pricing, "pricing")
				_, _ = fmt.Fprint(w, `[{"type":"blob","path":"pricing/b.xlsx"}]`)
			case "requests":
				reqs = append(reqs, "requests")
				_, _ = fmt.Fprint(w, `[{"type":"blob","path":"requests/c.xlsx"}]`)
			case "":
				_, _ = fmt.Fprint(w, `[
					{"type":"tree","path":"registrations"},
					{"type":"tree","path":"pricing"},
					{"type":"tree","path":"requests"}
				]`)
			case "registrations/a.xlsx", "pricing/b.xlsx", "requests/c.xlsx":
			default:
				http.NotFound(w, r)
			}
		default:
			_, _ = fmt.Fprint(w, "workbook")
		}
	}))
	defer server.Close()

	for _, mode := range []string{"incremental", "stream"} {
		t.Run(mode, func(t *testing.T) {
			registrations, reqs, pricing = nil, nil, nil
			project := map[string]any{
				"project_id": "1",
				"ref":        "main",
				"paths":      []any{"registrations", "pricing", "requests"},
			}
			cfg := &types.DataSourceConfig{
				Credentials: map[string]any{"base_url": server.URL, "access_token": "token"},
				Settings:    map[string]any{"projects": []any{project}},
			}
			fetch := func(old *types.SyncCursor) ([]types.FetchedItem, *types.SyncCursor) {
				if mode == "stream" {
					h := &gitLabStreamRecorder{}
					next, err := NewConnector().FetchStream(context.Background(), cfg, old, h)
					require.NoError(t, err)
					return h.items, next
				}
				items, next, err := NewConnector().FetchIncremental(context.Background(), cfg, old)
				require.NoError(t, err)
				return items, next
			}
			cursor := &types.SyncCursor{ConnectorCursor: map[string]any{
				"projects": map[string]string{"1": "unchanged"},
				"paths":    map[string][]string{"1": {"pricing", "registrations", "requests"}},
			}}

			registrations, reqs, pricing = nil, nil, nil
			project["path_types"] = map[string]any{"pricing": "config", "registrations": "requirement", "requests": "requirement"}
			items, _ := fetch(cursor)
			require.Len(t, items, 1)
			require.Equal(t, "pricing/b.xlsx", items[0].Metadata["gitlab_path"])
			require.Empty(t, registrations, "unchanged sibling roots must not be rescanned")
			require.Empty(t, reqs, "unchanged sibling roots must not be rescanned")
			require.Equal(t, []string{"pricing"}, pricing, "only the type-changed root must be rescanned")
		})
	}
}
