package tapd

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
)

func newSyncRunForTest(serverURL string, cur cursor, full bool, h datasource.StreamHandler) *syncRun {
	cfg := testConfig(serverURL)
	c := newClient(cfg)
	c.interval = 0
	c.retryBase = time.Millisecond
	if cur.Items == nil {
		cur.Items = map[string]cursorItem{}
	}
	if cur.Retry == nil {
		cur.Retry = map[string]bool{}
	}
	if cur.WikiRoots == nil {
		cur.WikiRoots = map[string]string{}
	}
	return &syncRun{
		ctx:            context.Background(),
		client:         c,
		cfg:            cfg,
		h:              h,
		cur:            cur,
		full:           full,
		seen:           map[string]bool{},
		lastCheckpoint: time.Now(),
		workspaceNames: map[string]string{"2": "测试项目"},
		trees:          map[string]map[string]wiki{},
		metaCache:      map[string]wiki{},
		rootByID:       map[string]string{},
		scopeUpgrade:   map[string]bool{},
	}
}

func mustSelection(t *testing.T, ids ...string) *selection {
	t.Helper()
	sel, err := parseSelection(ids)
	if err != nil {
		t.Fatalf("parseSelection: %v", err)
	}
	return sel
}

func TestFullWikiSyncPreservesHierarchy(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tapd_wikis" {
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if id := r.URL.Query().Get("id"); id != "" {
			switch id {
			case "A":
				_, _ = w.Write([]byte(`{"status":1,"data":[{"Wiki":{"id":"A","name":"2026","parent_wiki_id":"0","modified":"2026-12-01 10:00:00","created":"2026-01-01 00:00:00","markdown_description":"# A"}}],"info":"success"}`))
			case "B":
				_, _ = w.Write([]byte(`{"status":1,"data":[{"Wiki":{"id":"B","name":"发布记录","parent_wiki_id":"A","modified":"2026-12-02 10:00:00","markdown_description":"# B"}}],"info":"success"}`))
			}
			return
		}
		if r.URL.Query().Get("cursor") != "" {
			_, _ = w.Write([]byte(`{"status":1,"data":[],"info":"success"}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":1,"data":[
			{"Wiki":{"id":"A","name":"2026","parent_wiki_id":"0","modified":"2026-12-01 10:00:00"}},
			{"Wiki":{"id":"B","name":"发布记录","parent_wiki_id":"A","modified":"2026-12-02 10:00:00"}}
		],"info":"success"}`))
	}))
	defer server.Close()

	handler := &recordingHandler{}
	run := newSyncRunForTest(server.URL, cursor{}, true, handler)
	sel := mustSelection(t, "ws:2")
	ws := sel.workspaces["2"]
	if err := run.syncWikiFull(ws); err != nil {
		t.Fatalf("syncWikiFull: %v", err)
	}
	if err := run.reconcile(sel); err != nil {
		t.Fatalf("reconcile: %v", err)
	}

	items := handler.emitted()
	if len(items) != 2 {
		t.Fatalf("items = %d: %+v", len(items), items)
	}
	byID := map[string]types.FetchedItem{}
	for _, item := range items {
		byID[item.ExternalID] = item
	}
	if got := byID["tapd:2:wiki:A"].FileName; got != "测试项目/Wiki/2026.md" {
		t.Errorf("A file = %q", got)
	}
	if got := byID["tapd:2:wiki:B"].FileName; got != "测试项目/Wiki/2026/发布记录.md" {
		t.Errorf("B file = %q", got)
	}
	if string(byID["tapd:2:wiki:B"].Content) != "# B\n" {
		t.Errorf("B content = %q", string(byID["tapd:2:wiki:B"].Content))
	}
	if len(run.cur.Items) != 2 {
		t.Fatalf("cursor items = %+v", run.cur.Items)
	}
	if run.cur.Items["tapd:2:wiki:B"].Path != "Wiki/2026/发布记录" {
		t.Fatalf("cursor path = %+v", run.cur.Items["tapd:2:wiki:B"])
	}
}

func TestFullSyncReconcilesWikiDeletionsWithinSelection(t *testing.T) {
	handler := &recordingHandler{}
	run := newSyncRunForTest("https://api.example.com", cursor{
		FullSyncBaseline: map[string]cursorItem{
			"tapd:2:wiki:inside":  {FP: "1", Path: "Wiki/A/inside"},
			"tapd:2:wiki:outside": {FP: "1", Path: "Wiki/B/outside"},
			"tapd:2:wiki:root":    {FP: "1", Path: "Wiki/A"},
			"tapd:2:story:s1":     {FP: "1"},
		},
		WikiRoots: map[string]string{"2:101": "Wiki/A"},
	}, true, handler)
	// A complete listing saw one page of each kind, so the empty-listing guard
	// does not suppress the deletion of the vanished entries.
	run.seen["tapd:2:wiki:kept"] = true
	run.seen["tapd:2:story:kept"] = true
	sel := mustSelection(t, "ws:2:wiki:101", "ws:2:stories")

	if err := run.reconcile(sel); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	items := handler.emitted()
	got := map[string]bool{}
	for _, item := range items {
		if !item.IsDeleted {
			t.Errorf("unexpected non-deletion item %+v", item)
		}
		got[item.ExternalID] = true
	}
	if !got["tapd:2:wiki:inside"] || !got["tapd:2:wiki:root"] || !got["tapd:2:story:s1"] {
		t.Fatalf("missing deletions: %v", got)
	}
	if got["tapd:2:wiki:outside"] {
		t.Fatalf("deleted an out-of-scope wiki page: %v", got)
	}
}

func TestIncrementalWikiSkipsUnchanged(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/tapd_wikis" && r.URL.Query().Get("cursor") == "" {
			_, _ = w.Write([]byte(`{"status":1,"data":[{"Wiki":{"id":"A","name":"2026","parent_wiki_id":"0","modified":"2026-12-01 10:00:00","markdown_description":"# A"}}],"info":"success"}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":1,"data":[],"info":"success"}`))
	}))
	defer server.Close()

	handler := &recordingHandler{}
	run := newSyncRunForTest(server.URL, cursor{
		Items: map[string]cursorItem{"tapd:2:wiki:A": {FP: "2026-12-01 10:00:00"}},
	}, false, handler)
	run.lastSync = time.Now().Add(-time.Hour)

	if err := run.syncWikiIncremental(mustSelection(t, "ws:2").workspaces["2"]); err != nil {
		t.Fatalf("syncWikiIncremental: %v", err)
	}
	if len(handler.emitted()) != 0 {
		t.Fatalf("emitted unchanged item: %+v", handler.emitted())
	}
	if handler.unchanged != 1 {
		t.Fatalf("unchanged = %d", handler.unchanged)
	}
}

func TestIncrementalWorkItemDeletedInSource(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/stories":
			_, _ = w.Write([]byte(`{"status":1,"data":[],"info":"success"}`))
		case "/stories/get_removed_stories":
			if r.URL.Query().Get("page") == "1" {
				_, _ = w.Write([]byte(`{"status":1,"data":[{"RemovedStory":{"id":"s1","name":"旧需求","deleted":"2026-12-01 09:00:00","is_archived":"0"}}],"info":"success"}`))
				return
			}
			_, _ = w.Write([]byte(`{"status":1,"data":[],"info":"success"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	handler := &recordingHandler{}
	run := newSyncRunForTest(server.URL, cursor{
		Items: map[string]cursorItem{"tapd:2:story:s1": {FP: "2026-11-01 00:00:00"}},
	}, false, handler)
	run.lastSync = time.Now().Add(-time.Hour)

	kind, _ := workItemKindFor(kindStories)
	if err := run.syncWorkItems(mustSelection(t, "ws:2:stories").workspaces["2"], kind); err != nil {
		t.Fatalf("syncWorkItems: %v", err)
	}
	items := handler.emitted()
	if len(items) != 1 || !items[0].IsDeleted || items[0].ExternalID != "tapd:2:story:s1" {
		t.Fatalf("items = %+v", items)
	}
	if _, known := run.cur.Items["tapd:2:story:s1"]; known {
		t.Fatal("cursor still contains deleted story")
	}
}

func TestProjectDocumentDownload(t *testing.T) {
	var fileURL string
	var failFile bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/documents/get_workspace_documents":
			if r.URL.Query().Get("page") == "1" {
				_, _ = w.Write([]byte(`{"status":1,"data":[{"Document":{"id":"d1","name":"在线文档","type":"word","modified":"2026-12-01 10:00:00","created":"2026-11-01 10:00:00"}}],"info":"success"}`))
				return
			}
			_, _ = w.Write([]byte(`{"status":1,"data":[],"info":"success"}`))
		case "/documents/down":
			_, _ = w.Write([]byte(`{"status":1,"data":{"Document":{"id":"d1","download_url":"` + fileURL + `"}},"info":"success"}`))
		case "/file":
			if failFile {
				w.Header().Set("Content-Type", "text/html")
				_, _ = w.Write([]byte("<html>login</html>"))
				return
			}
			w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.wordprocessingml.document")
			w.Header().Set("Content-Disposition", `attachment; filename="导出.docx"`)
			_, _ = w.Write([]byte("DOCX"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	fileURL = server.URL + "/file"

	handler := &recordingHandler{}
	run := newSyncRunForTest(server.URL, cursor{}, true, handler)
	if err := run.syncDocuments(mustSelection(t, "ws:2:documents").workspaces["2"]); err != nil {
		t.Fatalf("syncDocuments: %v", err)
	}
	items := handler.emitted()
	if len(items) != 1 {
		t.Fatalf("items = %+v", items)
	}
	if items[0].FileName != "测试项目/项目文档/导出.docx" {
		t.Fatalf("file = %q", items[0].FileName)
	}
	if string(items[0].Content) != "DOCX" {
		t.Fatalf("content = %q", items[0].Content)
	}

	handler2 := &recordingHandler{}
	run2 := newSyncRunForTest(server.URL, run.cur, true, handler2)
	// A full run intentionally re-fetches everything; use an incremental run to
	// verify the fingerprint skip.
	run2.full = false
	if err := run2.syncDocuments(mustSelection(t, "ws:2:documents").workspaces["2"]); err != nil {
		t.Fatalf("second syncDocuments: %v", err)
	}
	if len(handler2.emitted()) != 0 {
		t.Fatalf("unchanged document re-emitted: %+v", handler2.emitted())
	}
}

func TestUnsupportedProjectDocumentIsRemembered(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/documents/get_workspace_documents":
			if r.URL.Query().Get("page") == "1" {
				_, _ = w.Write([]byte(`{"status":1,"data":[{"Document":{"id":"d1","name":"archive.zip","type":"","modified":"2026-12-01 10:00:00"}}],"info":"success"}`))
				return
			}
			_, _ = w.Write([]byte(`{"status":1,"data":[],"info":"success"}`))
		case "/documents/down":
			_, _ = w.Write([]byte(`{"status":1,"data":{"Document":{"id":"d1","download_url":"` + serverURLFromRequest(r) + `/file"}},"info":"success"}`))
		case "/file":
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write([]byte("ZIP"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	handler := &recordingHandler{}
	run := newSyncRunForTest(server.URL, cursor{}, true, handler)
	if err := run.syncDocuments(mustSelection(t, "ws:2:documents").workspaces["2"]); err != nil {
		t.Fatalf("syncDocuments: %v", err)
	}
	if len(handler.emitted()) != 0 {
		t.Fatalf("unsupported file emitted: %+v", handler.emitted())
	}
	if !strings.HasPrefix(run.cur.Items["tapd:2:doc:d1"].FP, "unsupported:") {
		t.Fatalf("cursor = %+v", run.cur.Items["tapd:2:doc:d1"])
	}
}

func serverURLFromRequest(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func TestWikiFetchFailureEmitsErrorAndRetriesLater(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tapd_wikis" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.URL.Query().Get("id") != "" {
			_, _ = w.Write([]byte(`{"status":500,"info":"boom","data":""}`))
			return
		}
		if r.URL.Query().Get("cursor") != "" {
			_, _ = w.Write([]byte(`{"status":1,"data":[],"info":"success"}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":1,"data":[{"Wiki":{"id":"A","name":"2026","parent_wiki_id":"0","modified":"2026-12-01 10:00:00"}}],"info":"success"}`))
	}))
	defer server.Close()

	handler := &recordingHandler{}
	run := newSyncRunForTest(server.URL, cursor{}, true, handler)
	if err := run.syncWikiFull(mustSelection(t, "ws:2").workspaces["2"]); err != nil {
		t.Fatalf("syncWikiFull: %v", err)
	}
	items := handler.emitted()
	if len(items) != 1 || items[0].Metadata["error_reason_code"] != reasonAPI {
		t.Fatalf("items = %+v", items)
	}
	if !run.cur.Retry["tapd:2:wiki:A"] {
		t.Fatalf("retry = %+v", run.cur.Retry)
	}
}

func TestEmitIngestFailureKeepsCursorUnadvanced(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":1,"data":[],"info":"success"}`))
	}))
	defer server.Close()

	run := newSyncRunForTest(server.URL, cursor{}, false, &failingEmitHandler{
		err: datasource.ErrItemIngestFailed,
	})
	node := wiki{ID: "A", Name: "2026", Modified: "2026-12-01 10:00:00", MarkdownDescription: "# A"}
	if err := run.emitWiki(mustSelection(t, "ws:2").workspaces["2"], node, ""); err != nil {
		t.Fatalf("emitWiki: %v", err)
	}
	if _, known := run.cur.Items["tapd:2:wiki:A"]; known {
		t.Fatal("cursor advanced past a failed ingest")
	}
	if !run.cur.Retry["tapd:2:wiki:A"] {
		t.Fatal("failed item not scheduled for retry")
	}
}

func TestReconcileSkipsEmptyListing(t *testing.T) {
	handler := &recordingHandler{}
	run := newSyncRunForTest("https://api.example.com", cursor{
		FullSyncBaseline: map[string]cursorItem{
			"tapd:2:wiki:1":  {FP: "1", Path: "Wiki/A"},
			"tapd:2:story:1": {FP: "1"},
		},
	}, true, handler)
	sel := mustSelection(t, "ws:2")
	if err := run.reconcile(sel); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if len(handler.emitted()) != 0 {
		t.Fatalf("empty listing deleted inventory: %+v", handler.emitted())
	}
}

func TestDeletedWikiScopeUsesRootID(t *testing.T) {
	run := newSyncRunForTest("https://api.example.com", cursor{}, true, &recordingHandler{})
	ws := mustSelection(t, "ws:2:wiki:101", "ws:2:wiki:102").workspaces["2"]
	// The stored path still carries the old root name; the root ID is stable.
	if !run.deletedWikiInScope("2", cursorItem{Root: "101", Path: "Wiki/Old/X"}, ws) {
		t.Fatal("expected root 101 item to be in scope")
	}
	if run.deletedWikiInScope("2", cursorItem{Root: "999", Path: "Wiki/A/X"}, ws) {
		t.Fatal("unselected root must not be in scope")
	}
}

func TestCheckpointKeepsPreviousSyncAnchor(t *testing.T) {
	handler := &recordingHandler{}
	run := newSyncRunForTest("https://api.example.com", cursor{}, false, handler)
	anchor := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	run.lastSync = anchor
	if err := run.checkpoint(); err != nil {
		t.Fatalf("checkpoint: %v", err)
	}
	if len(handler.checkpoints) != 1 {
		t.Fatalf("checkpoints = %d", len(handler.checkpoints))
	}
	if !handler.checkpoints[0].LastSyncTime.Equal(anchor) {
		t.Fatalf("checkpoint advanced the anchor to %v", handler.checkpoints[0].LastSyncTime)
	}
}

func TestDeletionRequiresRetryOnFailure(t *testing.T) {
	handler := &recordingHandler{}
	run := newSyncRunForTest("https://api.example.com", cursor{
		Items: map[string]cursorItem{"tapd:2:story:1": {FP: "1"}},
	}, false, handler)
	if err := run.emitDeletion("tapd:2:story:1"); err != nil {
		t.Fatalf("emitDeletion: %v", err)
	}
	items := handler.emitted()
	if len(items) != 1 || !items[0].RetryOnFailure || !items[0].IsDeleted {
		t.Fatalf("items = %+v", items)
	}
	if _, known := run.cur.Items["tapd:2:story:1"]; known {
		t.Fatal("deleted item still in cursor")
	}
}

func TestIncrementalWikiDeletionIsDetectedAndGuarded(t *testing.T) {
	// The complete metadata listing only returns "kept"; "gone" is missing.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tapd_wikis" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.URL.Query().Get("cursor") != "" {
			_, _ = w.Write([]byte(`{"status":1,"data":[],"info":"success"}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":1,"data":[{"Wiki":{"id":"kept","name":"kept","parent_wiki_id":"0","modified":"2026-12-01 10:00:00","markdown_description":"# kept"}}],"info":"success"}`))
	}))
	defer server.Close()

	handler := &recordingHandler{}
	run := newSyncRunForTest(server.URL, cursor{
		Items: map[string]cursorItem{
			"tapd:2:wiki:kept": {FP: "2026-12-01 10:00:00", Path: "Wiki/kept"},
			"tapd:2:wiki:gone": {FP: "2026-11-01 10:00:00", Path: "Wiki/gone"},
		},
	}, false, handler)
	run.lastSync = time.Now().Add(-time.Hour)
	if err := run.syncWikiIncremental(mustSelection(t, "ws:2").workspaces["2"]); err != nil {
		t.Fatalf("syncWikiIncremental: %v", err)
	}
	deleted := map[string]bool{}
	for _, item := range handler.emitted() {
		if item.IsDeleted {
			deleted[item.ExternalID] = true
		}
	}
	if !deleted["tapd:2:wiki:gone"] {
		t.Fatalf("missing deletion for gone page: %+v", handler.emitted())
	}
	if deleted["tapd:2:wiki:kept"] {
		t.Fatal("deleted a page that still exists")
	}
}

func TestIncrementalWikiEmptyListingDoesNotDelete(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":1,"data":[],"info":"success"}`))
	}))
	defer server.Close()

	handler := &recordingHandler{}
	run := newSyncRunForTest(server.URL, cursor{
		Items: map[string]cursorItem{"tapd:2:wiki:1": {FP: "1", Path: "Wiki/1"}},
	}, false, handler)
	run.lastSync = time.Now().Add(-time.Hour)
	if err := run.syncWikiIncremental(mustSelection(t, "ws:2").workspaces["2"]); err != nil {
		t.Fatalf("syncWikiIncremental: %v", err)
	}
	if len(handler.emitted()) != 0 {
		t.Fatalf("empty listing deleted inventory: %+v", handler.emitted())
	}
}

// TestIncrementalWikiEmitsNewlySelectedRoot covers the case where a wiki root
// is added to an existing data source selection. The root's pages have not been
// modified in TAPD recently, so the modified-time filter returns nothing; the
// connector must detect the scope change and traverse the new root in full.
func TestIncrementalWikiEmitsNewlySelectedRoot(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/tapd_wikis" && r.URL.Query().Get("id") != "" {
			id := r.URL.Query().Get("id")
			desc := ""
			if id == "654321" {
				desc = `,"markdown_description":"# page"`
			}
			_, _ = w.Write([]byte(`{"status":1,"data":[{"Wiki":{"id":"` + id + `","name":"新建范围","parent_wiki_id":"0","modified":"2025-01-01 00:00:00"` + desc + `}}],"info":"success"}`))
			return
		}
		if r.URL.Path == "/tapd_wikis" && r.URL.Query().Get("cursor") == "" {
			_, _ = w.Write([]byte(`{"status":1,"data":[
				{"Wiki":{"id":"123456","name":"新建范围","parent_wiki_id":"0","modified":"2025-01-01 00:00:00"}},
				{"Wiki":{"id":"654321","name":"页面","parent_wiki_id":"123456","modified":"2025-01-01 00:00:00","markdown_description":"# page"}}
			],"info":"success"}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":1,"data":[],"info":"success"}`))
	}))
	defer server.Close()

	handler := &recordingHandler{}
	// Cursor from previous runs: the ROOT selection is new, so WikiRoots has
	// no entry for it yet and no items were ever synced under it.
	run := newSyncRunForTest(server.URL, cursor{}, false, handler)
	run.lastSync = time.Now().Add(-time.Hour)

	if err := run.syncWorkspace(mustSelection(t, "ws:2:wiki:123456").workspaces["2"]); err != nil {
		t.Fatalf("syncWorkspace: %v", err)
	}
	if !run.scopeUpgrade["123456"] {
		t.Fatalf("expected ROOT to be marked as scope upgrade")
	}
	if len(handler.emitted()) != 2 {
		t.Fatalf("emitted = %d, want 2 (root + child): %+v", len(handler.emitted()), handler.emitted())
	}
}

// TestIncrementalWikiReparentedRootIsWalkedInFull covers a root whose logical
// tree path changed (renamed or moved) after the last run: its subtree must be
// re-walked even though TAPD reports no recent modification.
func TestIncrementalWikiReparentedRootIsWalkedInFull(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/tapd_wikis" && r.URL.Query().Get("id") != "" {
			id := r.URL.Query().Get("id")
			desc := ""
			if id == "654321" {
				desc = `,"markdown_description":"# page"`
			}
			_, _ = w.Write([]byte(`{"status":1,"data":[{"Wiki":{"id":"` + id + `","name":"页面","parent_wiki_id":"123456","modified":"2025-01-01 00:00:00"` + desc + `}}],"info":"success"}`))
			return
		}
		if r.URL.Path == "/tapd_wikis" && r.URL.Query().Get("cursor") == "" {
			_, _ = w.Write([]byte(`{"status":1,"data":[
				{"Wiki":{"id":"123456","name":"改名后","parent_wiki_id":"0","modified":"2025-01-01 00:00:00"}},
				{"Wiki":{"id":"654321","name":"页面","parent_wiki_id":"123456","modified":"2025-01-01 00:00:00","markdown_description":"# page"}}
			],"info":"success"}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":1,"data":[],"info":"success"}`))
	}))
	defer server.Close()

	handler := &recordingHandler{}
	run := newSyncRunForTest(server.URL, cursor{
		WikiRoots: map[string]string{"2:123456": "Wiki/改名前"},
	}, false, handler)
	run.lastSync = time.Now().Add(-time.Hour)

	if err := run.syncWorkspace(mustSelection(t, "ws:2:wiki:123456").workspaces["2"]); err != nil {
		t.Fatalf("syncWorkspace: %v", err)
	}
	if !run.scopeUpgrade["123456"] {
		t.Fatalf("expected ROOT to be marked as scope upgrade")
	}
	if len(handler.emitted()) != 2 {
		t.Fatalf("emitted = %d, want 2: %+v", len(handler.emitted()), handler.emitted())
	}
}
