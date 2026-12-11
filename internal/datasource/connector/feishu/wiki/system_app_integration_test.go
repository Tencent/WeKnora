package wiki

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/datasource/connector/feishu/core"
	"github.com/Tencent/WeKnora/internal/types"
)

type wikiTestSystemCredProvider struct {
	mu     sync.Mutex
	calls  atomic.Int64
	appID  string
	secret string
	err    error
}

func (p *wikiTestSystemCredProvider) ResolveDatasourceCredentials(context.Context) (*core.SystemAppCredentials, error) {
	p.calls.Add(1)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return nil, p.err
	}
	return &core.SystemAppCredentials{
		AppID:       p.appID,
		AppSecret:   p.secret,
		DisplayName: "文档小助手（CSBU知识库）",
	}, nil
}

func (p *wikiTestSystemCredProvider) set(appID, secret string, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.appID = appID
	p.secret = secret
	p.err = err
}

func fakeSystemWikiServer(
	t *testing.T,
	expectedAppID string,
	expectedSecret *atomic.Value,
	nodes []core.WikiNode,
) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/open-apis/auth/v3/tenant_access_token/internal", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			AppID     string `json:"app_id"`
			AppSecret string `json:"app_secret"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		wantSecret, _ := expectedSecret.Load().(string)
		if req.AppID != expectedAppID || req.AppSecret != wantSecret {
			w.WriteHeader(http.StatusUnauthorized)
			writeJSON(w, core.ApiResponse{Code: 10014, Msg: "invalid app credentials"})
			return
		}
		writeJSON(w, core.TokenResponse{
			ApiResponse:       core.ApiResponse{Code: 0},
			TenantAccessToken: "tenant-tok-" + wantSecret,
			Expire:            7200,
		})
	})
	mux.HandleFunc("/open-apis/wiki/v2/spaces", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, core.WikiSpaceListResponse{
			ApiResponse: core.ApiResponse{Code: 0},
			Data: core.WikiSpaceListData{
				Items: []core.WikiSpace{{SpaceID: "space1", Name: "Platform Space"}},
			},
		})
	})
	mux.HandleFunc("/open-apis/wiki/v2/spaces/space1/nodes", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, core.WikiNodeListResponse{
			ApiResponse: core.ApiResponse{Code: 0},
			Data:        core.WikiNodeListData{Items: nodes},
		})
	})
	mux.HandleFunc("/open-apis/drive/v1/export_tasks", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			writeJSON(w, core.ExportTaskCreateResponse{
				ApiResponse: core.ApiResponse{Code: 0},
				Data:        core.ExportTaskCreateData{Ticket: "ticket-sys-wiki"},
			})
			return
		}
		http.NotFound(w, r)
	})
	mux.HandleFunc(
		"/open-apis/drive/v1/export_tasks/ticket-sys-wiki",
		func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, core.ExportTaskStatusResponse{
				ApiResponse: core.ApiResponse{Code: 0},
				Data: core.ExportTaskStatusData{
					Result: core.ExportTaskResult{
						FileToken: "ft-sys-wiki",
						FileSize:  64,
						JobStatus: 0,
						FileName:  "doc.docx",
					},
				},
			})
		})
	mux.HandleFunc(
		"/open-apis/drive/v1/export_tasks/file/ft-sys-wiki/download",
		func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write([]byte("fake-wiki-system-docx-bytes"))
		})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts
}

func testSystemWikiConfig(resources []string) *types.DataSourceConfig {
	return &types.DataSourceConfig{
		Type:        types.ConnectorTypeFeishu,
		ResourceIDs: resources,
		Settings: map[string]interface{}{
			"credential_source": types.CredentialSourceSystem,
		},
	}
}

func TestWikiSystemAppIntegration(t *testing.T) {
	var expectedSecret atomic.Value
	expectedSecret.Store("platform-secret-v1")

	nodes := []core.WikiNode{
		{NodeToken: "nt1", ObjToken: "obj1", ObjType: "docx", Title: "Doc 1", ObjEditTime: "100"},
		{NodeToken: "nt2", ObjToken: "obj2", ObjType: "docx", Title: "Doc 2", ObjEditTime: "200"},
	}
	server := fakeSystemWikiServer(t, "cli_platform_sys", &expectedSecret, nodes)
	provider := &wikiTestSystemCredProvider{
		appID:  "cli_platform_sys",
		secret: "platform-secret-v1",
	}

	region := core.Region{
		ConnectorType: types.ConnectorTypeFeishu,
		OpenBaseURL:   server.URL,
		WebBaseURL:    core.RegionFeishu.WebBaseURL,
		Label:         "Feishu",
	}
	conn := NewConnectorWithCredentials(region, provider)

	t.Run("validate list and first sync reuse single credential lookup", func(t *testing.T) {
		provider.calls.Store(0)
		cfg := testSystemWikiConfig([]string{"space1"})
		if err := conn.Validate(context.Background(), cfg); err != nil {
			t.Fatalf("Validate: %v", err)
		}

		// The platform app is tenant-wide, so an unscoped root listing must be
		// refused rather than disclosing every reachable space.
		_, err := conn.ListResources(context.Background(), cfg, "")
		if !errors.Is(err, datasource.ErrWikiTargetRequired) {
			t.Fatalf("expected ErrWikiTargetRequired, got %v", err)
		}
		children, err := conn.ListResources(context.Background(), cfg, "space1")
		if err != nil {
			t.Fatalf("ListResources(nodes): %v", err)
		}
		if len(children) != 2 {
			t.Fatalf("expected 2 wiki nodes, got %d", len(children))
		}

		// Scoped first sync across 2 docs must resolve platform credentials once.
		provider.calls.Store(0)
		h := &recordingHandler{}
		syncCtx := core.WithSystemCredentialScope(context.Background())
		nextCursor, err := conn.FetchStream(syncCtx, cfg, nil, h)
		if err != nil {
			t.Fatalf("FetchStream: %v", err)
		}
		if len(h.emitted) != 2 {
			t.Fatalf("expected 2 fetched items, got %d", len(h.emitted))
		}
		if nextCursor == nil {
			t.Fatal("expected non-nil cursor after sync")
		}
		if calls := provider.calls.Load(); calls != 1 {
			t.Fatalf("expected 1 provider resolution in sync scope (no N+1), got %d", calls)
		}
	})

	t.Run("incremental sync and secret rotation", func(t *testing.T) {
		cfg := testSystemWikiConfig([]string{"space1"})
		prevCursor := makeStreamCursor(t, map[string]map[string]string{
			"space1": {
				"nt1": "100", // unchanged
				"nt2": "150", // stale -> must sync
			},
		})
		runCtx := core.WithSystemCredentialScope(context.Background())
		items, nextCursor, err := conn.FetchIncremental(runCtx, cfg, prevCursor)
		if err != nil {
			t.Fatalf("FetchIncremental: %v", err)
		}
		if len(items) != 1 || !strings.Contains(items[0].ExternalID, "nt2") {
			t.Fatalf("expected only updated nt2, got %+v", items)
		}
		if nextCursor == nil {
			t.Fatal("expected next cursor")
		}

		// Rotate secret cleanly without touching DataSourceConfig.
		expectedSecret.Store("platform-secret-v2")
		provider.set("cli_platform_sys", "platform-secret-v2", nil)
		fullItems, err := conn.FetchAll(core.WithSystemCredentialScope(context.Background()), cfg, []string{"space1"})
		if err != nil {
			t.Fatalf("FetchAll after secret rotation: %v", err)
		}
		if len(fullItems) != 2 {
			t.Fatalf("expected 2 items after rotation, got %d", len(fullItems))
		}
	})

	t.Run("disabled provider fails explicitly", func(t *testing.T) {
		provider.set("cli_platform_sys", "platform-secret-v2", core.ErrSystemFeishuAppDisabled)
		defer provider.set("cli_platform_sys", "platform-secret-v2", nil)

		err := conn.Validate(context.Background(), testSystemWikiConfig(nil))
		if !errors.Is(err, core.ErrSystemFeishuAppDisabled) {
			t.Fatalf("expected ErrSystemFeishuAppDisabled, got %v", err)
		}
	})

	t.Run("custom app regression does not invoke provider", func(t *testing.T) {
		provider.calls.Store(0)
		expectedSecret.Store("custom-app-secret")
		defer expectedSecret.Store("platform-secret-v2")

		customSrv := fakeSystemWikiServer(t, "cli_custom_user", &expectedSecret, nodes)
		customCfg := &types.DataSourceConfig{
			Type:        types.ConnectorTypeFeishu,
			ResourceIDs: []string{"space1"},
			Credentials: map[string]interface{}{
				"app_id":     "cli_custom_user",
				"app_secret": "custom-app-secret",
				"base_url":   customSrv.URL,
			},
		}
		if err := conn.Validate(context.Background(), customCfg); err != nil {
			t.Fatalf("custom Validate: %v", err)
		}
		if provider.calls.Load() != 0 {
			t.Fatalf("custom mode must never call platform provider, got %d", provider.calls.Load())
		}
	})

	t.Run("lark ignores mainland provider", func(t *testing.T) {
		provider.calls.Store(0)
		larkConn := NewConnectorWithCredentials(core.RegionLark, provider)
		if larkConn.systemCreds != nil {
			t.Fatal("lark connector must clear mainland systemCreds provider")
		}
		err := larkConn.Validate(context.Background(), testSystemWikiConfig(nil))
		if !errors.Is(err, core.ErrSystemFeishuNotSupportedForRegion) {
			t.Fatalf("expected ErrSystemFeishuNotSupportedForRegion, got %v", err)
		}
		if provider.calls.Load() != 0 {
			t.Fatal("lark connector must not invoke mainland provider")
		}
	})
}
