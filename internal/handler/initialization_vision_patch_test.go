package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestUpdateKBConfigVisionRejectsInvalidExplicitModel(t *testing.T) {
	for _, fields := range []string{
		`"vlm_config":{"enabled":true,"model_id":"missing"}`,
		`"vlm_config":{"model_id":"missing"}`,
		`"vlm_config":{"enabled":true,"model_id":""}`,
	} {
		t.Run(fields, func(t *testing.T) {
			kb := &types.KnowledgeBase{
				ID: "kb", TenantID: 7,
				VLMConfig: types.VLMConfig{Enabled: true, ModelID: "vision"},
			}
			original := kb.VLMConfig
			repo := &stubInitializationKBRepo{}
			h := &InitializationHandler{
				kbService: &stubInitializationKBService{kb: kb}, kbRepository: repo,
				modelService: &stubTenantStampModelService{
					getModelByID: func(_ context.Context, id string) (*types.Model, error) {
						if id == "missing" {
							return nil, nil
						}
						return &types.Model{ID: id}, nil
					},
				},
			}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Params = gin.Params{{Key: "kbId", Value: "kb"}}
			c.Request = httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"llmModelId":"chat",`+fields+`}`))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Request = c.Request.WithContext(types.WithCaller(c.Request.Context(), types.Caller{
				TenantID: 7, UserID: "admin", Role: types.TenantRoleAdmin,
			}))
			h.UpdateKBConfig(c)
			require.NotEmpty(t, c.Errors)
			require.Nil(t, repo.updated, "invalid model must not be persisted as a silently disabled VLM")
			require.Equal(t, original, kb.VLMConfig)
		})
	}
}

func TestUpdateKBConfigVisionPreservesOmittedAndClearsExplicitCredentials(t *testing.T) {
	for _, fields := range []string{
		`"vlm_config":{"description_language":"fr"}`,
		`"vlm_config":null`,
		`"vlm_config":{"api_key":""}`,
	} {
		t.Run(fields, func(t *testing.T) {
			kb := &types.KnowledgeBase{
				ID: "kb", TenantID: 7,
				VLMConfig: types.VLMConfig{Enabled: true, ModelID: "vision", APIKey: "synthetic-fixture-key"},
			}
			repo := &stubInitializationKBRepo{}
			var lookups []string
			h := &InitializationHandler{
				kbService: &stubInitializationKBService{kb: kb}, kbRepository: repo,
				modelService: &stubTenantStampModelService{
					getModelByID: func(_ context.Context, id string) (*types.Model, error) {
						lookups = append(lookups, id)
						return &types.Model{ID: id}, nil
					},
				},
			}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Params = gin.Params{{Key: "kbId", Value: "kb"}}
			c.Request = httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"llmModelId":"chat",`+fields+`}`))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Request = c.Request.WithContext(types.WithCaller(c.Request.Context(), types.Caller{
				TenantID: 7, UserID: "admin", Role: types.TenantRoleAdmin,
			}))
			h.UpdateKBConfig(c)
			require.Empty(t, c.Errors)
			require.NotNil(t, repo.updated)
			require.True(t, repo.updated.VLMConfig.Enabled)
			require.Equal(t, "vision", repo.updated.VLMConfig.ModelID)
			require.Equal(
				t,
				[]string{"chat"},
				lookups,
				"unrelated settings must not replace or initialize vision models",
			)
			if strings.Contains(fields, "api_key") {
				require.Empty(t, repo.updated.VLMConfig.APIKey)
			} else {
				require.Equal(t, "synthetic-fixture-key", repo.updated.VLMConfig.APIKey)
			}
		})
	}
}
