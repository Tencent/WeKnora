package dingtalk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

func TestDriveClientUsesCurrentAPIsAndVersionedSignedDownload(t *testing.T) {
	var server *httptest.Server
	downloads, signatures := 0, 0
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/v1.0/oauth2/accessToken" && r.URL.Path != "/object" {
			if r.Header.Get("x-acs-dingtalk-access-token") != "token" || r.URL.Query().Get("unionId") != "union/user" {
				t.Errorf("missing authentication: %s", r.URL)
			}
		}
		switch r.URL.Path {
		case "/v1.0/oauth2/accessToken":
			_, _ = fmt.Fprint(w, `{"accessToken":"token","expireIn":7200}`)
		case "/v1.0/drive/spaces":
			if r.URL.Query().Get("spaceType") != "org" {
				t.Error("must list only team spaces")
			}
			if r.URL.Query().Get("nextToken") == "" {
				_, _ = fmt.Fprint(w, `{"spaces":[
					{"spaceId":"1","spaceName":"Team","spaceType":"org"}],"nextToken":"page 2"}`)
			} else {
				_, _ = fmt.Fprint(w, `{"spaces":[{"spaceId":"2","spaceName":"Other","spaceType":"org"}]}`)
			}
		case "/v1.0/storage/spaces/1/dentries":
			if r.URL.Query().Get("parentId") != "0" || r.URL.Query().Get("maxResults") != "50" {
				t.Errorf("bad list query %v", r.URL.Query())
			}
			_, _ = fmt.Fprint(w, `{"dentries":[{"id":"3","spaceId":"1","parentId":"0",
     "type":"FILE","name":"plan.pdf","version":7}],"nextToken":"more"}`)
		case "/v1.0/storage/spaces/1/dentries/3/query":
			if r.Method != http.MethodPost {
				t.Errorf("file info method %s", r.Method)
			}
			_, _ = fmt.Fprint(w, `{"dentry":{"id":"3","spaceId":"1","type":"FILE","name":"plan.pdf","version":7}}`)
		case "/v1.0/storage/spaces/1/dentries/3/downloadInfos/query":
			if r.Method != http.MethodPost {
				t.Errorf("download info method %s", r.Method)
			}
			var body struct {
				Option struct {
					Version        int64 `json:"version"`
					PreferIntranet bool  `json:"preferIntranet"`
				} `json:"option"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if body.Option.Version != 7 || body.Option.PreferIntranet {
				t.Errorf("incorrect download options %+v", body)
			}
			signatures++
			_, _ = fmt.Fprintf(w, `{"protocol":"HEADER_SIGNATURE","headerSignatureInfo":{
     "resourceUrls":[%q],"headers":{"X-Signed":"signature"}}}`, server.URL+"/object")
		case "/object":
			if r.Header.Get("X-Signed") != "signature" || r.Header.Get("x-acs-dingtalk-access-token") != "" {
				t.Error("incorrect signed download headers")
			}
			downloads++
			if downloads == 1 {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_, _ = fmt.Fprint(w, "%PDF-data")
		default:
			t.Errorf("unexpected API: %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	c := testClient(server)
	spaces, err := c.listDriveSpaces(context.Background())
	if err != nil || len(spaces) != 2 {
		t.Fatalf("spaces=%+v err=%v", spaces, err)
	}
	files, next, err := c.listDriveFilesPage(context.Background(), "1", "0", "")
	if err != nil || len(files) != 1 || next != "more" {
		t.Fatalf("files=%+v next=%q err=%v", files, next, err)
	}
	file, err := c.getDriveFile(context.Background(), "1", "3")
	if err != nil || file.Version != 7 {
		t.Fatalf("file=%+v err=%v", file, err)
	}
	body, err := c.downloadDriveFile(context.Background(), "1", "3", 7)
	if err != nil || string(body) != "%PDF-data" || signatures != 2 {
		t.Fatalf("body=%q signatures=%d err=%v", body, signatures, err)
	}
}

func TestDriveClientRejectsIncompleteOrForeignListings(t *testing.T) {
	for _, response := range []string{
		`{}`, `{"dentries":null}`,
		`{"dentries":[{"id":"1","spaceId":"other"}]}`,
		`{"dentries":[{"id":"1","parentId":"other"}]}`,
	} {
		t.Run(response, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprint(w, response)
			}))
			defer server.Close()
			c := testClient(server)
			c.token = "token"
			c.tokenExpiry = parseDingTalkTime("2099-01-01T00:00:00Z")
			if _, _, err := c.listDriveFilesPage(context.Background(), "space", "0", ""); err == nil {
				t.Fatal("accepted an incomplete/foreign listing")
			}
		})
	}
}

type driveMock struct {
	pages       map[string][]driveFile
	next        map[string]string
	listErr     map[string]error
	downloadErr map[string]error
	downloads   []string
}

func (m *driveMock) listDriveSpaces(context.Context) ([]driveSpace, error) {
	return []driveSpace{{ID: "1", Name: "Team"}, {ID: "2", Name: "Other"}}, nil
}

func (m *driveMock) listDriveFilesPage(_ context.Context, s, p, n string) ([]driveFile, string, error) {
	k := s + ":" + p + ":" + n
	return m.pages[k], m.next[k], m.listErr[k]
}

func (m *driveMock) getDriveFile(_ context.Context, s, id string) (driveFile, error) {
	for _, files := range m.pages {
		for _, f := range files {
			if f.ID == id && (f.SpaceID == "" || f.SpaceID == s) {
				return f, nil
			}
		}
	}
	return driveFile{}, datasource.ErrResourceNotFound
}

func (m *driveMock) downloadDriveFile(_ context.Context, s, id string, _ int64) ([]byte, error) {
	key := s + ":" + id
	m.downloads = append(m.downloads, key)
	if err := m.downloadErr[key]; err != nil {
		return nil, err
	}
	return []byte("file content"), nil
}

func driveTestConfig() *types.DataSourceConfig {
	return &types.DataSourceConfig{
		Type:        types.ConnectorTypeDingTalkDrive,
		Credentials: map[string]interface{}{"client_id": "app", "client_secret": "secret", "operator_id": "operator"},
		ResourceIDs: []string{"1"},
	}
}

func driveTestConnector(m *driveMock) *DriveConnector {
	return &DriveConnector{newAPI: func(*config) driveAPI { return m }}
}

func driveTestFile(id string) driveFile {
	return driveFile{
		ID: id, SpaceID: "1", Name: id + ".pdf", Path: "/Team/" + id + ".pdf",
		Type: "FILE", Version: 1, ModifiedTime: "2026-12-04T10:00Z",
	}
}

type driveTestHandler struct {
	items     []types.FetchedItem
	last      *types.SyncCursor
	reject    string
	stop      error
	unchanged int
}

func (h *driveTestHandler) Emit(_ context.Context, i types.FetchedItem) error {
	if h.stop != nil {
		return h.stop
	}
	h.items = append(h.items, i)
	if i.ExternalID == h.reject {
		return datasource.ErrItemIngestFailed
	}
	return nil
}

func (h *driveTestHandler) Checkpoint(_ context.Context, c *types.SyncCursor) error {
	h.last = c
	return nil
}
func (h *driveTestHandler) RecordUnchanged() { h.unchanged++ }

func TestDriveStreamIncrementalVersionFailureAndDeletion(t *testing.T) {
	a, b := driveTestFile("a"), driveTestFile("b")
	m := &driveMock{pages: map[string][]driveFile{"1:0:": {a, b}}}
	c, ds := driveTestConnector(m), driveTestConfig()
	h := &driveTestHandler{}
	first, err := c.FetchStream(context.Background(), ds, nil, h)
	if err != nil || len(h.items) != 2 {
		t.Fatalf("items=%d err=%v", len(h.items), err)
	}
	if h.items[0].FileName != "Team/a.pdf" || h.items[0].Metadata["channel"] != types.ChannelDingtalkDrive {
		t.Fatalf("identity=%+v", h.items[0])
	}
	// The timestamp and size stay the same; the storage version changes.
	a.Version = 2
	m.pages["1:0:"] = []driveFile{a, b}
	m.downloadErr = map[string]error{"1:a": errors.New("denied")}
	m.downloads = nil
	h = &driveTestHandler{}
	second, err := c.FetchStream(context.Background(), ds, first, h)
	if err != nil || len(h.items) != 1 || h.items[0].Metadata["error"] == "" || h.unchanged != 1 {
		t.Fatalf("items=%+v unchanged=%d err=%v", h.items, h.unchanged, err)
	}
	m.downloadErr = nil
	m.downloads = nil
	h = &driveTestHandler{}
	third, err := c.FetchStream(context.Background(), ds, second, h)
	if err != nil || !reflect.DeepEqual(m.downloads, []string{"1:a"}) {
		t.Fatalf("downloads=%v err=%v", m.downloads, err)
	}
	m.pages["1:0:"] = []driveFile{a}
	h = &driveTestHandler{}
	_, err = c.FetchStream(context.Background(), ds, third, h)
	if err != nil || len(h.items) != 1 || !h.items[0].IsDeleted || h.items[0].ExternalID != "1:b" {
		t.Fatalf("items=%+v err=%v", h.items, err)
	}
}

func TestDriveIncompleteTraversalNeverDeletesAndResumesFullSync(t *testing.T) {
	a, b := driveTestFile("a"), driveTestFile("b")
	m := &driveMock{pages: map[string][]driveFile{"1:0:": {a, b}}}
	c, ds := driveTestConnector(m), driveTestConfig()
	first, err := c.FetchStream(context.Background(), ds, nil, &driveTestHandler{})
	if err != nil {
		t.Fatal(err)
	}
	m.pages["1:0:"] = []driveFile{a}
	m.next = map[string]string{"1:0:": "page2"}
	m.listErr = map[string]error{"1:0:page2": errors.New("permission denied")}
	m.downloads = nil
	h := &driveTestHandler{}
	_, err = c.FetchFullStream(context.Background(), ds, first, h)
	if err == nil || h.last == nil {
		t.Fatalf("missing error/checkpoint: %v", err)
	}
	for _, i := range h.items {
		if i.IsDeleted {
			t.Fatal("deletion from incomplete listing")
		}
	}
	// Resume from the complete checkpoint; a must not download again, and the
	// old baseline must still report b's deletion after the listing completes.
	snapshot := h.last
	m.next = nil
	m.listErr = nil
	m.downloads = nil
	h = &driveTestHandler{}
	_, err = c.FetchFullStream(context.Background(), ds, snapshot, h)
	if err != nil || len(m.downloads) != 0 || len(h.items) != 1 ||
		!h.items[0].IsDeleted || h.items[0].ExternalID != "1:b" {
		t.Fatalf("items=%+v downloads=%v err=%v", h.items, m.downloads, err)
	}
}

func TestDriveIngestFailureRetriesAndFatalEmitStops(t *testing.T) {
	m := &driveMock{pages: map[string][]driveFile{"1:0:": {driveTestFile("a"), driveTestFile("b")}}}
	c, ds := driveTestConnector(m), driveTestConfig()
	h := &driveTestHandler{reject: "1:a"}
	cursor, err := c.FetchFullStream(context.Background(), ds, nil, h)
	if err != nil || len(h.items) != 2 {
		t.Fatalf("items=%v err=%v", h.items, err)
	}
	m.downloads = nil
	_, err = c.FetchStream(context.Background(), ds, cursor, &driveTestHandler{})
	if err != nil || !reflect.DeepEqual(m.downloads, []string{"1:a"}) {
		t.Fatalf("downloads=%v err=%v", m.downloads, err)
	}
	fatal := errors.New("ingestion stopped")
	h = &driveTestHandler{stop: fatal}
	_, err = c.FetchStream(context.Background(), ds, nil, h)
	if !errors.Is(err, fatal) || h.last != nil {
		t.Fatalf("cursor advanced on fatal Emit: %v", err)
	}
}

func TestDriveRetriesFailedDeletionAfterCompletedScan(t *testing.T) {
	for _, full := range []bool{false, true} {
		t.Run(fmt.Sprintf("full=%t", full), func(t *testing.T) {
			ctx := context.Background()
			m := &driveMock{pages: map[string][]driveFile{"1:0:": {driveTestFile("a"), driveTestFile("b")}}}
			c, ds := driveTestConnector(m), driveTestConfig()
			cursor, err := c.FetchStream(ctx, ds, nil, &driveTestHandler{})
			if err != nil {
				t.Fatal(err)
			}
			m.pages["1:0:"] = nil
			fetch := c.FetchStream
			if full {
				fetch = c.FetchFullStream
			}
			h := &driveTestHandler{reject: "1:a"}
			cursor, err = fetch(ctx, ds, cursor, h)
			if err != nil || len(h.items) != 2 || !h.items[0].IsDeleted || !h.items[1].IsDeleted {
				t.Fatalf("one failed deletion must allow the other to complete: items=%v err=%v", h.items, err)
			}
			h = &driveTestHandler{}
			cursor, err = c.FetchStream(ctx, ds, cursor, h)
			if err != nil || len(h.items) != 1 || !h.items[0].IsDeleted || h.items[0].ExternalID != "1:a" ||
				h.items[0].SourceResourceID != "1" {
				t.Fatalf("only the failed deletion should retry: items=%v err=%v", h.items, err)
			}
			h = &driveTestHandler{}
			if _, err := c.FetchFullStream(ctx, ds, cursor, h); err != nil || len(h.items) != 0 {
				t.Fatalf("completed deletions must be removed from the cursor: items=%v err=%v", h.items, err)
			}
		})
	}
}

func TestDrivePickerPaginationAncestorsAndOverlappingSelections(t *testing.T) {
	folder := driveFile{ID: "folder", SpaceID: "1", Name: "Folder", Type: "FOLDER"}
	a := driveTestFile("a")
	unsupported := driveFile{ID: "native", Name: "Native.adoc", Type: "FILE"}
	m := &driveMock{
		pages: map[string][]driveFile{"1:0:": {folder}, "1:0:page2": {unsupported}, "1:folder:": {a}},
		next:  map[string]string{"1:0:": "page2"},
	}
	c, ds := driveTestConnector(m), driveTestConfig()
	resources, err := c.ListResources(context.Background(), ds, "1")
	if err != nil || len(resources) != 1 {
		t.Fatalf("resources=%v err=%v", resources, err)
	}
	children, err := c.ListResources(context.Background(), ds, resources[0].ExternalID)
	if err != nil || len(children) != 1 {
		t.Fatalf("children=%v err=%v", children, err)
	}
	ancestors, err := c.ResolveResourceAncestors(context.Background(), ds, []string{children[0].ExternalID})
	if err != nil || !reflect.DeepEqual(ancestors, []string{"1", resources[0].ExternalID}) {
		t.Fatalf("ancestors=%v err=%v", ancestors, err)
	}
	ds.ResourceIDs = []string{resources[0].ExternalID, "1", children[0].ExternalID}
	_, err = c.FetchStream(context.Background(), ds, nil, &driveTestHandler{})
	if err != nil || !reflect.DeepEqual(m.downloads, []string{"1:a"}) {
		t.Fatalf("overlapping downloads=%v err=%v", m.downloads, err)
	}
}

func TestDrivePaginationCyclesCancellationAndAccountIsolation(t *testing.T) {
	m := &driveMock{next: map[string]string{"1:0:": "same", "1:0:same": "same"}}
	c, ds := driveTestConnector(m), driveTestConfig()
	if _, err := c.ListResources(context.Background(), ds, "1"); err == nil {
		t.Fatal("accepted repeated pagination")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.FetchStream(ctx, ds, nil, &driveTestHandler{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation=%v", err)
	}
	cfg, _ := parseConfig(ds)
	cursor, _ := prepareDriveCursor(nil, cfg, false)
	for _, changed := range []config{
		{ClientID: cfg.ClientID, OperatorID: "other"},
		{ClientID: "other", OperatorID: cfg.OperatorID},
	} {
		for _, full := range []bool{false, true} {
			_, err := prepareDriveCursor(cursor.encode(), &changed, full)
			if !errors.Is(err, datasource.ErrInvalidConfig) ||
				!strings.Contains(err.Error(), "create a new data source") {
				t.Fatalf("full=%t: expected instructions for changing identity, got %v", full, err)
			}
		}
	}
	cfg.ClientSecret = "rotated"
	if _, err := prepareDriveCursor(cursor.encode(), cfg, false); err != nil {
		t.Fatalf("secret rotation must retain the cursor: %v", err)
	}
	for _, raw := range []string{
		"dingtalk:v1?node=doc&workspace=1", "../space",
		driveResourcePrefix + "node=a&workspace=1&ancestor=a", strings.Repeat("a", maxResourceIDBytes+1),
	} {
		if _, err := decodeDriveResource(raw); err == nil {
			t.Fatalf("accepted invalid resource %q", raw)
		}
	}
}

func TestDriveFileLimitAndSpaceQualifiedIdentity(t *testing.T) {
	a, b := driveTestFile("same"), driveTestFile("same")
	a.Size = maxDriveDownloadBytes + 1
	b.SpaceID = "2"
	m := &driveMock{pages: map[string][]driveFile{"1:0:": {a}, "2:0:": {b}}}
	c, ds := driveTestConnector(m), driveTestConfig()
	ds.ResourceIDs = []string{"1", "2"}
	h := &driveTestHandler{}
	_, err := c.FetchStream(context.Background(), ds, nil, h)
	if err != nil || len(h.items) != 2 || h.items[0].ExternalID == h.items[1].ExternalID ||
		h.items[0].Metadata["error_reason_code"] != "dingtalk_drive_file_too_large" ||
		!reflect.DeepEqual(m.downloads, []string{"2:same"}) {
		t.Fatalf("items=%+v downloads=%v err=%v", h.items, m.downloads, err)
	}
}

func TestDriveStreamPreservesExtensionOfLongFilename(t *testing.T) {
	file := driveTestFile("long")
	file.Name = strings.Repeat("文", 67) + ".PDF"
	file.Path = "/Team/" + file.Name
	m := &driveMock{pages: map[string][]driveFile{"1:0:": {file}}}
	h := &driveTestHandler{}
	_, err := driveTestConnector(m).FetchStream(context.Background(), driveTestConfig(), nil, h)
	if err != nil || len(h.items) != 1 {
		t.Fatalf("items=%v err=%v", h.items, err)
	}
	if got, want := h.items[0].FileName, "Team/"+strings.Repeat("文", 66)+".pdf"; got != want || !utf8.ValidString(got) {
		t.Fatalf("filename = %q, want %q", got, want)
	}
}

func TestDriveFileDownloadTimeoutDoesNotAbortFullSync(t *testing.T) {
	m := &driveMock{
		pages:       map[string][]driveFile{"1:0:": {driveTestFile("a"), driveTestFile("b")}},
		downloadErr: map[string]error{"1:a": context.DeadlineExceeded},
	}
	c, ds, h := driveTestConnector(m), driveTestConfig(), &driveTestHandler{}
	cursor, err := c.FetchFullStream(context.Background(), ds, nil, h)
	if err != nil || len(h.items) != 2 || h.items[0].Metadata["error"] == "" || len(h.items[1].Content) == 0 {
		t.Fatalf("items=%v err=%v", h.items, err)
	}
	m.downloadErr, m.downloads = nil, nil
	_, err = c.FetchStream(context.Background(), ds, cursor, &driveTestHandler{})
	if err != nil || !reflect.DeepEqual(m.downloads, []string{"1:a"}) {
		t.Fatalf("downloads=%v err=%v", m.downloads, err)
	}
}

func TestDriveClientMatchesFeishuDownloadBudget(t *testing.T) {
	for _, setting := range []string{"", "1", "1024"} {
		t.Run(setting, func(t *testing.T) {
			t.Setenv("MAX_FILE_SIZE_MB", setting)
			c := NewDriveConnector().newAPI(&config{}).(*client)
			if got := c.maxDownloadBytes(); got != 512<<20 {
				t.Fatalf("cloud download limit=%d, want 512 MiB", got)
			}
			if got := newClient(&config{}).maxDownloadBytes(); got != 64<<20 {
				t.Fatalf("wiki download limit changed to %d", got)
			}
		})
	}
}

func TestDriveAcceptsFilesAboveLegacyLimitAndAtDownloadCap(t *testing.T) {
	t.Setenv("MAX_FILE_SIZE_MB", "1")
	for _, size := range []int64{70 << 20, maxDriveDownloadBytes} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			file := driveTestFile("large")
			file.Size = size
			m := &driveMock{pages: map[string][]driveFile{"1:0:": {file}}}
			h := &driveTestHandler{}
			_, err := driveTestConnector(m).FetchStream(context.Background(), driveTestConfig(), nil, h)
			if err != nil || !reflect.DeepEqual(m.downloads, []string{"1:large"}) || len(h.items[0].Content) == 0 {
				t.Fatalf("downloads=%v items=%v err=%v", m.downloads, h.items, err)
			}
		})
	}
}

func TestDriveTransferEnforcesDownloadCap(t *testing.T) {
	for _, declared := range []bool{true, false} {
		t.Run(fmt.Sprint(declared), func(t *testing.T) {
			c := NewDriveConnector().newAPI(&config{}).(*client)
			length := maxDriveDownloadBytes + 1
			body := ""
			if !declared {
				// Exercise the same bounded transfer path without allocating 512 MiB.
				c.downloadLimit = 1024
				length, body = -1, strings.Repeat("a", 1025)
			}
			c.fileHTTP = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK, ContentLength: length, Header: make(http.Header), Request: r,
					Body: io.NopCloser(strings.NewReader(body)),
				}, nil
			})}
			_, retry, err := c.fetchSigned(context.Background(), downloadTarget{URL: "https://files.example/file.pdf"})
			if !errors.Is(err, errDocumentTooLarge) || retry {
				t.Fatalf("retry=%v err=%v", retry, err)
			}
		})
	}
}

func TestDriveFullSyncRetainsKnownUnsupportedFilesForLaterDeletion(t *testing.T) {
	a := driveTestFile("a")
	m := &driveMock{pages: map[string][]driveFile{"1:0:": {a}}}
	c, ds := driveTestConnector(m), driveTestConfig()
	old, err := c.FetchStream(context.Background(), ds, nil, &driveTestHandler{})
	if err != nil {
		t.Fatal(err)
	}
	a.Extension, a.Name = "adoc", "native.adoc"
	m.pages["1:0:"] = []driveFile{a}
	h := &driveTestHandler{}
	old, err = c.FetchFullStream(context.Background(), ds, old, h)
	if err != nil || len(h.items) != 0 {
		t.Fatalf("items=%v err=%v", h.items, err)
	}
	m.pages["1:0:"] = nil
	h = &driveTestHandler{}
	_, err = c.FetchStream(context.Background(), ds, old, h)
	if err != nil || len(h.items) != 1 || !h.items[0].IsDeleted {
		t.Fatalf("lost deletion baseline: items=%v err=%v", h.items, err)
	}
}

func TestDriveUnavailableFolderOrCycleNeverDeletes(t *testing.T) {
	for _, status := range []string{"EXPIRED", "NORMAL"} {
		t.Run(status, func(t *testing.T) {
			m := &driveMock{pages: map[string][]driveFile{"1:0:": {driveTestFile("a")}}}
			c, ds := driveTestConnector(m), driveTestConfig()
			old, err := c.FetchStream(context.Background(), ds, nil, &driveTestHandler{})
			if err != nil {
				t.Fatal(err)
			}
			folder := driveFile{ID: "folder", Type: "FOLDER", Status: status}
			m.pages["1:0:"] = []driveFile{folder}
			m.pages["1:folder:"] = []driveFile{folder}
			h := &driveTestHandler{}
			if _, err := c.FetchStream(context.Background(), ds, old, h); err == nil {
				t.Fatal("expected unavailable-folder/cycle failure")
			}
			for _, item := range h.items {
				if item.IsDeleted {
					t.Fatal("unsafe deletion")
				}
			}
		})
	}
}

func TestDriveDownloadWhitelistRefusalDoesNotResignOrLeakURL(t *testing.T) {
	const host = "zjk-dualstack.trans.dingtalk.com"
	t.Setenv("SSRF_DNS_WHITELIST_ONLY", "true")
	t.Setenv("SSRF_WHITELIST", "api.dingtalk.com")
	t.Setenv("SSRF_WHITELIST_EXTRA", "")
	utils.ResetSSRFWhitelistForTest()
	t.Cleanup(utils.ResetSSRFWhitelistForTest)

	signatures, transfers, waits := 0, 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1.0/oauth2/accessToken" {
			_, _ = fmt.Fprint(w, `{"accessToken":"token","expireIn":7200}`)
			return
		}
		signatures++
		_, _ = fmt.Fprintf(w, `{"protocol":"HEADER_SIGNATURE","headerSignatureInfo":{
			"resourceUrls":["https://%s/private-file?signature=secret-signature"],"headers":{}}}`, host)
	}))
	defer server.Close()
	c := testClient(server)
	c.sleep = func(context.Context, time.Duration) error { waits++; return nil }
	c.fileHTTP = utils.NewSSRFSafeHTTPClientWithTransport(
		utils.DefaultSSRFSafeHTTPClientConfig(), roundTripFunc(func(r *http.Request) (*http.Response, error) {
			transfers++
			return &http.Response{
				StatusCode: http.StatusOK, Header: make(http.Header), Request: r,
				Body: io.NopCloser(strings.NewReader("%PDF-data")),
			}, nil
		}),
	)
	_, err := c.downloadDriveFile(context.Background(), "1", "a", 1)
	if !errors.Is(err, utils.ErrSSRFHostNotWhitelisted) || signatures != 1 || transfers != 0 || waits != 0 {
		t.Fatalf("err=%v signatures=%d transfers=%d waits=%d", err, signatures, transfers, waits)
	}
	for _, secret := range []string{"private-file", "secret-signature"} {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("signed URL leaked: %v", err)
		}
	}
	code, _ := documentFailureReason(err)
	if code != "dingtalk_ssrf_blocked" {
		t.Fatalf("reason code=%q", code)
	}

	// Updating the operator's allow-list permits the same URL without
	// weakening whitelist-only mode or changing connector credentials.
	utils.SetSSRFWhitelistFromRaw("api.dingtalk.com," + host)
	body, err := c.downloadDriveFile(context.Background(), "1", "a", 1)
	if err != nil || string(body) != "%PDF-data" || transfers != 1 {
		t.Fatalf("body=%q transfers=%d err=%v", body, transfers, err)
	}
	if err := utils.CheckSSRFWhitelistOnly("unrelated.invalid"); err == nil {
		t.Fatal("updating the download host disabled whitelist-only enforcement")
	}
}

func TestDriveSyncClassifiesWhitelistFailureAndKeepsFileRetryable(t *testing.T) {
	m := &driveMock{
		pages:       map[string][]driveFile{"1:0:": {driveTestFile("a")}},
		downloadErr: map[string]error{"1:a": fmt.Errorf("download: %w", utils.ErrSSRFHostNotWhitelisted)},
	}
	c, ds := driveTestConnector(m), driveTestConfig()
	h := &driveTestHandler{}
	cursor, err := c.FetchStream(context.Background(), ds, nil, h)
	if err != nil || cursor == nil || len(h.items) != 1 {
		t.Fatalf("items=%v cursor=%v err=%v", h.items, cursor, err)
	}
	if code := h.items[0].Metadata["error_reason_code"]; code != "dingtalk_ssrf_blocked" {
		t.Fatalf("sync reason=%q", code)
	}
	const fallback = "The DingTalk download URL was blocked by the SSRF policy"
	if reason := h.items[0].Metadata["error_reason"]; reason != fallback {
		t.Fatalf("unexpected sync-log fallback: %s", reason)
	}
	wikiFailure := failedDocument("resource", "workspace", node{ID: "doc"}, m.downloadErr["1:a"])
	if wikiFailure.Metadata["error_reason_code"] != "dingtalk_ssrf_blocked" {
		t.Fatal("wiki attachment downloads must use the same classification")
	}
	m.downloadErr, m.downloads = nil, nil
	h = &driveTestHandler{}
	_, err = c.FetchStream(context.Background(), ds, cursor, h)
	if err != nil || !reflect.DeepEqual(m.downloads, []string{"1:a"}) || len(h.items[0].Content) == 0 {
		t.Fatalf("downloads=%v items=%v err=%v", m.downloads, h.items, err)
	}
}

func TestDriveRateLimitKeepsFailedFileRetryable(t *testing.T) {
	a, b := driveTestFile("a"), driveTestFile("b")
	m := &driveMock{pages: map[string][]driveFile{"1:0:": {a, b}}}
	c, ds := driveTestConnector(m), driveTestConfig()
	h := &driveTestHandler{}
	first, err := c.FetchStream(context.Background(), ds, nil, h)
	if err != nil || len(h.items) != 2 {
		t.Fatalf("initial items=%d err=%v", len(h.items), err)
	}
	a.Version = 2
	m.pages["1:0:"] = []driveFile{a, b}
	m.downloadErr = map[string]error{"1:a": fmt.Errorf("download info: %w", datasource.ErrRateLimited)}
	m.downloads = nil
	h = &driveTestHandler{}
	second, err := c.FetchStream(context.Background(), ds, first, h)
	if err != nil || second == nil || len(h.items) != 1 || h.unchanged != 1 ||
		h.items[0].IsDeleted || h.items[0].Metadata["error_reason_code"] != "dingtalk_rate_limited" ||
		h.items[0].Metadata["error_reason"] != rateLimitedMessage {
		t.Fatalf("limited items=%+v unchanged=%d err=%v", h.items, h.unchanged, err)
	}
	m.downloadErr, m.downloads = nil, nil
	h = &driveTestHandler{}
	third, err := c.FetchStream(context.Background(), ds, second, h)
	if err != nil || third == nil || !reflect.DeepEqual(m.downloads, []string{"1:a"}) ||
		len(h.items) != 1 || h.items[0].IsDeleted || len(h.items[0].Content) == 0 {
		t.Fatalf("recovered downloads=%v items=%+v err=%v", m.downloads, h.items, err)
	}
	m.downloads = nil
	h = &driveTestHandler{}
	_, err = c.FetchStream(context.Background(), ds, third, h)
	if err != nil || len(m.downloads) != 0 || len(h.items) != 0 || h.unchanged != 2 {
		t.Fatalf("duplicate downloads=%v items=%+v unchanged=%d err=%v", m.downloads, h.items, h.unchanged, err)
	}
}
