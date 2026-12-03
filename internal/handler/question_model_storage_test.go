package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type modelSettingsStorageKnowledge struct {
	interfaces.KnowledgeService
	reads int
}

func (s *modelSettingsStorageKnowledge) ListPagedKnowledgeByKnowledgeBaseID(
	context.Context, string, *types.Pagination, types.KnowledgeListFilter,
) (*types.PageResult, error) {
	s.reads++
	return &types.PageResult{}, nil
}

// This contract also runs unchanged against the old baseline: it does not
// depend on the newly introduced question-model field or helper.
func TestModelOnlySettingsPreserveOmittedOwnerStorage(t *testing.T) {
	backend := "owner-storage"
	kb := &types.KnowledgeBase{ID: "kb", TenantID: 7, StorageBackendID: &backend}
	kb.SetStorageProvider("minio")
	repo := &stubInitializationKBRepo{}
	knowledge := &modelSettingsStorageKnowledge{}
	h := &InitializationHandler{
		kbService: &stubInitializationKBService{kb: kb}, kbRepository: repo, knowledgeService: knowledge,
		modelService: &stubTenantStampModelService{
			getModelByID: func(_ context.Context, id string) (*types.Model, error) {
				return &types.Model{ID: id, Type: types.ModelTypeKnowledgeQA, Status: types.ModelStatusActive}, nil
			},
		},
	}
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Params = gin.Params{{Key: "kbId", Value: "kb"}}
	c.Request = httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"llmModelId":"chat"}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Request = c.Request.WithContext(types.WithCaller(c.Request.Context(), types.Caller{
		TenantID: 7, UserID: "admin", Role: types.TenantRoleAdmin,
	}))
	h.UpdateKBConfig(c)
	require.Empty(t, c.Errors)
	require.NotNil(t, repo.updated)
	require.Equal(t, "minio", repo.updated.GetStorageProvider(), "omission must not become a local-storage rebind")
	require.Equal(t, backend, *repo.updated.StorageBackendID)
	require.Zero(t, knowledge.reads, "a model-only save does not inspect source documents for a storage change")
}
