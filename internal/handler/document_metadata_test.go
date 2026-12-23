package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type failedCountService struct{ *stubKBOnlyService }

func (failedCountService) ListKnowledgeBases(context.Context) ([]*types.KnowledgeBase, error) {
	return nil, service.ErrDocumentCount
}

func TestDocumentMetadataHTTPError(t *testing.T) {
	svc := failedCountService{&stubKBOnlyService{
		getByID: func(context.Context, string) (*types.KnowledgeBase, error) {
			return &types.KnowledgeBase{ID: "kb", TenantID: 1, KnowledgeCount: 99}, nil
		},
		fillKnowledgeBaseCounts: func(context.Context, *types.KnowledgeBase) error { return errors.New("internal details") },
	}}
	r := newKBHandlerTestRouter(svc)
	h := KnowledgeBaseHandler{service: svc}
	r.GET("/knowledge-bases", h.ListKnowledgeBases)
	for _, path := range []string{"/knowledge-bases", "/knowledge-bases/kb"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, 500, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), service.ErrDocumentCount.Error())
		require.NotContains(t, w.Body.String(), "knowledge_count")
		require.NotContains(t, w.Body.String(), "internal details")
	}
}
