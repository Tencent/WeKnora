package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type decisionModelTestService struct {
	interfaces.ModelService
	row *types.Model
}

func (s *decisionModelTestService) CreateModel(_ context.Context, model *types.Model) error {
	model.ID = "test-decision"
	s.row = model
	return nil
}

func (s *decisionModelTestService) GetModelByID(_ context.Context, id string) (*types.Model, error) {
	if id != s.row.ID {
		return nil, fmt.Errorf("unexpected model ID %q", id)
	}
	return s.row, nil
}

func TestDecisionModelCreateAndDebug(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")
	utils.ResetSSRFWhitelistForTest()
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	const key = "test-system-one-secret"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/compatible-mode/v1/systemone", r.URL.Path)
		assert.Equal(t, "Bearer "+key, r.Header.Get("Authorization"))
		var request struct {
			Model     string `json:"model"`
			State     string `json:"state"`
			Questions map[string]struct {
				Type         string            `json:"type"`
				Instructions string            `json:"instructions"`
				Criteria     map[string]string `json:"criteria"`
			} `json:"questions"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); !assert.NoError(t, err) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		assert.Equal(t, "decision-model", request.Model)
		assert.Equal(t, "choice", request.Questions["intent"].Type)
		assert.Equal(t, "Route this ticket", request.Questions["intent"].Instructions)
		assert.Equal(t, map[string]string{"billing": "Payments", "technical": "Product faults"}, request.Questions["intent"].Criteria)
		if request.State == "provider error" {
			http.Error(w, "upstream echoed "+key, http.StatusServiceUnavailable)
			return
		}
		assert.Equal(t, "I was charged twice", request.State)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"answers":{"intent":{"type":"choice","choice":"billing","confidence":0.92}}}`))
	}))
	defer upstream.Close()

	service := &decisionModelTestService{}
	handler := &ModelHandler{service: service}
	router := gin.New()
	router.Use(middleware.ErrorHandler(), func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), uint64(1))
		c.Next()
	})
	router.POST("/models", handler.CreateModel)
	router.POST("/models/:id/debug", handler.DebugModel)

	create := func(source string) *httptest.ResponseRecorder {
		body := fmt.Sprintf(`{"name":"decision-model","type":"Decision","source":%q,"parameters":{"provider":"aliyun","base_url":%q,"api_key":%q}}`,
			source, upstream.URL+"/compatible-mode/v1", key)
		req := httptest.NewRequest(http.MethodPost, "/models", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, req)
		return resp
	}
	resp := create("local")
	require.Equal(t, http.StatusBadRequest, resp.Code, resp.Body.String())
	require.Nil(t, service.row)

	resp = create("remote")
	require.Equal(t, http.StatusCreated, resp.Code, resp.Body.String())
	require.NotContains(t, resp.Body.String(), key)
	require.Equal(t, types.ModelTypeDecision, service.row.Type)
	require.Equal(t, types.ModelSourceRemote, service.row.Source)

	const options = `{"decision":{"instructions":"Route this ticket","intents":{"billing":"Payments","technical":"Product faults"}}}`
	runDebug := func(input, opts string) *httptest.ResponseRecorder {
		form := url.Values{"input": {input}, "options": {opts}}
		req := httptest.NewRequest(http.MethodPost, "/models/test-decision/debug", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, req)
		return resp
	}
	resp = runDebug("I was charged twice", "")
	require.Equal(t, http.StatusBadRequest, resp.Code, resp.Body.String())

	resp = runDebug("I was charged twice", options)
	require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
	require.Contains(t, resp.Body.String(), `"ok":true`)
	require.Contains(t, resp.Body.String(), `"raw_response":{"intent":"billing","confidence":0.92}`)
	require.NotContains(t, resp.Body.String(), key)

	resp = runDebug("provider error", options)
	require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
	require.Contains(t, resp.Body.String(), `"ok":false`)
	require.Contains(t, resp.Body.String(), "System One returned HTTP 503")
	require.NotContains(t, resp.Body.String(), key)
}
