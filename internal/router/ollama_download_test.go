package router

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/gin-gonic/gin"
)

func TestOllamaDownloadsRequireSystemAdmin(t *testing.T) {
	r := gin.New()
	guards := &rbacGuards{cfg: &config.Config{}}
	RegisterInitializationRoutes(r.Group("/api/v1"), &handler.InitializationHandler{}, guards)
	for _, route := range []struct{ method, path string }{
		{"POST", "models/download"},
		{"GET", "download/progress/one"},
		{"GET", "download/tasks"},
	} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(route.method, "/api/v1/initialization/ollama/"+route.path, nil))
		if w.Code != http.StatusForbidden {
			t.Errorf("%s status %d", route.path, w.Code)
		}
	}
}
