package gitlab

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// A branch can move immediately after its head is resolved. Every tree page
// and raw blob in this round must come from the recorded commit, while item
// identities continue to describe the tracked branch rather than that commit.
func TestSyncReadsRecordedRevision(t *testing.T) {
	for _, mode := range []string{"incremental", "stream"} {
		for _, scenario := range []string{"initial", "changed", "expanded-unchanged", "expanded-changed"} {
			t.Run(mode+"/"+scenario, func(t *testing.T) {
				allowLocalGitLabServer(t)
				file := "README.md"
				expanded := scenario == "expanded-unchanged" || scenario == "expanded-changed"
				if expanded {
					file = "added/README.md"
				}
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					switch r.URL.Path {
					case "/api/v4/projects/1":
						_, _ = fmt.Fprint(w, `{"id":1,"name":"docs","path_with_namespace":"group/docs",
"default_branch":"main","web_url":"https://gitlab.example/group/docs"}`)
					case "/api/v4/projects/1/repository/commits/main":
						_, _ = fmt.Fprint(w, `{"id":"snapshot-a"}`)
					case "/api/v4/projects/1/repository/tree":
						if r.URL.Query().Get("ref") != "snapshot-a" {
							// main advanced to B, which has a different set of files.
							_, _ = fmt.Fprint(w, `[{"type":"blob","path":"new-at-b.md","name":"new-at-b.md"}]`)
						} else {
							_, _ = fmt.Fprintf(w, `[{"type":"blob","path":%q,"name":"README.md"}]`, file)
						}
					case "/api/v4/projects/1/repository/compare":
						if scenario == "expanded-unchanged" {
							t.Error("an unchanged head should not be compared")
						}
						if r.URL.Query().Get("to") != "snapshot-a" {
							t.Error("compare did not use the recorded head")
						}
						_, _ = fmt.Fprintf(w, `{"diffs":[{"old_path":%q,"new_path":%q}]}`, file, file)
					case "/api/v4/projects/1/repository/files/" + file + "/raw":
						if r.URL.Query().Get("ref") == "snapshot-a" {
							_, _ = fmt.Fprint(w, "content at A")
						} else {
							_, _ = fmt.Fprint(w, "content at B")
						}
					case "/api/v4/projects/1/repository/files/new-at-b.md/raw":
						_, _ = fmt.Fprint(w, "new content at B")
					default:
						http.NotFound(w, r)
					}
				}))
				defer server.Close()
				selection := map[string]interface{}{"project_id": "1", "ref": "main"}
				if expanded {
					selection["paths"] = []interface{}{"old", "added"}
				}
				cfg := &types.DataSourceConfig{
					Credentials: map[string]interface{}{"base_url": server.URL, "access_token": "token"},
					Settings:    map[string]interface{}{"projects": []interface{}{selection}},
				}
				var old *types.SyncCursor
				if scenario != "initial" {
					previous := "previous"
					var previousPaths []string
					if expanded {
						previousPaths = []string{"old"}
					}
					if scenario == "expanded-unchanged" {
						previous = "snapshot-a"
					}
					old = gitLabCursor(cursor{
						Projects: map[string]string{"1": previous},
						Paths:    map[string][]string{"1": previousPaths},
					})
				}
				var items []types.FetchedItem
				var next *types.SyncCursor
				var err error
				if mode == "incremental" {
					items, next, err = NewConnector().FetchIncremental(context.Background(), cfg, old)
				} else {
					recorder := &gitLabStreamRecorder{}
					next, err = NewConnector().FetchStream(context.Background(), cfg, old, recorder)
					items = recorder.items
					require.Len(t, recorder.checkpoints, 1)
				}
				require.NoError(t, err)
				require.Len(t, items, 1)
				require.Equal(t, file, items[0].Metadata["gitlab_path"])
				require.Equal(t, []byte("content at A"), items[0].Content)
				require.Equal(t, "main", items[0].Metadata["gitlab_ref"])
				require.Equal(t, "docs-main/"+file, items[0].FileName)
				require.Equal(t, "gitlab:"+server.URL+"/api/v4:1:main:"+file, items[0].ExternalID)
				require.Equal(t, "https://gitlab.example/group/docs/-/blob/main/"+file,
					items[0].Metadata["gitlab_url"])
				require.Equal(t, "snapshot-a", next.ConnectorCursor["projects"].(map[string]string)["1"])
			})
		}
	}
}
