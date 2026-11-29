package handler

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type validationTagRepo struct {
	interfaces.KnowledgeTagRepository
	t     *testing.T
	rows  []*types.KnowledgeTag
	calls int
}

func (r *validationTagRepo) GetByIDs(_ context.Context, tenant uint64, ids []string) ([]*types.KnowledgeTag, error) {
	r.calls++
	require.Equal(r.t, uint64(42), tenant)
	require.Equal(r.t, []string{"a", "b"}, ids)
	return r.rows, nil
}

func TestValidateTagsChecksSelectedIDsInEffectiveKnowledgeBase(t *testing.T) {
	local := &types.KnowledgeTag{ID: "a", KnowledgeBaseID: "kb"}
	for _, tc := range []struct {
		name string
		rows []*types.KnowledgeTag
		want string
	}{
		{"all present", []*types.KnowledgeTag{local, {ID: "b", KnowledgeBaseID: "kb"}}, "true"},
		{"foreign knowledge base", []*types.KnowledgeTag{local, {ID: "b", KnowledgeBaseID: "other"}}, "false"},
		{"deleted tag", []*types.KnowledgeTag{local}, "false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Params = gin.Params{{Key: "id", Value: "kb"}}
			req := httptest.NewRequest("POST", "/", strings.NewReader(`{"ids":["a","b"]}`))
			c.Request = req.WithContext(context.WithValue(req.Context(), types.TenantIDContextKey, uint64(42)))
			repo := &validationTagRepo{t: t, rows: tc.rows}
			h := &TagHandler{tagRepo: repo}
			h.ValidateTags(c)
			require.Empty(t, c.Errors)
			require.Equal(t, 1, repo.calls)
			require.JSONEq(t, `{"success":true,"data":`+tc.want+`}`, rec.Body.String())
		})
	}
}
