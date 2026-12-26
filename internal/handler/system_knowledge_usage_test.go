package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type systemUsageKBService struct {
	interfaces.KnowledgeBaseService
	getByID func(context.Context, string) (*types.KnowledgeBase, error)
}

func (s *systemUsageKBService) GetKnowledgeBaseByIDOnly(ctx context.Context, id string) (*types.KnowledgeBase, error) {
	return s.getByID(ctx, id)
}

type systemUsageTenantService struct {
	interfaces.TenantService
	tenant *types.Tenant
}

func (s *systemUsageTenantService) GetTenantByID(_ context.Context, id uint64) (*types.Tenant, error) {
	if s.tenant != nil && s.tenant.ID == id {
		return s.tenant, nil
	}
	return nil, repository.ErrKnowledgeBaseNotFound
}

func newSystemUsageRouter(t *testing.T, kb *types.KnowledgeBase, tenant *types.Tenant) (*gin.Engine, *SystemHandler) {
	t.Helper()
	db := newUsageStatsDB(t)
	require.NoError(t, db.Exec(`
		CREATE TABLE tenants (id INTEGER PRIMARY KEY, name TEXT NOT NULL);
		CREATE TABLE knowledge_bases (
			id TEXT PRIMARY KEY, tenant_id INTEGER NOT NULL, name TEXT NOT NULL,
			is_temporary BOOLEAN NOT NULL DEFAULT 0, deleted_at DATETIME
		);
		INSERT INTO tenants (id, name) VALUES (1, 'Alpha'), (2, 'Beta');
		INSERT INTO knowledge_bases (id, tenant_id, name, is_temporary, deleted_at) VALUES
			('kb1', 1, 'Ops', 0, NULL), ('kb2', 2, 'Sales', 0, NULL);
		INSERT INTO knowledges (id, tenant_id, knowledge_base_id, title, file_name, parse_status,
			created_at, deleted_at) VALUES
			('doc-a',1,'kb1','Doc A','doc-a.pdf','completed',CURRENT_TIMESTAMP,NULL),
			('doc-b',1,'kb1','Doc B','doc-b.pdf','completed',CURRENT_TIMESTAMP,NULL),
			('doc-c',2,'kb2','Doc C','doc-c.pdf','completed',CURRENT_TIMESTAMP,NULL);
	`).Error)
	repo := repository.NewKnowledgeUsageRepository(db)
	ctx := context.Background()
	mk := func(tenantID uint64, kbID, docID string, requests int) *types.KnowledgeUsageDaily {
		day := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
		row := types.NewKnowledgeUsageDaily(tenantID, kbID, docID, "Doc "+docID, day)
		row.RetrieveRequests = requests
		row.RetrieveChunkHits = requests * 2
		point := day
		row.FirstUsedAt, row.LastUsedAt = &point, &point
		return row
	}
	require.NoError(t, repo.BumpKnowledgeUsage(ctx, mk(1, "kb1", "doc-a", 2)))
	require.NoError(t, repo.BumpKnowledgeUsage(ctx, mk(2, "kb2", "doc-c", 5)))

	h := &SystemHandler{
		usageService: service.NewKnowledgeUsageService(repo),
		kbService: &systemUsageKBService{getByID: func(_ context.Context, id string) (*types.KnowledgeBase, error) {
			if kb != nil && kb.ID == id {
				return kb, nil
			}
			return nil, repository.ErrKnowledgeBaseNotFound
		}},
		tenantSvc: &systemUsageTenantService{tenant: tenant},
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/overview", h.ListSystemKnowledgeUsage)
	router.GET("/detail/:kb_id", h.GetSystemKnowledgeUsageDetail)
	return router, h
}

func TestSystemKnowledgeUsageOverviewEndpoint(t *testing.T) {
	tenant := &types.Tenant{ID: 1, Name: "Alpha"}
	kb := &types.KnowledgeBase{ID: "kb1", TenantID: 1, Name: "Ops"}
	router, _ := newSystemUsageRouter(t, kb, tenant)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet,
		"/overview?from=2026-12-01&to=2026-12-02&page=1&page_size=20", nil))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var resp struct {
		Success bool                                       `json:"success"`
		Data    types.SystemKnowledgeUsageOverviewResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.True(t, resp.Success)
	require.Equal(t, 2, resp.Data.Total)
	require.Equal(t, "kb2", resp.Data.Items[0].KnowledgeBaseID, "most retrieved first")
	require.Equal(t, "kb1", resp.Data.Items[1].KnowledgeBaseID)
	require.Equal(t, "Alpha", resp.Data.Items[1].TenantName)
	require.Equal(t, 7, resp.Data.Summary.RetrieveRequests)
	require.Equal(t, 3, resp.Data.Summary.DocumentTotal)
	require.Equal(t, 2, resp.Data.Summary.ActiveDocumentTotal)
	require.Equal(t, 1, resp.Data.Summary.ZeroUsageTotal)
	require.NotEmpty(t, resp.Data.Timezone)
	require.Len(t, resp.Data.Workspaces, 2)

	w = httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/overview?tenant_id=2", nil))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.Equal(t, 1, resp.Data.Total)
	require.Equal(t, "kb2", resp.Data.Items[0].KnowledgeBaseID)

	for name, query := range map[string]string{
		"bad from":   "from=2026-13-99",
		"inverted":   "from=2026-12-02&to=2026-12-01",
		"bad page":   "page=0",
		"bad size":   "page_size=101",
		"bad sort":   "sort=hacked",
		"bad tenant": "tenant_id=abc",
	} {
		t.Run(name, func(t *testing.T) {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/overview?"+query, nil))
			require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
		})
	}
}

func TestSystemKnowledgeUsageDetailEndpoint(t *testing.T) {
	tenant := &types.Tenant{ID: 1, Name: "Alpha"}
	kb := &types.KnowledgeBase{ID: "kb1", TenantID: 1, Name: "Ops"}
	router, _ := newSystemUsageRouter(t, kb, tenant)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet,
		"/detail/kb1?from=2026-12-01&to=2026-12-02", nil))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var resp struct {
		Success bool                                     `json:"success"`
		Data    types.SystemKnowledgeUsageDetailResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.True(t, resp.Success)
	require.Equal(t, uint64(1), resp.Data.TenantID)
	require.Equal(t, "Alpha", resp.Data.TenantName)
	require.Equal(t, "Ops", resp.Data.KnowledgeBaseName)
	require.Equal(t, "kb1", resp.Data.KnowledgeBaseID)
	require.Equal(t, 2, resp.Data.DocumentTotal)
	require.Len(t, resp.Data.Top, 1)
	require.Equal(t, "doc-a", resp.Data.Top[0].KnowledgeID)
	require.Len(t, resp.Data.ZeroUsage, 1)
	require.NotEmpty(t, resp.Data.Timezone)

	w = httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/detail/missing", nil))
	require.Equal(t, http.StatusNotFound, w.Code, w.Body.String())

	w = httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/detail/kb1?from=bad", nil))
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
}
