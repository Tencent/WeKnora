package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type stubDataSourceService struct {
	interfaces.DataSourceService
	getSyncLogs      func(ctx context.Context, dsID string, limit int, offset int) ([]*types.SyncLog, error)
	getDataSource    func(ctx context.Context, id string) (*types.DataSource, error)
	createDataSource func(ctx context.Context, ds *types.DataSource) (*types.DataSource, error)
	listReusable     func(ctx context.Context, tenantID uint64, connectorType string) ([]*types.DataSource, error)
}

func (s *stubDataSourceService) CreateDataSource(ctx context.Context, ds *types.DataSource) (*types.DataSource, error) {
	if s.createDataSource != nil {
		return s.createDataSource(ctx, ds)
	}
	return ds, nil
}

func (s *stubDataSourceService) ListReusableCredentialSources(
	ctx context.Context, tenantID uint64, connectorType string,
) ([]*types.DataSource, error) {
	if s.listReusable != nil {
		return s.listReusable(ctx, tenantID, connectorType)
	}
	return nil, nil
}

func (s *stubDataSourceService) GetSyncLogs(ctx context.Context, dsID string, limit int, offset int) ([]*types.SyncLog, error) {
	if s.getSyncLogs != nil {
		return s.getSyncLogs(ctx, dsID, limit, offset)
	}
	return nil, nil
}

func (s *stubDataSourceService) GetDataSource(ctx context.Context, id string) (*types.DataSource, error) {
	if s.getDataSource != nil {
		return s.getDataSource(ctx, id)
	}
	return nil, nil
}

type stubKBServiceForDS struct {
	interfaces.KnowledgeBaseService
	getByID func(ctx context.Context, id string) (*types.KnowledgeBase, error)
}

func (s *stubKBServiceForDS) GetKnowledgeBaseByID(ctx context.Context, id string) (*types.KnowledgeBase, error) {
	if s.getByID != nil {
		return s.getByID(ctx, id)
	}
	return nil, nil
}

func newDataSourceTestRouter(h *DataSourceHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(errorCapture())
	r.Use(func(c *gin.Context) {
		if tenantID, ok := c.Request.Context().Value(types.TenantIDContextKey).(uint64); ok {
			c.Set(types.TenantIDContextKey.String(), tenantID)
		}
		c.Next()
	})
	r.GET("/datasource/:id/logs", h.GetSyncLogs)
	return r
}

func newDataSourceCreateTestRouter(h *DataSourceHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		if tenantID, ok := c.Request.Context().Value(types.TenantIDContextKey).(uint64); ok {
			c.Set(types.TenantIDContextKey.String(), tenantID)
		}
		c.Next()
	})
	r.POST("/datasource", h.CreateDataSource)
	r.GET("/datasource/credential-sources", h.ListCredentialSources)
	return r
}

func withDSCtx(req *http.Request, tenantID uint64) *http.Request {
	ctx := req.Context()
	ctx = context.WithValue(ctx, types.TenantIDContextKey, tenantID)
	return req.WithContext(ctx)
}

func TestDataSource_GetSyncLogs_ValidLimitWithinBounds(t *testing.T) {
	var capturedLimit, capturedOffset int
	dsSvc := &stubDataSourceService{
		getDataSource: func(_ context.Context, id string) (*types.DataSource, error) {
			return &types.DataSource{ID: id, KnowledgeBaseID: "kb1"}, nil
		},
		getSyncLogs: func(_ context.Context, _ string, limit int, offset int) ([]*types.SyncLog, error) {
			capturedLimit = limit
			capturedOffset = offset
			return []*types.SyncLog{
				{ID: "log1", DataSourceID: "ds1"},
			}, nil
		},
	}
	kbSvc := &stubKBServiceForDS{
		getByID: func(_ context.Context, _ string) (*types.KnowledgeBase, error) {
			return &types.KnowledgeBase{ID: "kb1", TenantID: 1}, nil
		},
	}
	h := NewDataSourceHandler(dsSvc, kbSvc)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/datasource/ds1/logs?limit=50&offset=25", nil)
	req = withDSCtx(req, 1)
	newDataSourceTestRouter(h).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	if capturedLimit != 50 {
		t.Fatalf("expected limit=50, got %d", capturedLimit)
	}
	if capturedOffset != 25 {
		t.Fatalf("expected offset=25, got %d", capturedOffset)
	}
}

func TestDataSource_GetSyncLogs_LimitExceedingMaximum(t *testing.T) {
	dsSvc := &stubDataSourceService{
		getDataSource: func(_ context.Context, id string) (*types.DataSource, error) {
			return &types.DataSource{ID: id, KnowledgeBaseID: "kb1"}, nil
		},
		getSyncLogs: func(_ context.Context, _ string, _ int, _ int) ([]*types.SyncLog, error) {
			t.Fatalf("service must not be called when limit exceeds maximum")
			return nil, nil
		},
	}
	kbSvc := &stubKBServiceForDS{
		getByID: func(_ context.Context, _ string) (*types.KnowledgeBase, error) {
			return &types.KnowledgeBase{ID: "kb1", TenantID: 1}, nil
		},
	}
	h := NewDataSourceHandler(dsSvc, kbSvc)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/datasource/ds1/logs?limit=999", nil)
	req = withDSCtx(req, 1)
	newDataSourceTestRouter(h).ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for limit > 100, got %d body=%s", w.Code, w.Body.String())
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	errMsg, ok := resp["error"].(string)
	if !ok || errMsg == "" {
		t.Fatalf("expected error message in response")
	}
	if errMsg != "limit must be between 1 and 100" {
		t.Fatalf("expected specific error message, got %q", errMsg)
	}
}

func TestDataSource_GetSyncLogs_MissingLimitDefaultsCorrectly(t *testing.T) {
	var capturedLimit, capturedOffset int
	dsSvc := &stubDataSourceService{
		getDataSource: func(_ context.Context, id string) (*types.DataSource, error) {
			return &types.DataSource{ID: id, KnowledgeBaseID: "kb1"}, nil
		},
		getSyncLogs: func(_ context.Context, _ string, limit int, offset int) ([]*types.SyncLog, error) {
			capturedLimit = limit
			capturedOffset = offset
			return []*types.SyncLog{}, nil
		},
	}
	kbSvc := &stubKBServiceForDS{
		getByID: func(_ context.Context, _ string) (*types.KnowledgeBase, error) {
			return &types.KnowledgeBase{ID: "kb1", TenantID: 1}, nil
		},
	}
	h := NewDataSourceHandler(dsSvc, kbSvc)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/datasource/ds1/logs", nil)
	req = withDSCtx(req, 1)
	newDataSourceTestRouter(h).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	if capturedLimit != 10 {
		t.Fatalf("expected default limit=10, got %d", capturedLimit)
	}
	if capturedOffset != 0 {
		t.Fatalf("expected default offset=0 (page 1), got %d", capturedOffset)
	}
}

func TestDataSource_GetSyncLogs_NonNumericLimitRejected(t *testing.T) {
	dsSvc := &stubDataSourceService{
		getDataSource: func(_ context.Context, id string) (*types.DataSource, error) {
			return &types.DataSource{ID: id, KnowledgeBaseID: "kb1"}, nil
		},
		getSyncLogs: func(_ context.Context, _ string, _ int, _ int) ([]*types.SyncLog, error) {
			t.Fatalf("service must not be called with non-numeric limit")
			return nil, nil
		},
	}
	kbSvc := &stubKBServiceForDS{
		getByID: func(_ context.Context, _ string) (*types.KnowledgeBase, error) {
			return &types.KnowledgeBase{ID: "kb1", TenantID: 1}, nil
		},
	}
	h := NewDataSourceHandler(dsSvc, kbSvc)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/datasource/ds1/logs?limit=abc", nil)
	req = withDSCtx(req, 1)
	newDataSourceTestRouter(h).ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-numeric limit, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestDataSource_GetSyncLogs_ZeroLimitRejected(t *testing.T) {
	dsSvc := &stubDataSourceService{
		getDataSource: func(_ context.Context, id string) (*types.DataSource, error) {
			return &types.DataSource{ID: id, KnowledgeBaseID: "kb1"}, nil
		},
		getSyncLogs: func(_ context.Context, _ string, _ int, _ int) ([]*types.SyncLog, error) {
			t.Fatalf("service must not be called with limit=0")
			return nil, nil
		},
	}
	kbSvc := &stubKBServiceForDS{
		getByID: func(_ context.Context, _ string) (*types.KnowledgeBase, error) {
			return &types.KnowledgeBase{ID: "kb1", TenantID: 1}, nil
		},
	}
	h := NewDataSourceHandler(dsSvc, kbSvc)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/datasource/ds1/logs?limit=0", nil)
	req = withDSCtx(req, 1)
	newDataSourceTestRouter(h).ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for limit=0, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestDataSource_GetSyncLogs_NegativeLimitRejected(t *testing.T) {
	dsSvc := &stubDataSourceService{
		getDataSource: func(_ context.Context, id string) (*types.DataSource, error) {
			return &types.DataSource{ID: id, KnowledgeBaseID: "kb1"}, nil
		},
		getSyncLogs: func(_ context.Context, _ string, _ int, _ int) ([]*types.SyncLog, error) {
			t.Fatalf("service must not be called with negative limit")
			return nil, nil
		},
	}
	kbSvc := &stubKBServiceForDS{
		getByID: func(_ context.Context, _ string) (*types.KnowledgeBase, error) {
			return &types.KnowledgeBase{ID: "kb1", TenantID: 1}, nil
		},
	}
	h := NewDataSourceHandler(dsSvc, kbSvc)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/datasource/ds1/logs?limit=-5", nil)
	req = withDSCtx(req, 1)
	newDataSourceTestRouter(h).ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for negative limit, got %d body=%s", w.Code, w.Body.String())
	}
}

type resourcePageService struct {
	stubDataSourceService
	list func(parent, cursor string, size int) ([]types.Resource, string, error)
}

func (s *resourcePageService) ListAvailableResources(
	_ context.Context, _ string, parent string,
) ([]types.Resource, error) {
	items, _, err := s.list(parent, "", 0)
	return items, err
}

func (s *resourcePageService) ListAvailableResourcesPage(
	_ context.Context, _, parent, cursor string, size int,
) ([]types.Resource, string, error) {
	return s.list(parent, cursor, size)
}

func TestDataSourceResourcePages(t *testing.T) {
	service := &resourcePageService{}
	service.getDataSource = func(_ context.Context, id string) (*types.DataSource, error) {
		return &types.DataSource{ID: id, KnowledgeBaseID: "kb1", Type: types.ConnectorTypeWecomDrive}, nil
	}
	kb := &stubKBServiceForDS{getByID: func(_ context.Context, id string) (*types.KnowledgeBase, error) {
		return &types.KnowledgeBase{ID: id, TenantID: 1}, nil
	}}
	h := NewDataSourceHandler(service, kb)
	r := newDataSourceTestRouter(h)
	r.GET("/datasource/:id/resources", h.ListAvailableResources)
	calls := 0
	service.list = func(parent, cursor string, size int) ([]types.Resource, string, error) {
		calls++
		require.Equal(t, "folder:f", parent)
		switch size {
		case 0: // Legacy clients still get a top-level array.
			return nil, "", nil
		case 25:
			require.Empty(t, cursor)
			return nil, "next+/=", nil
		case 100:
			if cursor == "limited" {
				return nil, "", fmt.Errorf("sensitive detail: %w", datasource.ErrRateLimited)
			}
			require.Equal(t, "next+/=", cursor)
			return nil, "", nil
		default:
			t.Fatal("unexpected page size")
			return nil, "", nil
		}
	}
	for _, tc := range []struct {
		query  string
		tenant uint64
		status int
		want   string
	}{
		{"", 1, 200, `[]`},
		{"&page_size=25", 1, 200, `{"resources":[],"next_cursor":"next+/="}`},
		{"&cursor=next%2B%2F%3D", 1, 200, `{"resources":[]}`},
		{"&cursor=limited", 1, 429, ""},
		{"&page_size=abc", 1, 400, ""},
		{"&page_size=0", 1, 400, ""},
		{"&page_size=101", 1, 400, ""},
		{"&page_size=25", 2, 403, ""},
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/datasource/ds1/resources?parent_id=folder:f"+tc.query, nil)
		r.ServeHTTP(w, withDSCtx(req, tc.tenant))
		require.Equal(t, tc.status, w.Code, tc.query)
		require.NotContains(t, w.Body.String(), "sensitive detail")
		if tc.want != "" {
			require.JSONEq(t, tc.want, w.Body.String())
		}
	}
	require.Equal(t, 4, calls)
}

func TestDataSource_CreateReusesSavedCredentialsServerSide(t *testing.T) {
	const savedCreds = `{"type":"feishu","credentials":{"app_id":"cli_saved","app_secret":"saved-secret"},"resource_ids":["space:node"],"settings":{"parse_mode":"blocks"}}`
	source := &types.DataSource{
		ID:              "source-saved",
		TenantID:        1,
		KnowledgeBaseID: "kb1",
		Type:            "feishu",
		Config:          types.JSON(savedCreds),
	}
	var created *types.DataSource
	dsSvc := &stubDataSourceService{
		getDataSource: func(_ context.Context, id string) (*types.DataSource, error) {
			if id == source.ID {
				return source, nil
			}
			return nil, nil
		},
		createDataSource: func(_ context.Context, ds *types.DataSource) (*types.DataSource, error) {
			created = ds
			return ds, nil
		},
	}
	kbSvc := &stubKBServiceForDS{
		getByID: func(_ context.Context, id string) (*types.KnowledgeBase, error) {
			return &types.KnowledgeBase{ID: id, TenantID: 1}, nil
		},
	}
	h := NewDataSourceHandler(dsSvc, kbSvc)
	r := newDataSourceCreateTestRouter(h)

	body := `{"name":"New Feishu","type":"feishu","knowledge_base_id":"kb1","status":"paused","credentials_source_id":"source-saved","config":{"type":"feishu","credentials":{},"resource_ids":[],"settings":{"parse_mode":"blocks"}}}`
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/datasource", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, withDSCtx(req, 1))

	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	require.NotNil(t, created)
	cfg, err := created.ParseConfig()
	require.NoError(t, err)
	require.Equal(t, "cli_saved", cfg.Credentials["app_id"])
	require.Equal(t, "saved-secret", cfg.Credentials["app_secret"])
	require.Equal(t, []string{}, cfg.ResourceIDs)
	// The saved secret is copied server-side and must never be echoed back.
	require.NotContains(t, w.Body.String(), "saved-secret")
	require.NotContains(t, w.Body.String(), "cli_saved")
}

func TestDataSource_CreateRejectsCredentialsSourceMismatch(t *testing.T) {
	source := &types.DataSource{
		ID:              "source-saved",
		TenantID:        1,
		KnowledgeBaseID: "kb1",
		Type:            "notion",
		Config:          types.JSON(`{"type":"notion","credentials":{"api_key":"ntn_saved"}}`),
	}
	createCalled := false
	dsSvc := &stubDataSourceService{
		getDataSource: func(_ context.Context, _ string) (*types.DataSource, error) { return source, nil },
		createDataSource: func(_ context.Context, ds *types.DataSource) (*types.DataSource, error) {
			createCalled = true
			return ds, nil
		},
	}
	kbSvc := &stubKBServiceForDS{
		getByID: func(_ context.Context, id string) (*types.KnowledgeBase, error) {
			return &types.KnowledgeBase{ID: id, TenantID: 1}, nil
		},
	}
	h := NewDataSourceHandler(dsSvc, kbSvc)
	r := newDataSourceCreateTestRouter(h)

	body := `{"name":"New Feishu","type":"feishu","knowledge_base_id":"kb1","status":"paused","credentials_source_id":"source-saved"}`
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/datasource", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, withDSCtx(req, 1))

	require.Equal(t, http.StatusBadRequest, w.Code)
	require.False(t, createCalled)
}

func TestDataSource_ListCredentialSourcesFiltersConfiguredSources(t *testing.T) {
	dsSvc := &stubDataSourceService{
		listReusable: func(_ context.Context, tenantID uint64, connectorType string) ([]*types.DataSource, error) {
			require.Equal(t, uint64(1), tenantID)
			require.Equal(t, "feishu", connectorType)
			return []*types.DataSource{
				{
					ID: "configured", TenantID: 1, KnowledgeBaseID: "kb1", Name: "飞书 A", Type: "feishu",
					Config: types.JSON(`{"type":"feishu","credentials":{"app_id":"cli_a","app_secret":"secret-a"}}`),
				},
				{
					ID: "empty", TenantID: 1, KnowledgeBaseID: "kb1", Name: "无凭据", Type: "feishu",
					Config: types.JSON(`{"type":"feishu","credentials":{}}`),
				},
			}, nil
		},
	}
	kbSvc := &stubKBServiceForDS{
		getByID: func(_ context.Context, id string) (*types.KnowledgeBase, error) {
			return &types.KnowledgeBase{ID: id, TenantID: 1, Name: "PSCM产品迭代需求"}, nil
		},
	}
	h := NewDataSourceHandler(dsSvc, kbSvc)
	r := newDataSourceCreateTestRouter(h)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/datasource/credential-sources?type=feishu", nil)
	r.ServeHTTP(w, withDSCtx(req, 1))

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var items []map[string]interface{}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &items))
	require.Len(t, items, 1)
	require.Equal(t, "configured", items[0]["id"])
	require.Equal(t, "飞书 A", items[0]["name"])
	require.Equal(t, "PSCM产品迭代需求", items[0]["knowledge_base_name"])
	require.NotContains(t, w.Body.String(), "secret-a")
	require.NotContains(t, w.Body.String(), "cli_a")
}
