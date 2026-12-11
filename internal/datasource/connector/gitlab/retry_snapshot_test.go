package gitlab

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type durableRetryRecorder struct {
	gitLabStreamRecorder
	failures []types.GitLabItemFailure
	emitErr  error
	waiting  int
}

func (h *durableRetryRecorder) PendingGitLabFiles(context.Context, string, string) ([]types.GitLabItemFailure, error) {
	return h.failures, nil
}

func (h *durableRetryRecorder) Emit(ctx context.Context, item types.FetchedItem) error {
	if h.emitErr != nil {
		return h.emitErr
	}
	return h.gitLabStreamRecorder.Emit(ctx, item)
}

func (h *durableRetryRecorder) ObserveDocument(_, _, disposition string) {
	if disposition == "gitlab_retry_wait" {
		h.waiting++
	}
}

// A durable item must be revisited even when the project cursor already equals
// HEAD. Changed content can recover; a missing or newly forbidden file cannot
// be resurrected by its old retry receipt.
func TestGitLabRetryUsesCurrentSnapshotWithoutReplayingUnchangedAcceptedItems(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		count   int
		future  bool
		same    bool
		reject  bool
		emitted int
		waiting int
		failed  bool
	}{
		{name: "pending after restart", status: 200, emitted: 1},
		{name: "bounded unchanged failure", status: 200, count: 5, same: true, waiting: 1},
		{name: "changed source recovers exhausted failure", status: 200, count: 5, emitted: 1},
		{name: "retry deadline retained", status: 200, future: true, waiting: 1},
		{name: "deleted or inaccessible stays unresolved", status: 404, waiting: 1},
		{name: "revoked authorization", status: 403, failed: true},
		{name: "failed admission cannot checkpoint", status: 200, reject: true, failed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			allowLocalGitLabServer(t)
			rawReads := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v4/projects/1":
					_, _ = fmt.Fprint(w, `{"id":1,"name":"docs","default_branch":"main"}`)
				case "/api/v4/projects/1/repository/commits/main":
					_, _ = fmt.Fprint(w, `{"id":"current"}`)
				default:
					if strings.Contains(r.URL.Path, "/repository/files/") {
						require.Equal(t, "current", r.URL.Query().Get("ref"))
						rawReads++
						w.WriteHeader(tc.status)
						if tc.status == 200 {
							_, _ = fmt.Fprint(w, "current source")
						}
						return
					}
					t.Errorf("quiet incremental sync unexpectedly listed/replayed items: %s", r.URL.Path)
					http.Error(w, "unexpected request", 500)
				}
			}))
			defer server.Close()
			config := &types.DataSourceConfig{
				Credentials: map[string]interface{}{"base_url": server.URL, "access_token": "synthetic"},
				Settings: map[string]interface{}{"projects": []interface{}{
					map[string]interface{}{"project_id": "1", "ref": "main", "paths": []interface{}{"docs"}},
				}},
			}
			failure := types.GitLabItemFailure{
				ProjectID: "1", Ref: "main", Path: "docs/pending.md", CommitSHA: "current", RetryCount: tc.count,
			}
			if tc.same {
				sum := sha256.Sum256([]byte("current source"))
				failure.ContentSHA256 = hex.EncodeToString(sum[:])
			}
			if tc.future {
				failure.NextRetryAt = time.Now().Add(time.Hour)
			}
			handler := &durableRetryRecorder{failures: []types.GitLabItemFailure{failure}}
			if tc.reject {
				handler.emitErr = errors.New("compensation persistence unavailable")
			}
			old := gitLabCursor(cursor{Projects: map[string]string{"1": "current"}})
			_, err := NewConnector().FetchStream(t.Context(), config, old, handler)
			if tc.failed {
				require.Error(t, err)
				require.Empty(t, handler.checkpoints)
			} else {
				require.NoError(t, err)
				require.Len(t, handler.checkpoints, 1)
			}
			require.Len(t, handler.items, tc.emitted)
			require.Equal(t, tc.waiting, handler.waiting)
			require.Positive(t, rawReads)
			for _, item := range handler.items {
				require.False(t, item.IsDeleted)
				require.Equal(t, "current", item.Metadata["gitlab_commit_sha"])
				require.Equal(t, "docs/pending.md", item.Metadata["gitlab_path"])
			}
		})
	}
}
