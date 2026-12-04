package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestQuestionModelSettingsHTTPPreservesScopeAndOmissions(t *testing.T) {
	for _, tc := range []struct {
		name, section, want string
		shared              bool
		status              int
	}{
		{"legacy omitted", ``, "previous", false, 200},
		{"owner unchanged", `,"questionGeneration":{"modelId":"previous"}`, "previous", false, 200},
		{"legacy nested patch", `,"questionGeneration":{"customInstructions":"updated"}`, "previous", false, 200},
		{"owner explicit", `,"questionGeneration":{"modelId":"questions"}`, "questions", false, 200},
		{"owner inherit", `,"questionGeneration":{"modelId":""}`, "", false, 200},
		{"invalid type", `,"questionGeneration":{"modelId":"embedding"}`, "", false, 400},
		{"inactive", `,"questionGeneration":{"modelId":"inactive"}`, "", false, 400},
		{
			"shared unchanged", `,"questionGeneration":{"modelId":"previous","customInstructions":"updated"}`,
			"previous", true, 200,
		},
		{"shared rebind", `,"questionGeneration":{"modelId":"questions"}`, "", true, 403},
		{"shared inherit", `,"questionGeneration":{"modelId":""}`, "", true, 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			kb := &types.KnowledgeBase{
				ID: "kb", TenantID: 7, SummaryModelID: "chat",
				QuestionGenerationConfig: &types.QuestionGenerationConfig{
					ModelID: "previous", Enabled: true, QuestionCount: 7, CustomInstructions: "original",
				},
			}
			backend := "owner-storage"
			kb.StorageBackendID = &backend
			kb.SetStorageProvider("minio")
			repo := &stubInitializationKBRepo{}
			var lookups []string
			h := &InitializationHandler{
				kbService: &stubInitializationKBService{kb: kb}, kbRepository: repo,
				modelService: &stubTenantStampModelService{
					getModelByID: func(ctx context.Context, id string) (*types.Model, error) {
						lookups = append(lookups, id)
						require.Equal(t, uint64(7), types.MustTenantIDFromContext(ctx))
						model := &types.Model{ID: id, Type: types.ModelTypeKnowledgeQA, Status: types.ModelStatusActive}
						if id == "embedding" {
							model.Type = types.ModelTypeEmbedding
						}
						if id == "inactive" {
							model.Status = types.ModelStatusDownloading
						}
						return model, nil
					},
				},
			}
			gin.SetMode(gin.TestMode)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Params = gin.Params{{Key: "kbId", Value: "kb"}}
			c.Request = httptest.NewRequest(
				http.MethodPut,
				"/",
				strings.NewReader(`{"llmModelId":"chat"`+tc.section+`}`),
			)
			c.Request.Header.Set("Content-Type", "application/json")
			caller := types.Caller{TenantID: 7, UserID: "admin", Role: types.TenantRoleAdmin}
			if tc.shared {
				caller.TenantID = 42
			}
			ctx := types.WithExecutionTenant(types.WithCaller(c.Request.Context(), caller), 7)
			c.Request = c.Request.WithContext(ctx)
			c.Set(middleware.KBAccessContextKey, &access.KBAccess{
				KnowledgeBase: kb, Caller: caller, EffectiveTenantID: 7, Permission: types.OrgRoleAdmin,
			})
			h.UpdateKBConfig(c)
			if tc.status != 200 {
				require.Nil(t, repo.updated)
				require.Len(t, c.Errors, 1)
				var appErr *apperrors.AppError
				require.ErrorAs(t, c.Errors[0].Err, &appErr)
				require.Equal(t, tc.status, appErr.HTTPCode)
				if tc.status == 403 {
					requireForbidden(t, c.Errors[0].Err)
					require.Empty(t, lookups, "foreign binding rejected before private model lookup")
				}
				return
			}
			require.Empty(t, c.Errors)
			require.NotNil(t, repo.updated)
			require.Equal(t, tc.want, repo.updated.QuestionGenerationConfig.ModelID)
			require.True(t, repo.updated.QuestionGenerationConfig.Enabled)
			require.Equal(t, 7, repo.updated.QuestionGenerationConfig.QuestionCount)
			require.Equal(t, "minio", repo.updated.GetStorageProvider())
			require.Equal(t, backend, *repo.updated.StorageBackendID, "model-only saves cannot rebind storage")
			require.NotContains(
				t,
				lookups,
				"previous",
				"omitted or shared echoed bindings need no owner-model metadata read",
			)
		})
	}
}
