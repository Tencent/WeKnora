package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestCopyAgentPersistsLocalizedName(t *testing.T) {
	db := settingsTestDB(t)
	require.NoError(t, db.AutoMigrate(&types.CustomAgent{}))
	repo := repository.NewCustomAgentRepository(db)
	h := &CustomAgentHandler{service: service.NewCustomAgentService(repo, nil, nil, nil, nil, nil, nil, nil)}
	ctx := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(1))

	for _, tc := range []struct{ language, override, name, want string }{
		{"en-US,en;q=0.9", "", "Support", "Support (Copy)"},
		{"en-GB", "", "Support", "Support (Copy)"},
		{"ja-JP", "", "案内", "案内 (コピー)"},
		{"ko-KR", "", "지원", "지원 (사본)"},
		{"ru-RU", "", "Помощь", "Помощь (копия)"},
		{"zh-TW", "", "客服", "客服 (副本)"},
		{"", "", "客服", "客服 (副本)"},
		{"zh-CN", "en-US", "客服", "客服 (Copy)"},
		{"en", "", strings.Repeat("文", 250), strings.Repeat("文", 248) + " (Copy)"},
	} {
		t.Run(tc.language, func(t *testing.T) {
			t.Setenv("WEKNORA_LANGUAGE", tc.override)
			router := gin.New()
			router.Use(middleware.Language())
			router.POST("/api/v1/agents/:id/copy", h.CopyAgent)
			src := &types.CustomAgent{ID: uuid.NewString(), Name: tc.name, TenantID: 1}
			require.NoError(t, repo.CreateAgent(ctx, src))
			req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/agents/"+src.ID+"/copy", nil)
			req.Header.Set("Accept-Language", tc.language)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
			var response struct {
				Data types.CustomAgent `json:"data"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
			require.NotEqual(t, src.ID, response.Data.ID)
			require.Equal(t, tc.want, response.Data.Name)
			stored, err := repo.GetAgentByID(ctx, response.Data.ID, src.TenantID)
			require.NoError(t, err)
			require.Equal(t, tc.want, stored.Name)
		})
	}
}
