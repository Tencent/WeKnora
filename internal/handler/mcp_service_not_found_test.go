package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newMCPRegistrationRouter(t *testing.T) (*gin.Engine, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&types.MCPService{}))

	repo := repository.NewMCPServiceRepository(db)
	svc := service.NewMCPServiceService(repo, nil, nil)
	h := NewMCPServiceHandler(svc, nil, nil, nil, nil)
	r := gin.New()
	r.Use(middleware.ErrorHandler(), func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), uint64(1))
	})
	r.DELETE("/mcp-services/:id", h.DeleteMCPService)
	r.GET("/mcp-services/:id/tools", h.GetMCPServiceTools)
	r.GET("/mcp-services/:id/resources", h.GetMCPServiceResources)
	return r, db
}

func TestMCPServiceMissingRegistrationReturnsNotFound(t *testing.T) {
	router, _ := newMCPRegistrationRouter(t)
	for _, tc := range []struct{ method, path string }{
		{http.MethodDelete, "/mcp-services/missing"},
		{http.MethodGet, "/mcp-services/missing/tools"},
		{http.MethodGet, "/mcp-services/missing/resources"},
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		require.Equal(t, http.StatusNotFound, rec.Code, "%s %s: %s", tc.method, tc.path, rec.Body.String())
		require.NotContains(t, rec.Body.String(), "Internal server error")
	}
}

func TestMCPServiceLookupFailureStaysInternalError(t *testing.T) {
	router, db := newMCPRegistrationRouter(t)
	require.NoError(t, db.Create(&types.MCPService{ID: "svc", Name: "Orders", TenantID: 1}).Error)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())

	for _, tc := range []struct{ method, path string }{
		{http.MethodDelete, "/mcp-services/svc"},
		{http.MethodGet, "/mcp-services/svc/tools"},
		{http.MethodGet, "/mcp-services/svc/resources"},
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		require.Equal(t, http.StatusInternalServerError, rec.Code, "%s %s: %s", tc.method, tc.path, rec.Body.String())
		require.NotContains(t, rec.Body.String(), "database is closed")
	}
}
