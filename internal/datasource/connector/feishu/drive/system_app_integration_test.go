package drive

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource/connector/feishu/core"
	"github.com/Tencent/WeKnora/internal/types"
)

type driveTestSystemCredProvider struct {
	mu     sync.Mutex
	calls  atomic.Int64
	appID  string
	secret string
	err    error
}

func (p *driveTestSystemCredProvider) ResolveDatasourceCredentials(
	context.Context,
) (*core.SystemAppCredentials, error) {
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

func (p *driveTestSystemCredProvider) set(appID, secret string, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.appID = appID
	p.secret = secret
	p.err = err
}

func fakeSystemDriveServer(
	t *testing.T,
	expectedAppID string,
	expectedSecret *atomic.Value,
	files []core.DriveFile,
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
	mux.HandleFunc("/open-apis/drive/v1/files", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, core.DriveFileListResponse{
			ApiResponse: core.ApiResponse{Code: 0},
			Data:        core.DriveFileListData{Files: files},
		})
	})
	mux.HandleFunc("/open-apis/drive/v1/export_tasks", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			writeJSON(w, core.ExportTaskCreateResponse{
				ApiResponse: core.ApiResponse{Code: 0},
				Data:        core.ExportTaskCreateData{Ticket: "ticket-sys-drive"},
			})
			return
		}
		http.NotFound(w, r)
	})
	mux.HandleFunc(
		"/open-apis/drive/v1/export_tasks/ticket-sys-drive",
		func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, core.ExportTaskStatusResponse{
				ApiResponse: core.ApiResponse{Code: 0},
				Data: core.ExportTaskStatusData{
					Result: core.ExportTaskResult{
						FileToken: "ft-sys-drive",
						FileSize:  64,
						JobStatus: 0,
						FileName:  "drive.docx",
					},
				},
			})
		})
	mux.HandleFunc(
		"/open-apis/drive/v1/export_tasks/file/ft-sys-drive/download",
		func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write([]byte("fake-drive-system-docx-bytes"))
		})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts
}

func testSystemDriveConfig(resources []string) *types.DataSourceConfig {
	return &types.DataSourceConfig{
		Type:        types.ConnectorTypeFeishuDrive,
		ResourceIDs: resources,
		Settings: map[string]interface{}{
			"credential_source": types.CredentialSourceSystem,
		},
	}
}

func TestDriveSystemAppIntegration(t *testing.T) {
	var expectedSecret atomic.Value
	expectedSecret.Store("drive-secret-v1")

	files := []core.DriveFile{
		{
			Token: "f1", Type: "docx", Name: "Drive File 1",
			ModifiedTime: "100", ParentToken: "folder1", URL: "https://feishu.cn/docx/f1",
		},
		{
			Token: "f2", Type: "docx", Name: "Drive File 2",
			ModifiedTime: "200", ParentToken: "folder1", URL: "https://feishu.cn/docx/f2",
		},
	}
	server := fakeSystemDriveServer(t, "cli_platform_sys", &expectedSecret, files)
	provider := &driveTestSystemCredProvider{
		appID:  "cli_platform_sys",
		secret: "drive-secret-v1",
	}

	region := core.Region{
		ConnectorType: types.ConnectorTypeFeishuDrive,
		OpenBaseURL:   server.URL,
		WebBaseURL:    core.RegionFeishuDrive.WebBaseURL,
		Label:         "FeishuDrive",
	}
	conn := NewDriveConnectorWithCredentials(region, provider)

	t.Run("validate list folder and first sync reuse single credential lookup", func(t *testing.T) {
		cfg := testSystemDriveConfig([]string{"folder1"})
		if err := conn.Validate(context.Background(), cfg); err != nil {
			t.Fatalf("Validate: %v", err)
		}
		resources, err := conn.ListResources(context.Background(), cfg, "")
		if err != nil {
			t.Fatalf("ListResources(root): %v", err)
		}
		if len(resources) != 1 || resources[0].ExternalID != "folder1" {
			t.Fatalf("expected root folder1 resource, got %+v", resources)
		}
		children, err := conn.ListResources(context.Background(), cfg, "folder1")
		if err != nil {
			t.Fatalf("ListResources(children): %v", err)
		}
		if len(children) != 2 {
			t.Fatalf("expected 2 child files under folder1, got %d: %+v", len(children), children)
		}

		provider.calls.Store(0)
		h := &recordingHandler{}
		nextCursor, err := conn.FetchStream(core.WithSystemCredentialScope(context.Background()), cfg, nil, h)
		if err != nil {
			t.Fatalf("FetchStream: %v", err)
		}
		if len(h.emitted) != 2 {
			t.Fatalf("expected 2 fetched files, got %d", len(h.emitted))
		}
		if nextCursor == nil {
			t.Fatal("expected non-nil cursor")
		}
		if calls := provider.calls.Load(); calls != 1 {
			t.Fatalf("expected 1 provider lookup within scoped sync (no N+1), got %d", calls)
		}
	})

	t.Run("incremental sync and secret rotation", func(t *testing.T) {
		cfg := testSystemDriveConfig([]string{"folder1"})
		ops := driveOps{region: region}
		prevCursor := ops.EncodeCursor(map[string]map[string]string{
			"folder1": {
				"f1": "100",
				"f2": "150",
			},
		}, time.Unix(1000, 0))

		runCtx := core.WithSystemCredentialScope(context.Background())
		items, nextCursor, err := conn.FetchIncremental(runCtx, cfg, prevCursor)
		if err != nil {
			t.Fatalf("FetchIncremental: %v", err)
		}
		if len(items) != 1 || items[0].ExternalID != "f2" {
			t.Fatalf("expected only updated f2, got %+v", items)
		}
		if nextCursor == nil {
			t.Fatal("expected next cursor")
		}

		expectedSecret.Store("drive-secret-v2")
		provider.set("cli_platform_sys", "drive-secret-v2", nil)
		allItems, err := conn.FetchAll(core.WithSystemCredentialScope(context.Background()), cfg, []string{"folder1"})
		if err != nil {
			t.Fatalf("FetchAll after secret rotation: %v", err)
		}
		if len(allItems) != 2 {
			t.Fatalf("expected 2 items after rotation, got %d", len(allItems))
		}
	})

	t.Run("disabled provider fails without silent fallback", func(t *testing.T) {
		provider.set("cli_platform_sys", "drive-secret-v2", core.ErrSystemFeishuAppDisabled)
		defer provider.set("cli_platform_sys", "drive-secret-v2", nil)

		err := conn.Validate(context.Background(), testSystemDriveConfig([]string{"folder1"}))
		if !errors.Is(err, core.ErrSystemFeishuAppDisabled) {
			t.Fatalf("expected ErrSystemFeishuAppDisabled, got %v", err)
		}
	})

	t.Run("custom app regression does not call provider", func(t *testing.T) {
		provider.calls.Store(0)
		expectedSecret.Store("custom-drive-secret")
		defer expectedSecret.Store("drive-secret-v2")

		customSrv := fakeSystemDriveServer(t, "cli_custom_drive", &expectedSecret, files)
		customCfg := &types.DataSourceConfig{
			Type:        types.ConnectorTypeFeishuDrive,
			ResourceIDs: []string{"folder1"},
			Credentials: map[string]interface{}{
				"app_id":     "cli_custom_drive",
				"app_secret": "custom-drive-secret",
				"base_url":   customSrv.URL,
			},
		}
		if err := conn.Validate(context.Background(), customCfg); err != nil {
			t.Fatalf("custom Validate: %v", err)
		}
		if provider.calls.Load() != 0 {
			t.Fatalf("custom mode must not call platform provider, got %d", provider.calls.Load())
		}
	})

	t.Run("lark drive ignores mainland provider", func(t *testing.T) {
		provider.calls.Store(0)
		larkDrive := NewDriveConnectorWithCredentials(core.RegionLarkDrive, provider)
		if larkDrive.systemCreds != nil {
			t.Fatal("lark_drive connector must clear mainland systemCreds provider")
		}
		err := larkDrive.Validate(context.Background(), testSystemDriveConfig([]string{"folder1"}))
		if !errors.Is(err, core.ErrSystemFeishuNotSupportedForRegion) {
			t.Fatalf("expected ErrSystemFeishuNotSupportedForRegion, got %v", err)
		}
		if provider.calls.Load() != 0 {
			t.Fatal("lark_drive connector must not call mainland provider")
		}
	})
}
