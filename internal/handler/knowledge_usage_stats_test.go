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
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
)

// newUsageStatsDB mirrors migrations/sqlite/000054. Writing the DDL by hand
// rather than AutoMigrate keeps the test honest about the deployed schema.
func newUsageStatsDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	conn.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = conn.Close() })
	require.NoError(t, db.Exec(`
		CREATE TABLE knowledge_usage_daily (
			id VARCHAR(36) PRIMARY KEY,
			tenant_id INTEGER NOT NULL,
			knowledge_base_id VARCHAR(36) NOT NULL,
			knowledge_id VARCHAR(36) NOT NULL,
			stat_date VARCHAR(10) NOT NULL,
			knowledge_title VARCHAR(512) NOT NULL DEFAULT '',
			retrieve_requests INTEGER NOT NULL DEFAULT 0,
			retrieve_chunk_hits INTEGER NOT NULL DEFAULT 0,
			cited_answers INTEGER NOT NULL DEFAULT 0,
			cited_chunks INTEGER NOT NULL DEFAULT 0,
			score_sum REAL NOT NULL DEFAULT 0,
			score_count INTEGER NOT NULL DEFAULT 0,
			first_used_at DATETIME,
			last_used_at DATETIME,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);
		CREATE UNIQUE INDEX uq_usage_scope
			ON knowledge_usage_daily (tenant_id, knowledge_base_id, knowledge_id, stat_date);
		CREATE TABLE knowledges (
			id VARCHAR(36) PRIMARY KEY,
			tenant_id INTEGER NOT NULL,
			knowledge_base_id VARCHAR(36) NOT NULL,
			title VARCHAR(255) NOT NULL DEFAULT '',
			file_name VARCHAR(255) NOT NULL DEFAULT '',
			parse_status VARCHAR(32) NOT NULL DEFAULT 'completed',
			created_at DATETIME,
			deleted_at DATETIME
		);
	`).Error)
	return db
}

func handlerUsageRow(tenantID uint64, kbID, knowledgeID string, requests int) *types.KnowledgeUsageDaily {
	day := time.Now().UTC()
	row := types.NewKnowledgeUsageDaily(tenantID, kbID, knowledgeID, "Doc "+knowledgeID, day)
	row.RetrieveRequests = requests
	row.RetrieveChunkHits = requests * 2
	point := day
	row.FirstUsedAt, row.LastUsedAt = &point, &point
	row.ScoreSum, row.ScoreCount = float64(requests)*0.8, requests
	return row
}

func newUsageStatsRouter(_ *testing.T, db *gorm.DB, kb *types.KnowledgeBase) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(middleware.ErrorHandler())
	router.Use(func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), uint64(1))
		c.Set(types.UserIDContextKey.String(), "u-test")
	})
	svc := &stubKBOnlyService{getByID: func(_ context.Context, id string) (*types.KnowledgeBase, error) {
		if kb != nil {
			return kb, nil
		}
		return &types.KnowledgeBase{ID: id, TenantID: 1}, nil
	}}
	usage := service.NewKnowledgeUsageService(repository.NewKnowledgeUsageRepository(db))
	h := &KnowledgeBaseHandler{service: svc, usageService: usage}
	router.GET("/knowledge-bases/:id/usage-stats", h.GetKnowledgeUsageStats)
	return router
}

func getUsageStats(t *testing.T, r *gin.Engine, query string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/knowledge-bases/kb/usage-stats?"+query, nil))
	return w
}

// TestParseUsageStatsQueryDefaultsToThirtyDays pins the default window and
// every rejection path: a dashboard that omits all parameters must still get a
// sensible answer, and a bad filter must be a 400 rather than a 500.
func TestParseUsageStatsQueryDefaultsToThirtyDays(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	seen := make(chan types.KnowledgeUsageQuery, 1)
	router.GET("/p", func(c *gin.Context) {
		q, err := parseUsageStatsQuery(c, 1, "kb")
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		seen <- q
		c.Status(http.StatusOK)
	})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/p", nil))
	require.Equal(t, http.StatusOK, w.Code)
	q := <-seen
	require.Equal(t, 30, int(q.To.Sub(q.From)/(24*time.Hour))+1,
		"default window is thirty days inclusive")
	require.Equal(t, 0, q.TopLimit, "an absent top_limit falls back to the service default")

	for name, query := range map[string]string{
		"bad from":        "from=2026-13-99",
		"bad to":          "to=not-a-date",
		"inverted range":  "from=2026-12-02&to=2026-12-01",
		"over one year":   "from=2024-01-01&to=2025-01-01",
		"negative top":    "top_limit=-1",
		"non-numeric top": "top_limit=lots",
	} {
		t.Run(name, func(t *testing.T) {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/p?"+query, nil))
			require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
		})
	}
}

// TestGetKnowledgeUsageStatsReturnsAggregates drives the real repository and
// service against SQLite, so the handler is proven end to end rather than
// against a stub that could disagree with the SQL.
func TestGetKnowledgeUsageStatsReturnsAggregates(t *testing.T) {
	db := newUsageStatsDB(t)
	require.NoError(t, db.Exec(`INSERT INTO knowledges
		(id, tenant_id, knowledge_base_id, title, file_name, parse_status, created_at, deleted_at) VALUES
		('doc-a','1','kb','Doc A','a.pdf','completed',CURRENT_TIMESTAMP,NULL),
		('doc-b','1','kb','Doc B','b.pdf','completed',CURRENT_TIMESTAMP,NULL),
		('doc-c','1','kb','Doc C','c.pdf','completed',CURRENT_TIMESTAMP,NULL)`).Error)
	repo := repository.NewKnowledgeUsageRepository(db)
	require.NoError(t, repo.BumpKnowledgeUsage(context.Background(), handlerUsageRow(1, "kb", "doc-a", 2)))
	require.NoError(t, repo.BumpKnowledgeUsage(context.Background(), handlerUsageRow(1, "kb", "doc-b", 1)))

	router := newUsageStatsRouter(t, db, nil)
	w := getUsageStats(t, router, "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var resp struct {
		Success bool                              `json:"success"`
		Data    types.KnowledgeUsageStatsResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.True(t, resp.Success)
	require.Equal(t, "kb", resp.Data.KnowledgeBaseID)
	require.Len(t, resp.Data.Top, 2, "only documents with counters are ranked")
	require.Equal(t, "doc-a", resp.Data.Top[0].KnowledgeID)
	require.GreaterOrEqual(t, resp.Data.Top[0].RetrieveRequests, resp.Data.Top[1].RetrieveRequests)
	require.Equal(t, 3, resp.Data.DocumentTotal, "document_total counts every live document")
	require.Equal(t, 2, resp.Data.ActiveDocumentTotal)
	require.Len(t, resp.Data.ZeroUsage, 1, "doc-c is live and unused")
	require.Equal(t, "doc-c", resp.Data.ZeroUsage[0].KnowledgeID)
	require.NotEmpty(t, resp.Data.Trend, "a used window has a trend line")
}

// TestGetKnowledgeUsageStatsRejectsForeignKB proves the handler does not skip
// the permission check the ordinary detail endpoint relies on.
func TestGetKnowledgeUsageStatsRejectsForeignKB(t *testing.T) {
	db := newUsageStatsDB(t)
	router := newUsageStatsRouter(t, db, &types.KnowledgeBase{ID: "kb", TenantID: 99})
	w := getUsageStats(t, router, "")
	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
}

// TestGetKnowledgeUsageStatsSkipsDeletingAndFallsBackToFileName covers the two
// liveness rules the report shares with the document list: a document mid-deletion
// is not "live", and a document with no title is still identifiable.
func TestGetKnowledgeUsageStatsSkipsDeletingAndFallsBackToFileName(t *testing.T) {
	db := newUsageStatsDB(t)
	require.NoError(t, db.Exec(`INSERT INTO knowledges
		(id, tenant_id, knowledge_base_id, title, file_name, parse_status, created_at, deleted_at) VALUES
		('doc-used','1','kb','Used','used.pdf','completed',CURRENT_TIMESTAMP,NULL),
		('doc-dying','1','kb','Dying','dying.pdf','deleting',CURRENT_TIMESTAMP,NULL),
		('doc-notitle','1','kb','','notitle.pdf','completed',CURRENT_TIMESTAMP,NULL)`).Error)
	repo := repository.NewKnowledgeUsageRepository(db)
	require.NoError(t, repo.BumpKnowledgeUsage(context.Background(), handlerUsageRow(1, "kb", "doc-used", 1)))

	router := newUsageStatsRouter(t, db, nil)
	w := getUsageStats(t, router, "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var resp struct {
		Data types.KnowledgeUsageStatsResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))

	require.Equal(t, 2, resp.Data.DocumentTotal,
		"the document in parse_status 'deleting' is not live")
	require.Len(t, resp.Data.ZeroUsage, 1)
	require.Equal(t, "doc-notitle", resp.Data.ZeroUsage[0].KnowledgeID)
	require.Equal(t, "notitle.pdf", resp.Data.ZeroUsage[0].KnowledgeTitle,
		"an empty title falls back to the file name")
}

func TestParseUsageStatsQueryUsesReportingTimezone(t *testing.T) {
	t.Setenv(types.EnvUsageTimezone, "Asia/Shanghai")
	gin.SetMode(gin.TestMode)
	router := gin.New()
	seen := make(chan types.KnowledgeUsageQuery, 1)
	router.GET("/p", func(c *gin.Context) {
		q, err := parseUsageStatsQuery(c, 1, "kb")
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		seen <- q
		c.Status(http.StatusOK)
	})
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/p?from=2026-12-01&to=2026-12-02", nil))
	require.Equal(t, http.StatusOK, w.Code)
	q := <-seen
	require.Equal(t, "Asia/Shanghai", types.UsageLocationName(q.Location))
	require.Equal(t, "2026-12-01", q.From.Format(types.UsageStatDateLayout))
	require.Equal(t, "2026-12-02", q.To.Format(types.UsageStatDateLayout))
}
