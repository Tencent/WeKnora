package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestKnowledgeBaseDocumentProgressHTTPScopeValidation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &SystemHandler{}
	r := gin.New()
	r.GET("/kb/:kb_id/documents", h.ListKnowledgeBaseDocumentProgress)
	r.GET("/kb/:kb_id/documents/:knowledge_id", h.GetKnowledgeBaseDocumentProgress)
	r.POST("/kb/:kb_id/start", h.StartKnowledgeBaseDocumentWiki)
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{"GET", "/kb/kb/documents?kb_id=other", "", http.StatusBadRequest},
		{"GET", "/kb/kb/documents?page_size=101", "", http.StatusBadRequest},
		{"GET", "/kb/" + strings.Repeat("k", 65) + "/documents", "", http.StatusBadRequest},
		{"GET", "/kb/kb/documents/" + strings.Repeat("d", 65), "", http.StatusBadRequest},
		{"POST", "/kb/kb/start", `{"count":1,"knowledge_base_id":"other"}`, http.StatusBadRequest},
		{"POST", "/kb/kb/start", `{"count":101}`, http.StatusBadRequest},
		{"POST", "/kb/kb/start", `{"count":2,"knowledge_id":"doc"}`, http.StatusBadRequest},
		{"POST", "/kb/kb/start", `{"count":1,"search":"` + strings.Repeat("a", 2048) + `"}`, http.StatusBadRequest},
		{"GET", "/kb/kb/documents", "", http.StatusServiceUnavailable},
		{"GET", "/kb/kb/documents/doc", "", http.StatusServiceUnavailable},
		{"POST", "/kb/kb/start", `{"count":1}`, http.StatusServiceUnavailable},
	} {
		t.Run(tc.method+tc.path+tc.body, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			require.Equal(t, tc.status, w.Code, w.Body.String())
		})
	}
}
