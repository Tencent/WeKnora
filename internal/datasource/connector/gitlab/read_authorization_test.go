package gitlab

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestGitLabLiveReadAuthorization(t *testing.T) {
	allowLocalGitLabServer(t)
	for _, status := range []int{200, 302, 401, 403, 404, 429, 500, 503} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, "test-token", r.Header.Get("PRIVATE-TOKEN"))
				switch r.URL.Path {
				case "/api/v4/user":
					_, _ = fmt.Fprint(w, `{"id":7,"state":"active"}`)
				case "/api/v4/projects/1317":
					_, _ = fmt.Fprint(w, `{"id":1317,"default_branch":"master"}`)
				default:
					require.Equal(t, http.MethodHead, r.Method)
					if status == http.StatusFound {
						w.Header().Set("Location", "/login")
					}
					w.WriteHeader(status)
				}
			}))
			defer server.Close()
			config := &types.DataSourceConfig{
				Type:        "gitlab",
				Credentials: map[string]interface{}{"base_url": server.URL, "access_token": "test-token"},
				Settings: map[string]interface{}{
					"projects": []interface{}{
						map[string]interface{}{"project_id": "1317", "ref": "master", "paths": []interface{}{"docs"}},
					},
				},
			}
			err := VerifyReadAccess(
				t.Context(),
				config,
				[]ReadTarget{{ProjectID: "1317", Ref: "master", Path: "docs/readme.md"}},
			)
			if status == 200 {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
			require.Error(
				t,
				VerifyReadAccess(
					t.Context(),
					config,
					[]ReadTarget{{ProjectID: "1317", Ref: "master", Path: "private/readme.md"}},
				),
			)
		})
	}
}
