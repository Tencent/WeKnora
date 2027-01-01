package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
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

func newTagRouter(t *testing.T) (*gin.Engine, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&types.KnowledgeTag{}))

	repo := repository.NewKnowledgeTagRepository(db)
	svc, err := service.NewKnowledgeTagService(nil, repo, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	require.NoError(t, err)
	h := NewTagHandler(svc, repo, nil)
	r := gin.New()
	r.Use(middleware.ErrorHandler(), func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), uint64(1))
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), types.TenantIDContextKey, uint64(1)))
	})
	r.PUT("/knowledge-bases/:id/tags/:tag_id", h.UpdateTag)
	r.DELETE("/knowledge-bases/:id/tags/:tag_id", h.DeleteTag)
	return r, db
}

func TestTagMissingRegistrationReturnsNotFound(t *testing.T) {
	router, _ := newTagRouter(t)
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPut, "/knowledge-bases/kb/tags/missing-tag", `{"name":"renamed"}`},
		{http.MethodDelete, "/knowledge-bases/kb/tags/missing-tag", ""},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		if tc.body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusNotFound, rec.Code, "%s %s: %s", tc.method, tc.path, rec.Body.String())
		require.NotContains(t, rec.Body.String(), "Internal server error")
	}
}

func TestTagLookupFailureStaysInternalError(t *testing.T) {
	router, db := newTagRouter(t)
	require.NoError(t, db.WithContext(context.Background()).Create(&types.KnowledgeTag{
		ID: "tag-1", TenantID: 1, KnowledgeBaseID: "kb", Name: "kept",
	}).Error)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())

	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPut, "/knowledge-bases/kb/tags/tag-1", `{"name":"renamed"}`},
		{http.MethodDelete, "/knowledge-bases/kb/tags/tag-1", ""},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		if tc.body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusInternalServerError, rec.Code, "%s %s: %s", tc.method, tc.path, rec.Body.String())
		require.NotContains(t, rec.Body.String(), "database is closed")
	}
}
