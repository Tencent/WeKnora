package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestFilesRejectsAmbiguousLocalTenant(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LOCAL_STORAGE_BASE_DIR", root)
	writeTestFile(t, root, "17/own.txt", "own")
	writeTestFile(t, root, "23/private.txt", "other")
	tenant := &types.Tenant{ID: 17, StorageEngineConfig: &types.StorageEngineConfig{DefaultProvider: "local"}}
	r := gin.New()
	serveFiles(r, nil)
	for _, tc := range []struct {
		path   string
		status int
	}{
		{"local://17/own.txt", http.StatusOK},
		{"local://23/private.txt", http.StatusForbidden},
		{"storage:///17/local://23/private.txt", http.StatusForbidden},
		{"storage://backend/storage://17/local://23/private.txt", http.StatusForbidden},
	} {
		req := httptest.NewRequest(http.MethodGet, "/files?file_path="+url.QueryEscape(tc.path), nil)
		req = req.WithContext(context.WithValue(req.Context(), types.TenantInfoContextKey, tenant))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, tc.status, w.Code, tc.path)
		require.NotContains(t, w.Body.String(), "other")
	}
}
