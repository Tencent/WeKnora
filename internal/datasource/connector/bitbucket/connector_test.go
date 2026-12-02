package bitbucket

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

const (
	commitA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	commitB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type fixture struct {
	client      *client
	config      *types.DataSourceConfig
	commit      string
	files       map[string]map[string]string
	requests    []string
	failPath    string
	next        string
	noNextSlash bool
	omitList    bool
	attributes  map[string][]string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{
		commit: commitA, files: map[string]map[string]string{
			commitA: {"README.md": "read me", "docs/a.md": "Alpha", "docs/empty.txt": "Was here", "skip.go": "code"},
			commitB: {"README.md": "read me", "docs/a.md": "Beta", "docs/new.txt": "New"},
		}, attributes: map[string][]string{},
	}
	f.config = &types.DataSourceConfig{
		Credentials: map[string]interface{}{"workspace": "team", "repository": "docs", "access_token": "secret-token"},
		ResourceIDs: []string{"root"},
	}
	var err error
	f.client, err = newClient(f.config)
	require.NoError(t, err)
	server := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(server.Close)
	serverURL, err := url.Parse(server.URL)
	require.NoError(t, err)
	transport := server.Client().Transport
	f.client.http.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		require.Equal(t, "https", r.URL.Scheme)
		require.Equal(t, "api.bitbucket.org", r.URL.Host)
		copyReq := r.Clone(r.Context())
		copyURL := *r.URL
		copyURL.Scheme, copyURL.Host = serverURL.Scheme, serverURL.Host
		copyReq.URL = &copyURL
		return transport.RoundTrip(copyReq)
	})
	return f
}

func (f *fixture) serve(w http.ResponseWriter, r *http.Request) {
	f.requests = append(f.requests, r.URL.RequestURI())
	if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer secret-token" {
		http.Error(w, "bad method or token", http.StatusUnauthorized)
		return
	}
	if r.URL.Path == f.failPath {
		http.Error(w, "secret upstream body", http.StatusForbidden)
		return
	}
	base := "/2.0" + f.client.repoPath
	if r.URL.Path == base {
		_, _ = fmt.Fprint(w, `{"uuid":"{repository-uuid}","name":"Docs","mainbranch":{"name":"main"}}`)
		return
	}
	if strings.HasPrefix(r.URL.Path, base+"/commit/") {
		_ = json.NewEncoder(w).Encode(map[string]string{"hash": f.commit})
		return
	}
	value := strings.TrimPrefix(r.URL.Path, base+"/src/")
	commit, file, ok := strings.Cut(value, "/")
	if !ok || f.files[commit] == nil {
		http.NotFound(w, r)
		return
	}
	if body, ok := f.files[commit][file]; ok {
		if r.Header.Get("Accept") != "*/*" {
			http.Error(w, "raw file requires binary-compatible Accept", http.StatusNotAcceptable)
			return
		}
		_, _ = fmt.Fprint(w, body)
		return
	}
	dir := strings.TrimSuffix(file, "/")
	entries := map[string]treeEntry{}
	for name, body := range f.files[commit] {
		if dir != "" && !strings.HasPrefix(name, dir+"/") {
			continue
		}
		remainder := strings.TrimPrefix(strings.TrimPrefix(name, dir), "/")
		first, _, nested := strings.Cut(remainder, "/")
		entryPath := path.Join(dir, first)
		if nested {
			entries[entryPath] = treeEntry{Path: entryPath, Type: "commit_directory"}
		} else {
			entries[entryPath] = treeEntry{
				Path: entryPath, Type: "commit_file", Size: int64(len(body)), Attributes: f.attributes[name],
			}
		}
	}
	var names []string
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	values := make([]treeEntry, 0)
	start := (page - 1) * 2
	for i := start; i < min(start+2, len(names)); i++ {
		values = append(values, entries[names[i]])
	}
	next := ""
	if start+2 < len(names) {
		nextPath := strings.TrimPrefix(r.URL.EscapedPath(), "/2.0")
		if f.noNextSlash {
			nextPath = strings.TrimSuffix(nextPath, "/")
		}
		next = apiBase + nextPath + "?page=" + strconv.Itoa(page+1)
	}
	if f.next != "" {
		next = f.next
	}
	response := map[string]interface{}{"values": values, "next": next}
	if f.omitList {
		delete(response, "values")
	}
	_ = json.NewEncoder(w).Encode(response)
}

type recordingHandler struct {
	items     []types.FetchedItem
	fail      bool
	unchanged int
}

func (h *recordingHandler) Emit(_ context.Context, item types.FetchedItem) error {
	if h.fail {
		return errors.New("ingest not acknowledged")
	}
	h.items = append(h.items, item)
	return nil
}
func (*recordingHandler) Checkpoint(context.Context, *types.SyncCursor) error { return nil }
func (h *recordingHandler) RecordUnchanged()                                  { h.unchanged++ }

func TestSnapshotPinsCommitAndPreservesFiles(t *testing.T) {
	f := newFixture(t)
	f.client.ref = "feature/docs"
	h := &recordingHandler{}
	next, err := f.client.sync(t.Context(), []string{"root", "dir:docs"}, nil, h, false)
	require.NoError(t, err)
	require.Len(t, h.items, 3)
	require.Equal(t, "read me", string(h.items[0].Content))
	require.Equal(t, "docs/README.md", h.items[0].FileName)
	require.Equal(t, "Alpha", string(h.items[1].Content))
	require.Equal(t, "Was here", string(h.items[2].Content))
	for _, item := range h.items {
		require.True(t, item.RetryOnFailure)
		require.Equal(t, commitA, item.Metadata["bitbucket_commit"])
		require.Contains(t, item.URL, "/src/"+commitA+"/")
		require.Zero(t, item.UpdatedAt, "snapshot commit time is not the file modification time")
	}
	require.Contains(t, strings.Join(f.requests, "\n"), "/commit/feature%2Fdocs")
	require.NotContains(t, strings.Join(f.requests, "\n"), "/src/feature")
	require.NotContains(t, strings.Join(f.requests, "\n"), "/skip.go")
	state, err := decodeCursor(next)
	require.NoError(t, err)
	require.Equal(t, commitA, state.Commit)
	require.Equal(t, []string{""}, state.Roots)
	require.Len(t, state.Files, 3)
}

func TestSnapshotIncrementalChangesDeletesAndScope(t *testing.T) {
	f := newFixture(t)
	h := &recordingHandler{}
	previous, err := f.client.sync(t.Context(), []string{"dir:docs"}, nil, h, false)
	require.NoError(t, err)
	f.requests = nil
	h = &recordingHandler{}
	next, err := f.client.sync(t.Context(), []string{"dir:docs"}, previous, h, false)
	require.NoError(t, err)
	require.Same(t, previous, next)
	require.Empty(t, h.items)
	require.Equal(t, 2, h.unchanged)
	require.Len(t, f.requests, 2, "unchanged SHA+scope only needs repository/ref metadata")
	h = &recordingHandler{}
	next, err = f.client.sync(t.Context(), []string{"root"}, previous, h, false)
	require.NoError(t, err)
	require.Len(t, h.items, 1, "scope expansion at unchanged SHA imports previously unselected files")
	require.Equal(t, "README.md", h.items[0].Title)
	f.commit = commitB
	h = &recordingHandler{}
	_, err = f.client.sync(t.Context(), []string{"root"}, next, h, false)
	require.NoError(t, err)
	require.Len(t, h.items, 3)
	require.Equal(t, "Beta", string(h.items[0].Content))
	require.Equal(t, "New", string(h.items[1].Content))
	require.True(t, h.items[2].IsDeleted)
	require.Equal(t, externalID("{repository-uuid}", "docs/empty.txt"), h.items[2].ExternalID)
	require.Equal(t, 1, h.unchanged)
	// Narrowing a user selection is not a source deletion.
	h = &recordingHandler{}
	_, err = f.client.sync(t.Context(), []string{"dir:docs"}, next, h, false)
	require.NoError(t, err)
	for _, item := range h.items {
		require.NotEqual(t, externalID("{repository-uuid}", "README.md"), item.ExternalID)
	}
}

func TestSnapshotFailureNeverAdvancesCursor(t *testing.T) {
	failures := []string{"download", "ingest", "listing", "pagination", "file_limit", "total_limit", "nodes"}
	for _, failure := range failures {
		t.Run(failure, func(t *testing.T) {
			f := newFixture(t)
			h := &recordingHandler{}
			previous, err := f.client.sync(t.Context(), []string{"root"}, nil, h, false)
			require.NoError(t, err)
			before, err := json.Marshal(previous)
			require.NoError(t, err)
			f.commit = commitB
			h = &recordingHandler{}
			switch failure {
			case "download":
				f.failPath = "/2.0" + f.client.sourcePath(commitB, "docs/new.txt")
			case "ingest":
				h.fail = true
			case "listing":
				f.omitList = true
			case "pagination":
				f.next = "https://api.bitbucket.org/2.0/repositories/team/docs/src/" + commitA + "/?page=2"
			case "file_limit":
				f.client.fileLimit = 1
			case "total_limit":
				f.client.byteLimit = 1
			case "nodes":
				f.client.nodeLimit = 1
			}
			next, err := f.client.sync(t.Context(), []string{"root"}, previous, h, false)
			require.Error(t, err)
			require.NotContains(t, err.Error(), "secret upstream body")
			require.Nil(t, next)
			after, err := json.Marshal(previous)
			require.NoError(t, err)
			require.Equal(t, before, after)
			for _, item := range h.items {
				require.False(t, item.IsDeleted, "deletion reconciliation waits for a successful snapshot walk")
			}
		})
	}
}

func TestSnapshotSkipsLinksAndSubrepositories(t *testing.T) {
	f := newFixture(t)
	f.attributes["README.md"] = []string{"link"}
	f.attributes["docs/a.md"] = []string{"subrepository"}
	h := &recordingHandler{}
	_, err := f.client.sync(t.Context(), []string{"root"}, nil, h, false)
	require.NoError(t, err)
	require.Len(t, h.items, 1)
	require.Equal(t, "empty.txt", h.items[0].Title)
}

func TestSnapshotFullResyncAndCancellation(t *testing.T) {
	f := newFixture(t)
	h := &recordingHandler{}
	previous, err := f.client.sync(t.Context(), []string{"root"}, nil, h, false)
	require.NoError(t, err)
	h = &recordingHandler{}
	_, err = f.client.sync(t.Context(), []string{"root"}, previous, h, true)
	require.NoError(t, err)
	require.Len(t, h.items, 3, "full sync bypasses the unchanged SHA and content fast paths")
	f.commit = commitB
	h = &recordingHandler{}
	_, err = f.client.sync(t.Context(), []string{"root"}, previous, h, true)
	require.NoError(t, err)
	require.Len(t, h.items, 4)
	require.True(t, h.items[3].IsDeleted, "full resync retains the previous deletion baseline")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	next, err := f.client.sync(ctx, []string{"root"}, previous, &recordingHandler{}, false)
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, next)
}

func TestDirectoryPaginationRejectsLoopsAndOtherOrigins(t *testing.T) {
	for _, nextURL := range []string{
		"https://other.example/2.0/repositories/team/docs/src/" + commitA + "/?page=2",
		"https://token@api.bitbucket.org/2.0/repositories/team/docs/src/" + commitA + "/?page=2",
		apiBase + "/repositories/team/docs/src/" + commitA + "/?pagelen=100",
	} {
		f := newFixture(t)
		f.next = nextURL
		_, err := f.client.directory(t.Context(), commitA, "")
		require.Error(t, err)
		require.LessOrEqual(t, len(f.requests), 1)
	}
}

func TestDirectoryPaginatesEscapedPaths(t *testing.T) {
	f := newFixture(t)
	f.noNextSlash = true
	f.files[commitA] = map[string]string{"文档 space/a.md": "A", "文档 space/b.md": "B", "文档 space/c.md": "C"}
	entries, err := f.client.directory(t.Context(), commitA, "文档 space")
	require.NoError(t, err)
	require.Len(t, entries, 3)
}

func TestRefChangeRefreshesIdenticalContentMetadata(t *testing.T) {
	f := newFixture(t)
	h := &recordingHandler{}
	previous, err := f.client.sync(t.Context(), []string{"root"}, nil, h, false)
	require.NoError(t, err)
	f.client.ref = "release/docs"
	h = &recordingHandler{}
	_, err = f.client.sync(t.Context(), []string{"root"}, previous, h, false)
	require.NoError(t, err)
	require.Len(t, h.items, 3)
	for _, item := range h.items {
		require.Equal(t, "release/docs", item.Metadata["bitbucket_ref"])
	}
}

func TestEmptyFilesAreVisibleRejectionsAndRetainDeletionIdentity(t *testing.T) {
	f := newFixture(t)
	h := &recordingHandler{}
	previous, err := f.client.sync(t.Context(), []string{"root"}, nil, h, false)
	require.NoError(t, err)
	f.commit = commitB
	f.files[commitB] = map[string]string{
		"README.md": "read me", "docs/a.md": "", "docs/empty.txt": "Was here", "docs/new.pdf": "",
	}
	h = &recordingHandler{}
	next, err := f.client.sync(t.Context(), []string{"root"}, previous, h, false)
	require.NoError(t, err)
	require.Len(t, h.items, 2)
	for _, item := range h.items {
		require.Empty(t, item.Content)
		require.Empty(t, item.URL, "never fall through to URL ingestion")
		require.False(t, item.IsDeleted)
		require.False(t, item.RetryOnFailure, "a deterministic empty blob must not fail the remaining snapshot")
		require.Equal(t, "bitbucket_empty_file", item.Metadata["error_reason_code"])
	}
	state, err := decodeCursor(next)
	require.NoError(t, err)
	before, err := decodeCursor(previous)
	require.NoError(t, err)
	require.Equal(t, before.Files["docs/a.md"], state.Files["docs/a.md"], "retain the previous good document")
	require.NotContains(t, state.Files, "docs/new.pdf")
	h = &recordingHandler{}
	_, err = f.client.sync(t.Context(), []string{"root"}, next, h, false)
	require.NoError(t, err)
	require.Empty(t, h.items, "the same immutable SHA does not retry deterministic empty blobs forever")
	f.commit = commitA
	f.files[commitA] = map[string]string{"README.md": "read me", "docs/empty.txt": "Was here"}
	h = &recordingHandler{}
	_, err = f.client.sync(t.Context(), []string{"root"}, next, h, false)
	require.NoError(t, err)
	require.Len(t, h.items, 1)
	require.True(t, h.items[0].IsDeleted, "an actual later removal still deletes the retained old document")
	require.Equal(t, externalID("{repository-uuid}", "docs/a.md"), h.items[0].ExternalID)
}

func TestResourceSelectionAndAncestors(t *testing.T) {
	c := NewConnector()
	roots, err := selectedRoots([]string{"dir:docs/sub", "dir:docs", "dir:docs-old", "dir:docs"})
	require.NoError(t, err)
	require.Equal(t, []string{"docs", "docs-old"}, roots)
	ancestors, err := c.ResolveResourceAncestors(t.Context(), nil, []string{"dir:docs/sub/deep"})
	require.NoError(t, err)
	require.Equal(t, []string{"dir:docs", "dir:docs/sub", "root"}, ancestors)
	for _, id := range []string{"", "dir:../private", "dir:/absolute", "dir:docs/../other", "dir:docs\\other"} {
		_, err := selectedRoots([]string{id})
		require.Error(t, err)
	}
	_, err = selectedRoots(nil)
	require.Error(t, err)
}

func TestPublicConnectorDiscoveryAndStreamingMethods(t *testing.T) {
	f := newFixture(t)
	c := &Connector{http: f.client.http}
	f.config.ResourceIDs = nil
	require.NoError(t, c.ValidateCredentials(t.Context(), f.config), "discovery has no resource selection yet")
	require.Error(t, c.Validate(t.Context(), f.config), "an active source needs a selection")
	resources, err := c.ListResources(t.Context(), f.config, "")
	require.NoError(t, err)
	require.Len(t, resources, 1)
	require.Equal(t, "root", resources[0].ExternalID)
	resources, err = c.ListResources(t.Context(), f.config, "root")
	require.NoError(t, err)
	require.Len(t, resources, 1)
	require.Equal(t, "dir:docs", resources[0].ExternalID)
	require.Equal(t, "root", resources[0].ParentID)
	f.config.ResourceIDs = []string{"dir:docs"}
	require.NoError(t, c.Validate(t.Context(), f.config))
	h := &recordingHandler{}
	previous, err := c.FetchStream(t.Context(), f.config, nil, h)
	require.NoError(t, err)
	require.Len(t, h.items, 2)
	items, next, err := c.FetchIncremental(t.Context(), f.config, previous)
	require.NoError(t, err)
	require.Empty(t, items)
	require.Same(t, previous, next)
	items, err = c.FetchAll(t.Context(), f.config, []string{"root"})
	require.NoError(t, err)
	require.Len(t, items, 3)
	h = &recordingHandler{}
	_, err = c.FetchFullStream(t.Context(), f.config, previous, h)
	require.NoError(t, err)
	require.Len(t, h.items, 2)
}

func TestCredentialAndResponseValidation(t *testing.T) {
	require.Error(t, NewConnector().ValidateCredentials(t.Context(), nil))
	for _, key := range []string{"workspace", "repository", "access_token"} {
		f := newFixture(t)
		f.config.Credentials[key] = ""
		_, err := newClient(f.config)
		require.Error(t, err)
	}
	for _, key := range []string{"workspace", "repository", "access_token", "ref"} {
		f := newFixture(t)
		f.config.Credentials[key] = "bad\r\nvalue"
		_, err := newClient(f.config)
		require.Error(t, err)
	}
	f := newFixture(t)
	f.client.jsonLimit = 1
	_, _, _, err := f.client.snapshot(t.Context())
	require.ErrorContains(t, err, "exceeds")
	f = newFixture(t)
	body, err := f.client.get(t.Context(), f.client.sourcePath(commitA, "README.md"), 1, "*/*")
	require.ErrorContains(t, err, "exceeds")
	require.Empty(t, body, "never return a truncated file as complete parser input")
	f = newFixture(t)
	calls := 0
	f.client.http.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{
			StatusCode: http.StatusFound, Header: http.Header{"Location": {"https://other.example/"}},
			Body: http.NoBody, Request: r,
		}, nil
	})
	_, _, _, err = f.client.snapshot(t.Context())
	require.ErrorContains(t, err, "HTTP 302")
	require.Equal(t, 1, calls, "credentials must not follow redirects, including LFS")
}
