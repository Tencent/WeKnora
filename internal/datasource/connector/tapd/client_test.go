package tapd

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
)

func TestMain(m *testing.M) {
	// Connector base URLs pass the same SSRF validator as production. The test
	// servers bind to loopback, so allow it for this package's test binary.
	_ = os.Setenv("SSRF_WHITELIST", "127.0.0.1,localhost")
	os.Exit(m.Run())
}

func testConfig(serverURL string) config {
	return config{baseURL: strings.TrimRight(serverURL, "/"), apiUser: "api-user", apiPassword: "api-secret"}
}

func newTestClient(serverURL string) *client {
	c := newClient(testConfig(serverURL))
	c.interval = 0
	c.retryBase = time.Millisecond
	return c
}

type recordingHandler struct {
	mu          sync.Mutex
	items       []types.FetchedItem
	checkpoints []*types.SyncCursor
	unchanged   int
}

func (h *recordingHandler) Emit(_ context.Context, item types.FetchedItem) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.items = append(h.items, item)
	return nil
}

func (h *recordingHandler) Checkpoint(_ context.Context, cursor *types.SyncCursor) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.checkpoints = append(h.checkpoints, cursor)
	return nil
}

func (h *recordingHandler) RecordUnchanged() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.unchanged++
}

func (h *recordingHandler) emitted() []types.FetchedItem {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]types.FetchedItem(nil), h.items...)
}

type failingEmitHandler struct {
	err error
}

func (h *failingEmitHandler) Emit(context.Context, types.FetchedItem) error { return h.err }
func (h *failingEmitHandler) Checkpoint(context.Context, *types.SyncCursor) error {
	return nil
}

// ---------------------------------------------------------------------------
// Configuration and identifiers
// ---------------------------------------------------------------------------

func TestParseConfigPrefersCredentialsAndDefaultsBaseURL(t *testing.T) {
	ds := &types.DataSourceConfig{
		Credentials: map[string]interface{}{
			"api_user":     " user ",
			"api_password": "secret",
		},
		Settings: map[string]interface{}{"base_url": "http://127.0.0.1:12345/"},
	}
	cfg, err := parseConfig(ds)
	if err != nil {
		t.Fatalf("parseConfig: %v", err)
	}
	if cfg.apiUser != "user" || cfg.apiPassword != "secret" {
		t.Fatalf("credentials = %+v", cfg)
	}
	if cfg.baseURL != "http://127.0.0.1:12345" {
		t.Fatalf("baseURL = %q", cfg.baseURL)
	}
}

func TestParseConfigRejectsMissingCredentials(t *testing.T) {
	_, err := parseConfig(&types.DataSourceConfig{})
	if !errors.Is(err, datasource.ErrInvalidCredentials) {
		t.Fatalf("err = %v, want ErrInvalidCredentials", err)
	}
}

func TestParseConfigAcceptsAccessToken(t *testing.T) {
	cfg, err := parseConfig(&types.DataSourceConfig{
		Credentials: map[string]interface{}{"access_token": "token"},
	})
	if err != nil {
		t.Fatalf("parseConfig: %v", err)
	}
	if cfg.usesBasicAuth() {
		t.Fatal("expected bearer auth")
	}
	if cfg.scope() == "" {
		t.Fatal("scope must not be empty")
	}
}

func TestParseResourceRef(t *testing.T) {
	cases := []struct {
		raw     string
		kind    string
		wikiID  string
		wantErr bool
	}{
		{"ws:47500486", kindProject, "", false},
		{"ws:47500486:wiki", kindWiki, "", false},
		{"ws:47500486:wiki:1147500486001014640", kindWiki, "1147500486001014640", false},
		{"ws:47500486:stories", kindStories, "", false},
		{"ws:47500486:bugs", kindBugs, "", false},
		{"ws:47500486:tasks", kindTasks, "", false},
		{"ws:47500486:documents", kindDocuments, "", false},
		{"ws:abc", "", "", true},
		{"ws:1:unknown", "", "", true},
		{"ws:1:stories:2", "", "", true},
		{"wiki:1", "", "", true},
	}
	for _, tc := range cases {
		ref, err := parseResourceRef(tc.raw)
		if tc.wantErr {
			if err == nil {
				t.Errorf("%s: expected error", tc.raw)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", tc.raw, err)
			continue
		}
		if ref.Kind != tc.kind || ref.WikiID != tc.wikiID || ref.WorkspaceID != "47500486" {
			t.Errorf("%s: %+v", tc.raw, ref)
		}
	}
}

func TestWikiPaths(t *testing.T) {
	tree := map[string]wiki{
		"a": {ID: "a", Name: "A", ParentWikiID: "0"},
		"b": {ID: "b", Name: "B", ParentWikiID: "a"},
		"c": {ID: "c", Name: "C", ParentWikiID: "b"},
	}
	if got := wikiFolderPath(tree, "c"); got != "Wiki/A/B" {
		t.Errorf("folder = %q", got)
	}
	if got := wikiNodePath(tree, "c"); got != "Wiki/A/B/C" {
		t.Errorf("path = %q", got)
	}
	if got := joinKnowledgePath("项目", wikiFolderPath(tree, "c"), markdownFileName("C")); got != "项目/Wiki/A/B/C.md" {
		t.Errorf("file name = %q", got)
	}
}

func TestResolveDocumentName(t *testing.T) {
	cases := []struct {
		name, disposition, contentType, tapdType, want string
	}{
		{"报告.docx", "", "", "", "报告.docx"},
		{"在线文档", "", "", "word", "在线文档.docx"},
		{"思维导图", "", "", "mindmap", "思维导图.xmind"},
		{"download", "spec.pdf", "application/pdf", "", "spec.pdf"},
		{"download", "", "application/pdf", "", "download.pdf"},
		{"archive.zip", "", "application/zip", "", ""},
	}
	for _, tc := range cases {
		if got := resolveDocumentName(tc.name, tc.disposition, tc.contentType, tc.tapdType); got != tc.want {
			t.Errorf("resolveDocumentName(%q,%q,%q,%q) = %q, want %q",
				tc.name, tc.disposition, tc.contentType, tc.tapdType, got, tc.want)
		}
	}
}

func TestWorkItemMarkdown(t *testing.T) {
	body := workItemMarkdown(kindBugs, "47500486", "https://api.tapd.cn", workItem{
		ID:          "1147500486001019021",
		Title:       "线上问题",
		Description: "<p>无法<strong>接单</strong></p>",
		Status:      "new",
		Owner:       "张三",
		Created:     "2026-12-01 10:00:00",
		Modified:    "2026-12-01 11:00:00",
		Severity:    "serious",
	})
	text := string(body)
	for _, want := range []string{"# 线上问题", "| 类型 | 缺陷 |", "**接单**", "bugtrace/bugs/view/1147500486001019021"} {
		if !strings.Contains(text, want) {
			t.Errorf("markdown missing %q:\n%s", want, text)
		}
	}
}

// ---------------------------------------------------------------------------
// Client
// ---------------------------------------------------------------------------

func TestListWikisCursorPaginationAndBasicAuth(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		user, pass, ok := r.BasicAuth()
		if !ok || user != "api-user" || pass != "api-secret" {
			t.Errorf("basic auth = %q/%q ok=%v", user, pass, ok)
		}
		if r.URL.Path != "/tapd_wikis" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.URL.Query().Get("workspace_id") != "47500486" {
			t.Errorf("workspace_id = %s", r.URL.Query().Get("workspace_id"))
		}
		if r.URL.Query().Get("modified") != ">2026-12-01 10:00:00" {
			t.Errorf("modified = %s", r.URL.Query().Get("modified"))
		}
		switch r.URL.Query().Get("cursor") {
		case "":
			_, _ = w.Write([]byte(`{"status":1,"data":[{"Wiki":{"id":"2","name":"B"}},{"Wiki":{"id":"1","name":"A"}}],"info":"success"}`))
		case "1":
			_, _ = w.Write([]byte(`{"status":1,"data":[{"Wiki":{"id":"0","name":"Z"}}],"info":"success"}`))
		default:
			_, _ = w.Write([]byte(`{"status":1,"data":[],"info":"success"}`))
		}
	}))
	defer server.Close()

	c := newTestClient(server.URL)
	var got []string
	err := c.listWikis(context.Background(), "47500486", "", time.Date(2026, 12, 1, 10, 0, 0, 0, tapdLocation),
		wikiMetaFields, func(node wiki) error {
			got = append(got, node.ID)
			return nil
		})
	if err != nil {
		t.Fatalf("listWikis: %v", err)
	}
	if strings.Join(got, ",") != "2,1,0" {
		t.Fatalf("ids = %v", got)
	}
	if calls != 3 {
		t.Fatalf("calls = %d", calls)
	}
}

func TestBearerAuth(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer token-123" {
			t.Errorf("authorization = %q", got)
		}
		_, _ = w.Write([]byte(`{"status":1,"data":[],"info":"success"}`))
	}))
	defer server.Close()

	cfg := testConfig(server.URL)
	cfg.apiUser, cfg.apiPassword, cfg.accessToken = "", "", "token-123"
	c := newClient(cfg)
	c.interval = 0
	if err := c.listRemoved(context.Background(), "1", kindStories, time.Time{}, func(removedItem) error { return nil }); err != nil {
		t.Fatalf("listRemoved: %v", err)
	}
}

func TestRetryOnRateLimit(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"status":429,"info":"too many requests"}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":1,"data":[],"info":"success"}`))
	}))
	defer server.Close()

	c := newTestClient(server.URL)
	if err := c.listWikis(context.Background(), "1", "", time.Time{}, wikiMetaFields, func(wiki) error { return nil }); err != nil {
		t.Fatalf("listWikis: %v", err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d", calls)
	}
}

func TestAuthErrorClassification(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":403,"info":"api account not allowed","data":""}`))
	}))
	defer server.Close()

	c := newTestClient(server.URL)
	err := c.listWorkItems(context.Background(), "1", workItemKindForTesting(t), time.Time{}, func(workItem) error { return nil })
	if !errors.Is(err, datasource.ErrInvalidCredentials) {
		t.Fatalf("err = %v, want ErrInvalidCredentials", err)
	}
	if reason := reasonOf(err); reason != reasonAuth {
		t.Fatalf("reason = %s", reason)
	}
}

func workItemKindForTesting(t *testing.T) workItemKind {
	t.Helper()
	kind, ok := workItemKindFor(kindStories)
	if !ok {
		t.Fatal("stories kind missing")
	}
	return kind
}

func TestListWorkspacesFiltersOrganizations(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":1,"data":[
			{"Workspace":{"id":"1","name":"公司","category":"organization"}},
			{"Workspace":{"id":"2","name":"象柚系统","category":"project"}},
			{"Workspace":{"id":"3","name":"另一个项目","category":"project"}}
		],"info":"success"}`))
	}))
	defer server.Close()

	projects, err := newTestClient(server.URL).listWorkspaces(context.Background())
	if err != nil {
		t.Fatalf("listWorkspaces: %v", err)
	}
	if len(projects) != 2 || projects[0].ID != "3" {
		t.Fatalf("projects = %+v", projects)
	}
}

func TestDownloadRedirectIsRejected(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/login", http.StatusFound)
	}))
	defer server.Close()

	c := newTestClient(server.URL)
	_, _, _, err := c.download(context.Background(), server.URL+"/doc", 1024)
	if !errors.Is(err, errDownloadRedirect) {
		t.Fatalf("err = %v, want errDownloadRedirect", err)
	}
	if reason := reasonOf(err); reason != reasonLoginRequired {
		t.Fatalf("reason = %s", reason)
	}
}

func TestDocumentDisposition(t *testing.T) {
	cases := map[string]string{
		"attachment; filename=\"a.pdf\"":                       "a.pdf",
		"attachment; filename*=UTF-8''%E6%8A%A5%E5%91%8A.docx": "报告.docx",
		"": "",
	}
	for header, want := range cases {
		if got := parseDocumentDisposition(header); got != want {
			t.Errorf("parse(%q) = %q, want %q", header, got, want)
		}
	}
}

func TestScopeStableAcrossTokenRotation(t *testing.T) {
	first := config{baseURL: "https://api.tapd.cn", accessToken: "token-a"}
	second := config{baseURL: "https://api.tapd.cn", accessToken: "token-b"}
	if first.scope() != second.scope() {
		t.Fatalf("token rotation changed the cursor scope: %s != %s", first.scope(), second.scope())
	}
	other := config{baseURL: "https://tapd.example.com", accessToken: "token-a"}
	if first.scope() == other.scope() {
		t.Fatal("different deployments must not share a cursor scope")
	}
}
