package sharepoint

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestSharePointMissingChildDoesNotCancelSibling(t *testing.T) {
	run := batchRun(3, func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/v1.0/drives/d/items/root/children":
			return testResponse(200, `{"value":[
				{"id":"early","name":"early","folder":{},"parentReference":{"id":"root","driveId":"d"}},
				{"id":"gone","name":"old","folder":{},"parentReference":{"id":"root","driveId":"d"}},
				{"id":"ok","name":"new","folder":{},"parentReference":{"id":"root","driveId":"d"}}
			]}`), nil
		case "/v1.0/drives/d/items/early/children":
			return testResponse(404, "{}"), nil
		case "/v1.0/drives/d/items/gone/children":
			if req.URL.RawQuery == "" {
				return testResponse(200, `{"value":[],"@odata.nextLink":"`+graph+childrenPath("d", "gone")+`?page=2"}`), nil
			}
			return testResponse(404, "{}"), nil
		case "/v1.0/drives/d/items/ok/children":
			return testResponse(200, `{"value":[{"id":"a","name":"a.pdf","file":{},"parentReference":{"id":"ok","driveId":"d"}}]}`), nil
		default:
			return testResponse(403, "{}"), nil
		}
	})
	var names []string
	root := item{ID: "root", Name: "selected", Folder: &struct{}{}}
	err := run.walk(t.Context(), "d", root, nil, func(_, _ string, x item, dirs []string) error {
		names = append(names, knowledgeFileName(dirs, x.Name))
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, []string{"selected/new/a.pdf"}, names)
}

func TestSharePointMissingSelections(t *testing.T) {
	const uid = "12345678-1234-1234-1234-123456789abc"
	const site = "example.sharepoint.com"
	t.Setenv("SYSTEM_AES_KEY", strings.Repeat("a", 32))
	ctx := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(7))
	co := NewConnector()
	co.transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/" + uid + "/oauth2/v2.0/token":
			return testResponse(200, `{"access_token":"token"}`), nil
		case "/v1.0/sites/" + site:
			return testResponse(200, `{"id":"`+site+","+uid+","+uid+`"}`), nil
		case "/v1.0/sites/" + site + "," + uid + "," + uid + "/drives":
			return testResponse(200, `{"value":[{"id":"d","name":"Documents"}]}`), nil
		case "/v1.0/drives/d/items/lost":
			return testResponse(200, `{"id":"lost","name":"old","folder":{},"parentReference":{"driveId":"d"}}`), nil
		case "/v1.0/drives/d/items/gone", "/v1.0/drives/d/items/lost/children", "/v1.0/drives/d/root/delta":
			return testResponse(404, "{}"), nil
		case "/v1.0/drives/d/items/ok":
			return testResponse(200, `{"id":"ok","name":"ok.pdf","file":{},"size":3,"eTag":"1","parentReference":{"driveId":"d"}}`), nil
		case "/v1.0/drives/d/items/ok/content":
			return testResponse(200, "abc"), nil
		case "/v1.0/drives/d/items/foreign":
			return testResponse(200, `{"id":"foreign","name":"other","folder":{},"parentReference":{"driveId":"another"}}`), nil
		default:
			return testResponse(403, "{}"), nil
		}
	})
	cfg := &types.DataSourceConfig{Type: types.ConnectorTypeSharePoint, Credentials: map[string]any{
		"tenant_id": uid, "client_id": uid, "client_secret": "test", "site_url": "https://" + site,
	}}
	cfg.ResourceIDs = []string{"d:gone", "d:ok"}
	require.ErrorIs(t, co.Validate(ctx, cfg), datasource.ErrResourceNotFound)
	for _, missing := range []string{"d:gone", "d:lost", "d", "removedDrive"} {
		t.Run(missing, func(t *testing.T) {
			cfg.ResourceIDs = []string{missing, "d:ok"}
			docs, cur, err := co.FetchIncremental(ctx, cfg, nil)
			require.NoError(t, err)
			require.NotNil(t, cur)
			require.Len(t, docs, 2)
			require.Equal(t, "abc", string(docs[0].Content))
			require.Equal(t, missing, docs[1].Title)
			require.Equal(t, "sharepoint_selection_missing", docs[1].Metadata["error_reason_code"])
			require.False(t, docs[1].IsDeleted)
		})
	}
	for _, ids := range [][]string{{"d:gone"}, {"d:lost"}, {"d:gone", "d:lost"}, {"d:foreign", "d:ok"}} {
		cfg.ResourceIDs = ids
		docs, cur, err := co.FetchIncremental(ctx, cfg, nil)
		require.ErrorIs(t, err, datasource.ErrResourceNotFound)
		require.Nil(t, cur)
		require.Empty(t, docs)
	}
	cfg.ResourceIDs = []string{"d:denied", "d:ok"}
	_, _, err := co.FetchIncremental(ctx, cfg, nil)
	require.ErrorIs(t, err, datasource.ErrPermissionDenied)
}

func TestSharePointMissingDeltaChildKeepsCursorRegardlessOfOrder(t *testing.T) {
	t.Setenv("SYSTEM_AES_KEY", strings.Repeat("a", 32))
	const base = graph + "/drives/d/root/delta"
	for _, tc := range []struct {
		name, parent, child string
		secondPage          bool
	}{
		{"parent first", "a", "b", false},
		{"child first", "b", "a", false},
		{"parent first paginated", "a", "b", true},
		{"child first paginated", "b", "a", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parent := fmt.Sprintf(`{"id":"%s","name":"parent","folder":{},"parentReference":{"driveId":"d","id":"root"}}`, tc.parent)
			child := fmt.Sprintf(`{"id":"%s","name":"child","folder":{},"parentReference":{"driveId":"d","id":"%s"}}`, tc.child, tc.parent)
			run := batchRun(2, func(req *http.Request) (*http.Response, error) {
				switch req.URL.Path {
				case "/v1.0/drives/d/root/delta":
					if req.URL.RawQuery == "" {
						return testResponse(200, `{"value":[],"@odata.deltaLink":"`+base+`?token=old"}`), nil
					}
					return testResponse(200, `{"value":[
						{"id":"root","name":"root","folder":{},"parentReference":{"driveId":"d"}},
						`+parent+`,`+child+`],"@odata.deltaLink":"`+base+`?token=new"}`), nil
				case "/v1.0" + childrenPath("d", tc.parent):
					return testResponse(200, `{"value":[`+child+`]}`), nil
				case "/v1.0" + childrenPath("d", tc.child):
					if tc.secondPage && req.URL.RawQuery == "" {
						next := graph + childrenPath("d", tc.child) + "?page=2"
						return testResponse(200, `{"value":[],"@odata.nextLink":"`+next+`"}`), nil
					}
					return testResponse(404, "{}"), nil
				default:
					return testResponse(403, "{}"), nil
				}
			})
			ctx := t.Context()
			cfg := &types.DataSourceConfig{}
			visit := func(x item, dirs []string) error {
				return run.walk(ctx, "d", x, dirs, nil)
			}
			require.NoError(t, run.client.delta(ctx, "d", cfg, run, visit))
			cursor := run.cursor.ConnectorCursor
			old := cursor["delta:d"]
			err := run.client.delta(ctx, "d", cfg, run, visit)
			require.ErrorIs(t, err, datasource.ErrSharePointTransient)
			require.Equal(t, old, cursor["delta:d"])
			for _, id := range []string{tc.parent, tc.child} {
				require.NotContains(t, cursor, "folder:"+digest(run.client.scope, "d", id))
			}
		})
	}
}

func TestSharePointMissingDeltaFolderKeepsCursor(t *testing.T) {
	t.Setenv("SYSTEM_AES_KEY", strings.Repeat("a", 32))
	const base = graph + "/drives/d/root/delta"
	for _, scenario := range []string{"parent", "deleted parent", "renamed subtree"} {
		t.Run(scenario, func(t *testing.T) {
			run := batchRun(2, func(req *http.Request) (*http.Response, error) {
				if !strings.HasSuffix(req.URL.Path, "/delta") {
					return testResponse(404, "{}"), nil
				}
				if req.URL.RawQuery == "" {
					return testResponse(200, `{"value":[],"@odata.deltaLink":"`+base+`?token=old"}`), nil
				}
				change := `{"id":"file","name":"doc.pdf","file":{},"parentReference":{"driveId":"d","id":"missing"}}`
				switch scenario {
				case "deleted parent":
					change += `,{"id":"missing","deleted":{}}`
				case "renamed subtree":
					change = `{"id":"root","name":"root","folder":{},"parentReference":{"driveId":"d"}},
						{"id":"sub","name":"new","folder":{},"parentReference":{"driveId":"d","id":"root"}}`
				}
				return testResponse(200, `{"value":[{"id":"old","deleted":{}},`+change+`],"@odata.deltaLink":"`+base+`?token=new"}`), nil
			})
			ctx := t.Context()
			cfg := &types.DataSourceConfig{SharePointDeletionEpoch: "enabled"}
			visit := func(x item, dirs []string) error {
				return run.walk(ctx, "d", x, dirs, func(_, _ string, _ item, _ []string) error {
					t.Fatal("unexpected file")
					return nil
				})
			}
			require.NoError(t, run.client.delta(ctx, "d", cfg, run, visit))
			cursor := run.cursor.ConnectorCursor
			old := cursor["delta:d"]
			key := digest(run.client.scope, "d", "old")
			cursor[key] = "accepted"
			err := run.client.delta(ctx, "d", cfg, run, visit)
			require.ErrorIs(t, err, datasource.ErrSharePointTransient)
			require.NotErrorIs(t, err, datasource.ErrResourceNotFound)
			require.Equal(t, old, cursor["delta:d"])
			require.Equal(t, "accepted", cursor[key])
			require.NotContains(t, cursor, "folder:"+digest(run.client.scope, "d", "sub"))
			require.Empty(t, run.handler.(*collector).items)
		})
	}
}
