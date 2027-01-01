package gitlab

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestGitLabRefChangeImportsUnchangedFiles(t *testing.T) {
	for _, mode := range []string{"incremental", "stream"} {
		t.Run(mode, func(t *testing.T) {
			allowLocalGitLabServer(t)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/v4/projects/1":
					_, _ = fmt.Fprint(w, `{"id":1,"name":"docs","default_branch":"main"}`)
				case "/api/v4/projects/1/repository/commits/main", "/api/v4/projects/1/repository/commits/release":
					_, _ = fmt.Fprint(w, `{"id":"same-sha"}`)
				case "/api/v4/projects/1/repository/tree":
					_, _ = fmt.Fprint(w, `[{"type":"blob","path":"README.md"}]`)
				case "/api/v4/projects/1/repository/files/README.md/raw":
					_, _ = fmt.Fprint(w, "# guide")
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()

			project := map[string]any{"project_id": "1", "ref": "main"}
			cfg := &types.DataSourceConfig{
				Credentials: map[string]any{"base_url": server.URL, "access_token": "token"},
				Settings:    map[string]any{"projects": []any{project}},
			}
			fetch := func(old *types.SyncCursor) ([]types.FetchedItem, *types.SyncCursor) {
				if mode == "stream" {
					handler := &gitLabStreamRecorder{}
					next, err := NewConnector().FetchStream(t.Context(), cfg, old, handler)
					require.NoError(t, err)
					return handler.items, next
				}
				items, next, err := NewConnector().FetchIncremental(t.Context(), cfg, old)
				require.NoError(t, err)
				return items, next
			}

			items, next := fetch(nil)
			require.Len(t, items, 1)
			require.Contains(t, items[0].ExternalID, ":main:README.md")
			project["ref"] = "release"
			items, next = fetch(next)
			require.Len(t, items, 1)
			require.Contains(t, items[0].ExternalID, ":release:README.md")
			require.Equal(t, "docs-release/README.md", items[0].FileName)

			items, _ = fetch(next)
			require.Empty(t, items)

			legacy := &types.SyncCursor{ConnectorCursor: map[string]any{
				"projects": next.ConnectorCursor["projects"],
				"paths":    next.ConnectorCursor["paths"],
			}}
			items, migrated := fetch(legacy)
			require.Len(t, items, 1)
			require.Contains(t, items[0].ExternalID, ":release:README.md")

			items, _ = fetch(migrated)
			require.Empty(t, items)
		})
	}
}
