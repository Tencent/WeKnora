package wecomdrive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
)

type recorder struct {
	items  []types.FetchedItem
	cursor *types.SyncCursor
	failID string
}

func (r *recorder) Emit(_ context.Context, item types.FetchedItem) error {
	r.items = append(r.items, item)
	if strings.HasSuffix(item.ExternalID, ":"+r.failID) {
		return datasource.ErrItemIngestFailed
	}
	return nil
}

func (r *recorder) Checkpoint(_ context.Context, cur *types.SyncCursor) error {
	r.cursor = cur
	return nil
}

type fixture struct {
	connector    *Connector
	ds           *types.DataSourceConfig
	listings     map[string][]fileInfo
	failedFolder string
	downloads    []string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	allowTestHosts(t, "file.work.weixin.qq.com")
	f := &fixture{
		ds: &types.DataSourceConfig{Credentials: map[string]interface{}{
			"corp_id": "corp", "corp_secret": "secret", "space_id": "space",
		}},
		listings: map[string][]fileInfo{},
	}
	f.connector = &Connector{makeClient: func(cfg config) *client {
		c := newClient(cfg)
		c.token = "token"
		c.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			var input map[string]interface{}
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
				t.Fatal(err)
			}
			switch r.URL.Path {
			case "/cgi-bin/wedrive/new_space_info":
				return response(`{"errcode":0,"space_info":{"spaceid":"space","space_name":"Team"}}`), nil
			case "/cgi-bin/wedrive/file_list":
				parent := input["fatherid"].(string)
				if parent == f.failedFolder {
					return response(`{"errcode":48002}`), nil
				}
				data, _ := json.Marshal(map[string]interface{}{
					"errcode": 0, "has_more": false, "file_list": map[string]interface{}{"item": f.listings[parent]},
				})
				return response(string(data)), nil
			case "/cgi-bin/wedrive/file_download":
				id := input["fileid"].(string)
				f.downloads = append(f.downloads, id)
				return response(fmt.Sprintf(`{"errcode":0,"download_url":"https://file.work.weixin.qq.com/%s",
					"cookie_name":"ticket","cookie_value":"value"}`, id)), nil
			default:
				t.Fatalf("unexpected API: %s", r.URL.Path)
				return nil, nil
			}
		})
		c.files.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
			return response("document"), nil
		})
		return c
	}}
	return f
}

func entry(id, name, parent string, kind int) fileInfo {
	return fileInfo{
		ID: id, Name: name, Space: "space", Parent: parent, Size: 8, Type: kind, Status: 1, Modified: 100, Created: 50,
	}
}

func TestSelectedFolderSyncAndIncrementalRetry(t *testing.T) {
	f := newFixture(t)
	f.ds.ResourceIDs = []string{"space/folder"}
	f.listings["space"] = []fileInfo{entry("folder", "Policies", "space", 1), entry("other", "other.pdf", "space", 2)}
	f.listings["folder"] = []fileInfo{
		entry("a", "a.pdf", "folder", 2), entry("b", "b.pdf", "folder", 2), entry("native", "native", "folder", 3),
	}
	first := &recorder{failID: "b"}
	cur, err := f.connector.FetchStream(context.Background(), f.ds, nil, first)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.items) != 2 || len(f.downloads) != 2 {
		t.Fatalf("wrong scope: %+v %v", first.items, f.downloads)
	}
	if first.items[0].Title != "Team/Policies/a.pdf" || first.items[0].Metadata["wecom_path"] != "Team/Policies/a.pdf" {
		t.Fatalf("lost hierarchy: %+v", first.items[0])
	}
	if strings.Contains(first.items[0].ExternalID, "secret") {
		t.Fatal("secret in identity")
	}
	// A failed ingest must not be acknowledged. Retry only that file.
	f.downloads = nil
	second := &recorder{}
	next, err := f.connector.FetchStream(context.Background(), f.ds, cur, second)
	if err != nil || len(second.items) != 1 || len(f.downloads) != 1 || f.downloads[0] != "b" {
		t.Fatalf("retry: items=%v downloads=%v err=%v", second.items, f.downloads, err)
	}
	third := &recorder{}
	if _, err = f.connector.FetchStream(context.Background(), f.ds, next, third); err != nil || len(third.items) != 0 {
		t.Fatalf("unchanged sync: %v %v", third.items, err)
	}
	full := &recorder{}
	_, err = f.connector.FetchFullStream(context.Background(), f.ds, next, full)
	if err != nil || len(full.items) != 2 {
		t.Fatalf("full sync: %v %v", full.items, err)
	}
}

func TestListingFailureDoesNotSucceedOrEmitDeletions(t *testing.T) {
	f := newFixture(t)
	f.listings["space"] = []fileInfo{entry("folder", "Policies", "space", 1)}
	f.failedFolder = "folder"
	h := &recorder{}
	if _, err := f.connector.FetchStream(context.Background(), f.ds, nil, h); err == nil {
		t.Fatal("permission failure treated as empty folder")
	}
	for _, item := range h.items {
		if item.IsDeleted {
			t.Fatal("failure emitted deletion")
		}
	}
}

func TestPickerAndAncestorRestoration(t *testing.T) {
	f := newFixture(t)
	f.listings["space"] = []fileInfo{
		entry("folder", "Policies", "space", 1), entry("a", "a.pdf", "space", 2),
		entry("native", "Spreadsheet", "space", 4),
	}
	roots, err := f.connector.ListResources(context.Background(), f.ds, "")
	if err != nil || len(roots) != 1 || roots[0].ExternalID != "space" {
		t.Fatalf("roots: %v %v", roots, err)
	}
	children, err := f.connector.ListResources(context.Background(), f.ds, "space")
	if err != nil || len(children) != 2 || !children[0].HasChildren {
		t.Fatalf("children: %v %v", children, err)
	}
	ancestors, err := f.connector.ResolveResourceAncestors(context.Background(), f.ds, []string{"space/folder/a"})
	if err != nil || strings.Join(ancestors, ",") != "space,space/folder" {
		t.Fatalf("ancestors: %v %v", ancestors, err)
	}
}

func TestCursorRejectsDifferentSpaceAndCancellation(t *testing.T) {
	f := newFixture(t)
	h := &recorder{}
	old := &types.SyncCursor{ConnectorCursor: map[string]interface{}{"scope": "another", "files": map[string]string{}}}
	_, err := f.connector.FetchStream(context.Background(), f.ds, old, h)
	if !errors.Is(err, datasource.ErrInvalidConfig) {
		t.Fatalf("scope: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = f.connector.FetchStream(ctx, f.ds, nil, h)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
}

func TestConfigRejectsResourcesOutsideConfiguredSpace(t *testing.T) {
	f := newFixture(t)
	for _, id := range []string{"other/file", "space/../file", "space//file", "space/a\\b"} {
		f.ds.ResourceIDs = []string{id}
		if _, err := parseConfig(f.ds); !errors.Is(err, datasource.ErrInvalidConfig) {
			t.Fatalf("accepted %q: %v", id, err)
		}
	}
}

func TestMissingSelectionDoesNotReportSuccessfulSync(t *testing.T) {
	f := newFixture(t)
	f.listings["space"] = []fileInfo{entry("a", "a.pdf", "space", 2)}
	f.ds.ResourceIDs = []string{"space/a/missing"}
	_, err := f.connector.FetchStream(context.Background(), f.ds, nil, &recorder{})
	if !errors.Is(err, datasource.ErrResourceNotFound) {
		t.Fatalf("missing selection: %v", err)
	}
	if len(f.downloads) != 0 {
		t.Fatal("a file cannot be an ancestor folder of a selected resource")
	}
}

func TestFolderFailureCheckpointsOnlySuccessfulFiles(t *testing.T) {
	f := newFixture(t)
	f.listings["space"] = []fileInfo{
		entry("folder", "Policies", "space", 1), entry("a", "a.pdf", "space", 2),
	}
	f.failedFolder = "folder"
	h := &recorder{}
	if _, err := f.connector.FetchStream(context.Background(), f.ds, nil, h); err == nil {
		t.Fatal("folder failure was swallowed")
	}
	if h.cursor == nil {
		t.Fatal("successful file progress was lost")
	}
	f.failedFolder = ""
	f.downloads = nil
	if _, err := f.connector.FetchStream(context.Background(), f.ds, h.cursor, &recorder{}); err != nil {
		t.Fatal(err)
	}
	if len(f.downloads) != 0 {
		t.Fatalf("acknowledged file downloaded again: %v", f.downloads)
	}
}
