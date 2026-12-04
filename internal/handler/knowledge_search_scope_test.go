package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type scopedFileSearchKB struct {
	interfaces.KnowledgeBaseService
}

func (*scopedFileSearchKB) GetKnowledgeBaseByID(_ context.Context, id string) (*types.KnowledgeBase, error) {
	tenant := uint64(1)
	if id == "foreign" {
		tenant = 2
	}
	return &types.KnowledgeBase{ID: id, TenantID: tenant, Type: types.KnowledgeBaseTypeDocument}, nil
}

type scopedFileSearch struct {
	interfaces.KnowledgeService
	called bool
	scopes []types.KnowledgeSearchScope
}

func (s *scopedFileSearch) SearchKnowledgeForScopes(
	_ context.Context, scopes []types.KnowledgeSearchScope, _ string, _, _ int, _ []string,
) ([]*types.Knowledge, bool, int64, error) {
	s.called = true
	s.scopes = scopes
	return []*types.Knowledge{{ID: "doc", KnowledgeBaseID: scopes[0].KBID}}, false, 1, nil
}

func TestScopedFileSearchAuthorizesStorageTenant(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, id := range []string{"own", "foreign"} {
		t.Run(id, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodGet, "/knowledge/search?keyword=SSL&kb_id="+id, nil)
			ctx := context.WithValue(c.Request.Context(), types.TenantIDContextKey, uint64(1))
			ctx = context.WithValue(ctx, types.UserIDContextKey, "reader")
			ctx = context.WithValue(ctx, types.TenantRoleContextKey, types.TenantRoleViewer)
			c.Request = c.Request.WithContext(ctx)
			svc := &scopedFileSearch{}
			h := &KnowledgeHandler{kbService: &scopedFileSearchKB{}, kgService: svc}
			h.SearchKnowledge(c)
			if id == "foreign" {
				require.NotEmpty(t, c.Errors)
				require.False(t, svc.called)
			} else {
				require.Empty(t, c.Errors)
				require.True(t, svc.called)
				require.Equal(t, []types.KnowledgeSearchScope{{TenantID: 1, KBID: "own"}}, svc.scopes)
			}
		})
	}
}
