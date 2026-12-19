package sharepoint

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type deletionHandler struct {
	collector
	err error
}

func (h *deletionHandler) Emit(ctx context.Context, doc types.FetchedItem) error {
	h.items = append(h.items, doc)
	return h.err
}

func TestSharePointDeletionDelta(t *testing.T) {
	t.Setenv("SYSTEM_AES_KEY", strings.Repeat("a", 32))
	const base = graph + "/drives/d/root/delta"
	const removed = `{"id":"f","deleted":{}}`
	const restored = `{"id":"f","file":{},"name":"doc.pdf","parentReference":{"driveId":"d","id":"root"}}`
	const root = `{"id":"root","name":"root","folder":{},"parentReference":{"driveId":"d"}}`
	for _, tc := range []struct {
		name, epoch, first, last string
		emitErr                  error
		wantDeletes, wantVisits  int
	}{
		{"disabled", "", removed, "", nil, 0, 0},
		{"reenabled", "new", removed, "", nil, 0, 0},
		{"delete", "enabled", restored, removed, nil, 1, 0},
		{"restored", "enabled", removed, restored, nil, 0, 1},
		{"already gone", "enabled", removed, "", datasource.ErrItemSkipped, 1, 0},
		{"failed", "enabled", removed, "", errors.New("delete failed"), 1, 0},
		{"unknown", "enabled", `{"id":"other","deleted":{}}`, "", nil, 0, 0},
		{"folder", "enabled", `{"id":"f","folder":{},"deleted":{}}`, "", nil, 0, 0},
		{"remote", "enabled", `{"id":"f","remoteItem":{},"deleted":{}}`, "", nil, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			c := &client{scope: "site", http: &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
				switch req.URL.RawQuery {
				case "":
					return testResponse(200, `{"value":[],"@odata.deltaLink":"`+base+`?token=old"}`), nil
				case "token=old":
					return testResponse(200, fmt.Sprintf(`{"value":[%s],"@odata.nextLink":"%s?page=2"}`, tc.first, base)), nil
				case "page=2":
					last := root
					if tc.last != "" {
						last += "," + tc.last
					}
					return testResponse(200, fmt.Sprintf(`{"value":[%s],"@odata.deltaLink":"%s?token=new"}`, last, base)), nil
				}
				t.Fatal(req.URL.Path)
				return nil, nil
			})}}
			cfg := &types.DataSourceConfig{SharePointDeletionEpoch: "enabled"}
			cur := &types.SyncCursor{ConnectorCursor: map[string]any{}}
			h := &deletionHandler{err: tc.emitErr}
			run := &syncRun{cursor: cur, handler: h}
			visits := 0
			visit := func(x item, dirs []string) error { visits++; return nil }
			require.NoError(t, c.delta(ctx, "d", cfg, run, visit))
			key := digest("site", "d", "f")
			cur.ConnectorCursor[key] = "accepted"
			old := cur.ConnectorCursor["delta:d"]
			cfg.SharePointDeletionEpoch = tc.epoch
			err := c.delta(ctx, "d", cfg, run, visit)
			require.Len(t, h.items, tc.wantDeletes)
			require.Equal(t, tc.wantVisits, visits)
			if tc.wantDeletes > 0 {
				require.Equal(t, types.FetchedItem{ExternalID: key, SourceResourceID: "d", IsDeleted: true, RetryOnFailure: true}, h.items[0])
			}
			if tc.emitErr != nil && !errors.Is(tc.emitErr, datasource.ErrItemSkipped) {
				require.ErrorIs(t, err, tc.emitErr)
				require.Equal(t, old, cur.ConnectorCursor["delta:d"])
				require.Contains(t, cur.ConnectorCursor, key)
				return
			}
			require.NoError(t, err)
			require.NotEqual(t, old, cur.ConnectorCursor["delta:d"])
			if tc.last == removed || (tc.first == removed && tc.last == "") {
				require.NotContains(t, cur.ConnectorCursor, key)
			} else {
				require.Contains(t, cur.ConnectorCursor, key)
			}
		})
	}
}

func TestSharePointIncompleteDeltaCannotDelete(t *testing.T) {
	t.Setenv("SYSTEM_AES_KEY", strings.Repeat("a", 32))
	const base = graph + "/drives/d/root/delta"
	for _, status := range []int{http.StatusForbidden, http.StatusGone} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			ctx := context.Background()
			c := &client{scope: "site", http: &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
				switch req.URL.RawQuery {
				case "":
					return testResponse(200, `{"value":[],"@odata.deltaLink":"`+base+`?token=start"}`), nil
				case "token=start":
					return testResponse(200, `{"value":[{"id":"f","deleted":{}}],"@odata.nextLink":"`+base+`?page=2"}`), nil
				default:
					return testResponse(status, "{}"), nil
				}
			})}}
			cfg := &types.DataSourceConfig{SharePointDeletionEpoch: "enabled"}
			cur := &types.SyncCursor{ConnectorCursor: map[string]any{}}
			h := &collector{}
			run := &syncRun{cursor: cur, handler: h}
			visit := func(item, []string) error { return nil }
			require.NoError(t, c.delta(ctx, "d", cfg, run, visit))
			key := digest("site", "d", "f")
			cur.ConnectorCursor[key] = "accepted"
			err := c.delta(ctx, "d", cfg, run, visit)
			if status == http.StatusGone {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
			require.Empty(t, h.items)
			require.Contains(t, cur.ConnectorCursor, key)
		})
	}
}
