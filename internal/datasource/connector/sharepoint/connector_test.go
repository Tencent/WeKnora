package sharepoint

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (fn roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestSharePointFilter(t *testing.T) {
	f, e := parseFilter(map[string]any{"include_extensions": ".PDF, pdf DOCX", "exclude_extensions": []any{"docx"}})
	if e != nil {
		t.Fatal(e)
	}
	for _, s := range []string{"x.docx", "pdf", "report.pdf.exe", "report.xlsx", ".pdf", "x."} {
		if f.matches(s) {
			t.Fatal(s)
		}
	}
	if !f.matches("报告.v1.PdF") {
		t.Fatal("case insensitive suffix")
	}
	for _, x := range []any{",", "*.pdf", "x/y", "x.pdf", []any{3}, "pdf，md", nil, []string{""}, "exe"} {
		if _, e := parseFilter(map[string]any{"include_extensions": x}); !errors.Is(e, datasource.ErrInvalidConfig) {
			t.Fatalf("accepted %v", x)
		}
	}
}

type slowBody struct{ ctx context.Context }

func (b slowBody) Read([]byte) (int, error) {
	<-b.ctx.Done()
	return 0, b.ctx.Err()
}
func (slowBody) Close() error { return nil }

func TestSharePointPreviewDeadlineReturnsPartialResult(t *testing.T) {
	const uid = "12345678-1234-1234-1234-123456789abc"
	const site = "demo.sharepoint.com"
	cfg := &types.DataSourceConfig{
		Type: "sharepoint",
		Credentials: map[string]any{
			"tenant_id": uid, "client_id": uid, "client_secret": "TEST-SECRET",
			"site_url": "https://" + site + "/sites/test",
		},
		ResourceIDs: []string{"d"},
	}
	t.Setenv("SYSTEM_AES_KEY", strings.Repeat("a", 32))
	co := NewConnector()
	var cancelRead context.CancelFunc
	co.transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		res := &http.Response{Request: r, Header: http.Header{}, StatusCode: 200}
		body := ""
		switch r.URL.Host {
		case "login.microsoftonline.com":
			body = `{"access_token":"token"}`
		case "graph.microsoft.com":
			switch r.URL.Path {
			case "/v1.0/sites/" + site + ":/sites/test":
				body = fmt.Sprintf(`{"id":"%s,%s,%s"}`, site, uid, uid)
			case "/v1.0/sites/" + site + "," + uid + "," + uid + "/drives":
				body = `{"value":[{"id":"d","name":"Documents"}]}`
			case "/v1.0/drives/d/root/children":
				if cancelRead != nil {
					cancelRead()
				}
				res.Body = slowBody{ctx: r.Context()}
				return res, nil
			default:
				t.Fatal(r.URL.Path)
			}
		default:
			t.Fatal(r.URL.Host)
		}
		res.Body = io.NopCloser(strings.NewReader(body))
		return res, nil
	})
	ctx, cancel := context.WithTimeout(
		context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7)), 60*time.Millisecond)
	defer cancel()
	preview, err := co.Preview(ctx, cfg)
	if err != nil {
		t.Fatalf("preview timeout must return partial result, got %v", err)
	}
	if !preview.Truncated {
		t.Fatalf("preview=%+v, want truncated", preview)
	}
	ctx, cancelRead = context.WithCancel(context.WithValue(t.Context(), types.TenantIDContextKey, uint64(7)))
	defer cancelRead()
	if _, err := co.Preview(ctx, cfg); !errors.Is(err, context.Canceled) {
		t.Fatalf("caller cancellation must propagate, got %v", err)
	}
}

func TestSharePointSync(t *testing.T) {
	const uid = "12345678-1234-1234-1234-123456789abc"
	const site = "demo.sharepoint.com"
	const file = `{"id":"%s","name":"file.%s","file":{},"size":3,"eTag":"v1",
"parentReference":{"driveId":"d","id":"root"}}`
	first := fmt.Sprintf(file, "one", "docx")
	second := fmt.Sprintf(file, "two", "PDF")
	cfg := &types.DataSourceConfig{
		Type: "sharepoint",
		Credentials: map[string]any{
			"tenant_id": uid, "client_id": uid, "client_secret": "TEST-SECRET",
			"site_url": "https://" + site + "/sites/test",
		},
		Settings: map[string]any{"include_extensions": "pdf"}, ResourceIDs: []string{"d", "d:two"},
	}
	t.Setenv("SYSTEM_AES_KEY", "")
	if _, err := cfg.ToJSON(); err == nil {
		t.Fatal("accepted plaintext storage")
	}
	t.Setenv("SYSTEM_AES_KEY", strings.Repeat("a", 32))
	raw, err := cfg.ToJSON()
	if err != nil || strings.Contains(string(raw), "TEST-SECRET") {
		t.Fatal("encryption failed")
	}
	downloads := map[string]int{}
	target := site
	co := NewConnector()
	co.transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		res := &http.Response{Request: r, Header: http.Header{}, StatusCode: 200}
		body := ""
		switch r.URL.Host {
		case "login.microsoftonline.com":
			if r.Method != "POST" || r.FormValue("client_secret") != "TEST-SECRET" {
				t.Fatal("bad token request")
			}
			body = `{"access_token":"token"}`
		case "graph.microsoft.com":
			if r.Header.Get("Authorization") != "Bearer token" {
				t.Fatal("missing bearer")
			}
			switch p := r.URL.Path; p {
			case "/v1.0/sites/" + site + ":/sites/test":
				body = fmt.Sprintf(`{"id":"%s,%s,%s"}`, site, uid, uid)
			case "/v1.0/sites/" + site + "," + uid + "," + uid + "/drives":
				body = `{"value":[{"id":"d","name":"Documents"}]}`
			case "/v1.0/drives/d/root/children":
				body = `{"value":[` + first + "," + second + `]}`
			case "/v1.0/drives/d/root/delta":
				switch r.URL.RawQuery {
				case "token=old":
					res.StatusCode = 410
				case "token=current":
					body = `{"value":[],"@odata.deltaLink":"` +
						graph + `/drives/d/root/delta?token=current"}`
				case "":
					body = `{"value":[` + first + `],"@odata.nextLink":"` + graph + `/drives/d/root/delta?page=2"}`
				default:
					body = `{"value":[` + second + `],"@odata.deltaLink":"` +
						graph + `/drives/d/root/delta?token=current"}`
				}
			case "/v1.0/drives/d/items/root":
				body = `{"id":"root","folder":{},"name":"root","parentReference":{"driveId":"d"}}`
			case "/v1.0/drives/d/items/one":
				body = first
			case "/v1.0/drives/d/items/two":
				body = second
			case "/v1.0/drives/d/items/one/content", "/v1.0/drives/d/items/two/content":
				downloads[strings.Split(p, "/")[5]]++
				res.StatusCode = 302
				res.Header.Set("Location", "https://"+target+"/download?sig=private")
			default:
				t.Fatal(p)
			}
		case site:
			if r.Header.Get("Authorization") != "" {
				t.Fatal("leaked token")
			}
			body = "abc"
		default:
			t.Fatal("untrusted host")
		}
		res.Body = io.NopCloser(strings.NewReader(body))
		return res, nil
	})
	if co.Validate(context.Background(), cfg) == nil {
		t.Fatal("unscoped access")
	}
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	if e := co.Validate(ctx, cfg); e != nil {
		t.Fatal(e)
	}
	if _, e := co.ListResources(ctx, cfg, "foreign"); e == nil {
		t.Fatal("cross-site access")
	}
	preview, err := co.Preview(ctx, cfg)
	if err != nil || preview.Scanned != 2 || preview.Matched != 1 || preview.Filtered != 1 || len(downloads) != 0 {
		t.Fatalf("preview=%+v downloads=%v error=%v", preview, downloads, err)
	}
	docs, cur, e := co.FetchIncremental(ctx, cfg, nil)
	if e != nil || len(docs) != 1 || downloads["one"] != 0 || downloads["two"] != 1 {
		t.Fatal(e, downloads)
	}
	if strings.Contains(fmt.Sprint(cur.ConnectorCursor), "token=current") {
		t.Fatal("plaintext cursor")
	}
	docs, cur, e = co.FetchIncremental(ctx, cfg, cur)
	if e != nil || len(docs) != 0 || downloads["two"] != 1 {
		t.Fatal(e, downloads)
	}
	cur.ConnectorCursor["delta:d"], _ = utils.EncryptAESGCMAlways("/drives/d/root/delta?token=old", utils.GetAESKey())
	if _, _, err := co.FetchIncremental(ctx, cfg, cur); err != nil {
		t.Fatal(err)
	}
	cfg.Settings["include_extensions"] = "pdf,docx"
	docs, _, e = co.FetchIncremental(ctx, cfg, cur)
	if e != nil || len(docs) != 1 || downloads["one"] != 1 || downloads["two"] != 1 {
		t.Fatal(e, downloads)
	}
	// Removing the include filter must not bypass an explicit exclusion,
	// even when a file was selected individually as well as via its drive.
	cfg.Settings = map[string]any{"exclude_extensions": []string{"docx", "PDF"}}
	before := len(downloads)
	docs, _, e = co.FetchIncremental(ctx, cfg, nil)
	if e != nil || len(docs) != 0 || len(downloads) != before || downloads["one"] != 1 || downloads["two"] != 1 {
		t.Fatal(e, downloads)
	}
	cfg.Settings = map[string]any{"include_extensions": "pdf"}
	// A failed acknowledgment must leave the file eligible for another pass.
	rejected, e := co.FetchStream(ctx, cfg, nil, rejectItem{})
	if e != nil || rejected.ConnectorCursor["delta:d"] == nil || rejected.ConnectorCursor["retry:d"] == nil {
		t.Fatalf("expected independent retry and delta tokens for rejected item: %v", e)
	}
	docs, _, e = co.FetchIncremental(ctx, cfg, rejected)
	if e != nil || len(docs) != 1 {
		t.Fatal("rejected item never retried", e)
	}
	cfg.ResourceIDs = []string{"d"}
	cfg.ConflictStrategy = "skip"
	skipped, err := co.FetchStream(ctx, cfg, nil, skipItem{})
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConflictStrategy = "overwrite"
	docs, _, err = co.FetchIncremental(ctx, cfg, skipped)
	if err != nil || len(docs) != 1 {
		t.Fatal("overwrite failed to replay skipped file", err)
	}
	target = "evil.example"
	if _, _, e = co.FetchIncremental(ctx, cfg, nil); e == nil || strings.Contains(e.Error(), "private") {
		t.Fatal("unsafe redirect")
	}
}

type skipItem struct{}

func (skipItem) Emit(context.Context, types.FetchedItem) error       { return datasource.ErrItemSkipped }
func (skipItem) Checkpoint(context.Context, *types.SyncCursor) error { return nil }

type rejectItem struct{}

func (rejectItem) Emit(context.Context, types.FetchedItem) error {
	return datasource.ErrItemIngestFailed
}
func (rejectItem) Checkpoint(context.Context, *types.SyncCursor) error { return nil }

func testResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
}

func TestSharePointGraph401WithoutPermissionIsNotInvalidCredentials(t *testing.T) {
	const uid = "12345678-1234-1234-1234-123456789abc"
	t.Setenv("SYSTEM_AES_KEY", strings.Repeat("a", 32))
	cfg := &types.DataSourceConfig{Type: "sharepoint", Credentials: map[string]any{
		"tenant_id": uid, "client_id": uid, "client_secret": "secret",
		"site_url": "https://example.sharepoint.com/sites/demo",
	}}
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	co := NewConnector()

	// Token endpoint succeeds; Graph answers 401 spException (no granted app permission).
	co.transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/oauth2/v2.0/token") {
			return testResponse(200, `{"access_token":"app-token"}`), nil
		}
		return testResponse(401, `{"error":{"code":"generalException"}}`), nil
	})
	err := co.ValidateCredentials(ctx, cfg)
	if err == nil {
		t.Fatal("expected permission error")
	}
	if errors.Is(err, datasource.ErrInvalidCredentials) {
		t.Fatalf("graph 401 permission error must not masquerade as invalid credentials: %v", err)
	}
	if !strings.Contains(err.Error(), "Sites.Selected") {
		t.Fatalf("error should name the missing application permission, got: %v", err)
	}

	// An expired access token (InvalidAuthenticationToken) still triggers a
	// refresh cycle, so the permission classifier must not swallow it.
	tokenCalls := 0
	co.transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/oauth2/v2.0/token") {
			tokenCalls++
			return testResponse(200, `{"access_token":"app-token-`+fmt.Sprint(tokenCalls)+`"}`), nil
		}
		if r.Header.Get("Authorization") == "Bearer app-token-2" {
			return testResponse(200, `{"id":"example.sharepoint.com,`+uid+`,`+uid+`"}`), nil
		}
		if r.URL.Path == "/v1.0/sites/example.sharepoint.com:/sites/demo" {
			return testResponse(401, `{"error":{"code":"InvalidAuthenticationToken"}}`), nil
		}
		return testResponse(200, `{"value":[]}`), nil
	})
	if err := co.ValidateCredentials(ctx, cfg); err == nil {
		t.Log("token refresh path accepted the expired token after refresh")
	} else if errors.Is(err, datasource.ErrPermissionDenied) {
		t.Fatalf("expired token must be refreshed, not reported as permission denied: %v", err)
	}
	if tokenCalls < 2 {
		t.Fatalf("expired token should trigger a refresh request, token calls = %d", tokenCalls)
	}
}

func TestSharePointPreservesFolderHierarchy(t *testing.T) {
	const uid = "12345678-1234-1234-1234-123456789abc"
	const site = "demo.sharepoint.com"
	t.Setenv("SYSTEM_AES_KEY", strings.Repeat("a", 32))

	folder1 := `{"id":"F1","name":"sel","folder":{},
"parentReference":{"driveId":"d","id":"root","path":"/drives/d/root:"}}`
	folder2 := `{"id":"F2","name":"Sub","folder":{},"parentReference":{"driveId":"d","id":"F1"}}`
	fileA := `{"id":"A","name":"a.pdf","file":{},"size":3,"eTag":"v1","parentReference":{"driveId":"d","id":"F1"}}`
	fileB := `{"id":"B","name":"b.pdf","file":{},"size":3,"eTag":"v1","parentReference":{"driveId":"d","id":"F2"}}`
	cfg := &types.DataSourceConfig{
		Type: "sharepoint",
		Credentials: map[string]any{
			"tenant_id": uid, "client_id": uid, "client_secret": "s", "site_url": "https://" + site + "/sites/test",
		},
		Settings:    map[string]any{"include_extensions": "pdf"},
		ResourceIDs: []string{"d:F1"},
	}
	co := NewConnector()
	co.transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		res := &http.Response{Request: r, Header: http.Header{}, StatusCode: 200}
		body := ""
		switch r.URL.Host {
		case "login.microsoftonline.com":
			body = `{"access_token":"token"}`
		case "graph.microsoft.com":
			switch p := r.URL.Path; p {
			case "/v1.0/sites/" + site + ":/sites/test":
				body = fmt.Sprintf(`{"id":"%s,%s,%s"}`, site, uid, uid)
			case "/v1.0/sites/" + site + "," + uid + "," + uid + "/drives":
				body = `{"value":[{"id":"d","name":"Documents"}]}`
			case "/v1.0/drives/d/items/F1":
				body = folder1
			case "/v1.0/drives/d/items/F1/children":
				body = `{"value":[` + folder2 + `,` + fileA + `]}`
			case "/v1.0/drives/d/items/F2/children":
				body = `{"value":[` + fileB + `]}`
			case "/v1.0/drives/d/items/A":
				body = fileA
			case "/v1.0/drives/d/items/B":
				body = fileB
			case "/v1.0/drives/d/items/A/content", "/v1.0/drives/d/items/B/content":
				res.StatusCode = 302
				res.Header.Set("Location", "https://"+site+"/download?sig=private")
			default:
				t.Fatalf("unexpected path %s", p)
			}
		case site:
			body = "abc"
		default:
			t.Fatalf("unexpected host %s", r.URL.Host)
		}
		res.Body = io.NopCloser(strings.NewReader(body))
		return res, nil
	})
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	docs, _, err := co.FetchIncremental(ctx, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, d := range docs {
		names[d.FileName] = true
	}
	if len(docs) != 2 || !names["sel/a.pdf"] || !names["sel/Sub/b.pdf"] {
		t.Fatalf("expected folder-qualified file names, got %v", names)
	}
}

func TestSharePointDeltaKeepsFolderPath(t *testing.T) {
	const uid = "12345678-1234-1234-1234-123456789abc"
	const site = "demo.sharepoint.com"
	t.Setenv("SYSTEM_AES_KEY", strings.Repeat("a", 32))

	deltaFile := `{"id":"one","name":"report.pdf","file":{},"size":3,"eTag":"v1",
"parentReference":{"driveId":"d","id":"p1"}}`
	cfg := &types.DataSourceConfig{
		Type: "sharepoint",
		Credentials: map[string]any{
			"tenant_id": uid, "client_id": uid, "client_secret": "s", "site_url": "https://" + site + "/sites/test",
		},
		Settings:    map[string]any{"include_extensions": "pdf"},
		ResourceIDs: []string{"d"},
	}
	co := NewConnector()
	co.transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		res := &http.Response{Request: r, Header: http.Header{}, StatusCode: 200}
		body := ""
		switch r.URL.Host {
		case "login.microsoftonline.com":
			body = `{"access_token":"token"}`
		case "graph.microsoft.com":
			switch p := r.URL.Path; p {
			case "/v1.0/sites/" + site + ":/sites/test":
				body = fmt.Sprintf(`{"id":"%s,%s,%s"}`, site, uid, uid)
			case "/v1.0/sites/" + site + "," + uid + "," + uid + "/drives":
				body = `{"value":[{"id":"d","name":"Documents"}]}`
			case "/v1.0/drives/d/root/delta":
				body = `{"value":[` + deltaFile + `,{"id":"p1","name":"2024","folder":{},
 "parentReference":{"driveId":"d","id":"archive"}}],"@odata.deltaLink":"` + graph + `/drives/d/root/delta?token=t"}`
			case "/v1.0/drives/d/items/archive":
				body = `{"id":"archive","name":"Archive","folder":{},
"parentReference":{"driveId":"d","id":"root"}}`
			case "/v1.0/drives/d/items/root":
				body = `{"id":"root","name":"root","folder":{},"parentReference":{"driveId":"d"}}`
			case "/v1.0/drives/d/items/one":
				body = deltaFile
			case "/v1.0/drives/d/items/one/content":
				res.StatusCode = 302
				res.Header.Set("Location", "https://"+site+"/download?sig=private")
			default:
				t.Fatalf("unexpected path %s", p)
			}
		case site:
			body = "abc"
		default:
			t.Fatalf("unexpected host %s", r.URL.Host)
		}
		res.Body = io.NopCloser(strings.NewReader(body))
		return res, nil
	})
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	docs, _, err := co.FetchIncremental(ctx, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 1 || docs[0].FileName != "Archive/2024/report.pdf" {
		t.Fatalf("delta item folder path lost: %+v", docs)
	}
}

func TestSharePointFolderRenameUpdatesFolderPath(t *testing.T) {
	const uid = "12345678-1234-1234-1234-123456789abc"
	const site = "demo.sharepoint.com"
	t.Setenv("SYSTEM_AES_KEY", strings.Repeat("a", 32))

	folderName := "Sub"
	fileA := `{"id":"A","name":"a.pdf","file":{},"size":3,"eTag":"v1","parentReference":{"driveId":"d","id":"F1"}}`
	fileB := `{"id":"B","name":"b.pdf","file":{},"size":3,"eTag":"v1","parentReference":{"driveId":"d","id":"F2"}}`
	cfg := &types.DataSourceConfig{
		Type: "sharepoint",
		Credentials: map[string]any{
			"tenant_id": uid, "client_id": uid, "client_secret": "s", "site_url": "https://" + site + "/sites/test",
		},
		Settings:    map[string]any{"include_extensions": "pdf"},
		ResourceIDs: []string{"d:F1"},
	}
	co := NewConnector()
	co.transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		res := &http.Response{Request: r, Header: http.Header{}, StatusCode: 200}
		body := ""
		switch r.URL.Host {
		case "login.microsoftonline.com":
			body = `{"access_token":"token"}`
		case "graph.microsoft.com":
			switch p := r.URL.Path; p {
			case "/v1.0/sites/" + site + ":/sites/test":
				body = fmt.Sprintf(`{"id":"%s,%s,%s"}`, site, uid, uid)
			case "/v1.0/sites/" + site + "," + uid + "," + uid + "/drives":
				body = `{"value":[{"id":"d","name":"Documents"}]}`
			case "/v1.0/drives/d/items/F1":
				body = `{"id":"F1","name":"sel","folder":{},
"parentReference":{"driveId":"d","id":"root","path":"/drives/d/root:"}}`
			case "/v1.0/drives/d/items/F1/children":
				body = fmt.Sprintf(`{"value":[{"id":"F2","name":%q,"folder":{},
"parentReference":{"driveId":"d","id":"F1"}},%s]}`, folderName, fileA)
			case "/v1.0/drives/d/items/F2/children":
				body = `{"value":[` + fileB + `]}`
			case "/v1.0/drives/d/items/A":
				body = fileA
			case "/v1.0/drives/d/items/B":
				body = fileB
			case "/v1.0/drives/d/items/A/content", "/v1.0/drives/d/items/B/content":
				res.StatusCode = 302
				res.Header.Set("Location", "https://"+site+"/download?sig=private")
			default:
				t.Fatalf("unexpected path %s", p)
			}
		case site:
			body = "abc"
		default:
			t.Fatalf("unexpected host %s", r.URL.Host)
		}
		res.Body = io.NopCloser(strings.NewReader(body))
		return res, nil
	})
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	docs, cur, err := co.FetchIncremental(ctx, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, d := range docs {
		names[d.FileName] = true
	}
	if !names["sel/Sub/b.pdf"] {
		t.Fatalf("initial sync missing nested path, got %v", names)
	}

	folderName = "Renamed"
	docs, _, err = co.FetchIncremental(ctx, cfg, cur)
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 1 || docs[0].FileName != "sel/Renamed/b.pdf" {
		t.Fatalf("folder rename must re-emit files under the new path, got %+v", docs)
	}
}

func TestSharePointDeltaFolderChangeReplaysSubtree(t *testing.T) {
	const uid = "12345678-1234-1234-1234-123456789abc"
	const site = "demo.sharepoint.com"
	t.Setenv("SYSTEM_AES_KEY", strings.Repeat("a", 32))

	file := `{"id":"one","name":"report.pdf","file":{},"size":3,"eTag":"v1",
"parentReference":{"driveId":"d","id":"p1"}}`
	rootFolder := `{"id":"root1","name":"root","folder":{},"parentReference":{"driveId":"d"}}`
	archive := `{"id":"F9","name":"Archive","folder":{},"parentReference":{"driveId":"d","id":"root1"}}`
	sub := `{"id":"p1","name":"2024","folder":{},"parentReference":{"driveId":"d","id":"F9"}}`
	folderChange := strings.Replace(archive, "Archive", "Renamed", 1)
	cfg := &types.DataSourceConfig{
		Type: "sharepoint",
		Credentials: map[string]any{
			"tenant_id": uid, "client_id": uid, "client_secret": "s", "site_url": "https://" + site + "/sites/test",
		},
		Settings:    map[string]any{"include_extensions": "pdf"},
		ResourceIDs: []string{"d"},
	}
	co := NewConnector()
	co.transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		res := &http.Response{Request: r, Header: http.Header{}, StatusCode: 200}
		body := ""
		switch r.URL.Host {
		case "login.microsoftonline.com":
			body = `{"access_token":"token"}`
		case "graph.microsoft.com":
			switch p := r.URL.Path; p {
			case "/v1.0/sites/" + site + ":/sites/test":
				body = fmt.Sprintf(`{"id":"%s,%s,%s"}`, site, uid, uid)
			case "/v1.0/sites/" + site + "," + uid + "," + uid + "/drives":
				body = `{"value":[{"id":"d","name":"Documents"}]}`
			case "/v1.0/drives/d/root/delta":
				switch r.URL.RawQuery {
				case "token=1":
					body = `{"value":[` + folderChange + `],"@odata.deltaLink":"` +
						graph + `/drives/d/root/delta?token=2"}`
				default:
					body = `{"value":[` + rootFolder + "," + archive + "," +
						sub + "," + file + `],"@odata.deltaLink":"` +
						graph + `/drives/d/root/delta?token=1"}`
				}
			case "/v1.0/drives/d/items/one":
				body = file
			case "/v1.0/drives/d/items/root1":
				body = rootFolder
			case "/v1.0/drives/d/items/F9/children":
				body = `{"value":[` + sub + `]}`
			case "/v1.0/drives/d/items/p1/children":
				body = `{"value":[` + file + `]}`
			case "/v1.0/drives/d/items/one/content":
				res.StatusCode = 302
				res.Header.Set("Location", "https://"+site+"/download?sig=private")
			default:
				t.Fatalf("unexpected path %s", p)
			}
		case site:
			body = "abc"
		default:
			t.Fatalf("unexpected host %s", r.URL.Host)
		}
		res.Body = io.NopCloser(strings.NewReader(body))
		return res, nil
	})
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))

	// First (base) pass: root folder item must not invalidate the delta token.
	docs, cur, err := co.FetchIncremental(ctx, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 1 || docs[0].FileName != "Archive/2024/report.pdf" {
		t.Fatalf("base pass folder path wrong: %+v", docs)
	}
	if _, ok := cur.ConnectorCursor["delta:d"]; !ok {
		t.Fatal("base pass must keep the delta token")
	}

	// Only the changed subtree is visited, within the same delta pass.
	docs, cur, err = co.FetchIncremental(ctx, cfg, cur)
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 1 || docs[0].FileName != "Renamed/2024/report.pdf" {
		t.Fatalf("replay after folder rename must emit the new path, got %+v", docs)
	}
	if _, ok := cur.ConnectorCursor["delta:d"]; !ok {
		t.Fatal("replay must persist a fresh delta token")
	}
}

type interruptedSync struct {
	collector
	saved *types.SyncCursor
}

func (h *interruptedSync) Checkpoint(_ context.Context, cur *types.SyncCursor) error {
	h.saved = cur
	return datasource.ErrRateLimited
}

func TestSharePointFullSyncResumesOnlyItsOwnCheckpoint(t *testing.T) {
	t.Setenv("SYSTEM_AES_KEY", strings.Repeat("a", 32))
	const uid = "12345678-1234-1234-1234-123456789abc"
	const site = "demo.sharepoint.com"
	cfg := &types.DataSourceConfig{
		Type: types.ConnectorTypeSharePoint,
		Credentials: map[string]any{
			"tenant_id": uid, "client_id": uid, "client_secret": "test", "site_url": "https://" + site + "/sites/test",
		},
		SyncRunID: "run-1",
	}
	for n := range 51 {
		cfg.ResourceIDs = append(cfg.ResourceIDs, fmt.Sprintf("d:file%d", n))
	}
	co := NewConnector()
	var downloads atomic.Int32
	co.transport = roundTrip(func(req *http.Request) (*http.Response, error) {
		p := req.URL.Path
		switch p {
		case "/" + uid + "/oauth2/v2.0/token":
			return testResponse(200, `{"access_token":"token"}`), nil
		case "/v1.0/sites/" + site + ":/sites/test":
			return testResponse(200, fmt.Sprintf(`{"id":"%s,%s,%s"}`, site, uid, uid)), nil
		case "/v1.0/sites/" + site + "," + uid + "," + uid + "/drives":
			return testResponse(200, `{"value":[{"id":"d","name":"Docs"}]}`), nil
		}
		if strings.HasSuffix(p, "/content") {
			downloads.Add(1)
			return testResponse(200, "abc"), nil
		}
		id := strings.TrimPrefix(p, "/v1.0/drives/d/items/")
		return testResponse(200, fmt.Sprintf(`{"id":%q,"name":"doc.pdf","eTag":"1","size":3,"file":{},
 "parentReference":{"driveId":"d","id":"root","path":"/drives/d/root:"}}`, id)), nil
	})
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	h := &interruptedSync{}
	_, err := co.FetchFullStream(ctx, cfg, nil, h)
	if !errors.Is(err, datasource.ErrRateLimited) || downloads.Load() != 50 || h.saved == nil {
		t.Fatalf("first checkpoint: downloads=%d, err=%v", downloads.Load(), err)
	}
	resumed, err := co.FetchFullStream(ctx, cfg, h.saved, &collector{})
	if err != nil || downloads.Load() != 51 || resumed.ConnectorCursor["fullRun"] != nil {
		t.Fatalf("retry: downloads=%d, err=%v", downloads.Load(), err)
	}
	cfg.SyncRunID = "run-2"
	if _, err := co.FetchFullStream(ctx, cfg, h.saved, &collector{}); err != nil || downloads.Load() != 102 {
		t.Fatalf("new run: downloads=%d, err=%v", downloads.Load(), err)
	}
}

type ownedHandler struct {
	collector
	emits int
	err   error
}

func (h *ownedHandler) Emit(ctx context.Context, item types.FetchedItem) error {
	h.emits++
	if h.err != nil {
		return h.err
	}
	return h.collector.Emit(ctx, item)
}

func TestSharePointFolderSkipOwnedSkipsUnchangedAndReplaysOnOverwrite(t *testing.T) {
	t.Setenv("SYSTEM_AES_KEY", strings.Repeat("a", 32))
	const uid = "12345678-1234-1234-1234-123456789abc"
	const site = "demo.sharepoint.com"
	cfg := &types.DataSourceConfig{
		Type: types.ConnectorTypeSharePoint,
		Credentials: map[string]any{
			"tenant_id": uid, "client_id": uid, "client_secret": "test", "site_url": "https://" + site + "/sites/test",
		},
		ResourceIDs:      []string{"d:f1"},
		ConflictStrategy: types.ConflictStrategySkip,
	}
	co := NewConnector()
	var downloads atomic.Int32
	co.transport = roundTrip(func(req *http.Request) (*http.Response, error) {
		p := req.URL.Path
		switch p {
		case "/" + uid + "/oauth2/v2.0/token":
			return testResponse(200, `{"access_token":"token"}`), nil
		case "/v1.0/sites/" + site + ":/sites/test":
			return testResponse(200, fmt.Sprintf(`{"id":"%s,%s,%s"}`, site, uid, uid)), nil
		case "/v1.0/sites/" + site + "," + uid + "," + uid + "/drives":
			return testResponse(200, `{"value":[{"id":"d","name":"Docs"}]}`), nil
		}
		if strings.HasSuffix(p, "/content") {
			downloads.Add(1)
			return testResponse(200, "abc"), nil
		}
		return testResponse(200, `{"id":"f1","name":"doc.pdf","eTag":"1","size":3,"file":{},
 "parentReference":{"driveId":"d","id":"root","path":"/drives/d/root:"}}`), nil
	})
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	first := &ownedHandler{err: datasource.ErrSharePointItemOwned}
	cur, err := co.FetchStream(ctx, cfg, nil, first)
	if err != nil || downloads.Load() != 1 || first.emits != 1 {
		t.Fatalf("first skip sync: downloads=%d emits=%d err=%v", downloads.Load(), first.emits, err)
	}
	second := &ownedHandler{err: datasource.ErrSharePointItemOwned}
	cur, err = co.FetchStream(ctx, cfg, cur, second)
	if err != nil || downloads.Load() != 1 || second.emits != 0 {
		t.Fatalf("second skip sync must skip unchanged owned file: downloads=%d emits=%d err=%v",
			downloads.Load(), second.emits, err)
	}
	cfg.ConflictStrategy = types.ConflictStrategyOverwrite
	third := &ownedHandler{}
	if _, err := co.FetchStream(ctx, cfg, cur, third); err != nil || downloads.Load() != 2 || third.emits != 1 {
		t.Fatalf("switching to overwrite must replay owned file: downloads=%d emits=%d err=%v",
			downloads.Load(), third.emits, err)
	}
}

func TestSharePointParentDirSegmentsUnescapesPath(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{
			name: "spaces and utf8",
			in:   "/drives/d/root:/Team%20Documents/%E4%B8%AD%E6%96%87%202026",
			want: []string{"Team Documents", "中文 2026"},
		},
		{
			name: "literal percent kept when malformed",
			in:   "/drives/d/root:/100%25%20ok/100%",
			want: []string{"100% ok", "100%"},
		},
		{
			name: "encoded traversal dropped",
			in:   "/drives/d/root:/%2E%2E/Team%20Docs",
			want: []string{"Team Docs"},
		},
		{
			name: "encoded slash rejected",
			in:   "/drives/d/root:/a%2Fb",
			want: nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parentDirSegments(tc.in)
			if len(got) != len(tc.want) {
				t.Fatalf("parentDirSegments(%q) = %#v, want %#v", tc.in, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("parentDirSegments(%q) = %#v, want %#v", tc.in, got, tc.want)
				}
			}
		})
	}
}
