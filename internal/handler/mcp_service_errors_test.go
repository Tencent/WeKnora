package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mutationErrorMCPServices returns configured errors from Update and Delete.
type mutationErrorMCPServices struct {
	interfaces.MCPServiceService
	updateErr error
	deleteErr error
}

func (s *mutationErrorMCPServices) UpdateMCPService(context.Context, *types.MCPService, map[string]bool) error {
	return s.updateErr
}

func (s *mutationErrorMCPServices) DeleteMCPService(context.Context, uint64, string) error {
	return s.deleteErr
}

func mcpMutationRouter(svc interfaces.MCPServiceService) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(middleware.ErrorHandler(), func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), uint64(7))
		c.Next()
	})
	h := &MCPServiceHandler{mcpServiceService: svc}
	router.PUT("/mcp-services/:id", h.UpdateMCPService)
	router.DELETE("/mcp-services/:id", h.DeleteMCPService)
	return router
}

func mcpMutationRequest(t *testing.T, router *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body != "" {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	} else {
		req = httptest.NewRequest(method, path, nil)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

type mcpErrorBody struct {
	Success bool `json:"success"`
	Error   struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func decodeMCPError(t *testing.T, w *httptest.ResponseRecorder) mcpErrorBody {
	t.Helper()
	var got mcpErrorBody
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got), w.Body.String())
	return got
}

func TestUpdateMCPService_BuiltinIsForbidden(t *testing.T) {
	router := mcpMutationRouter(&mutationErrorMCPServices{updateErr: types.ErrMCPServiceBuiltin})
	w := mcpMutationRequest(t, router, http.MethodPut, "/mcp-services/deepwiki", `{"name":"should-not-stick"}`)
	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
	got := decodeMCPError(t, w)
	assert.False(t, got.Success)
	assert.Equal(t, 1002, got.Error.Code)
	assert.Equal(t, "builtin MCP services cannot be updated", got.Error.Message)
}

func TestDeleteMCPService_BuiltinIsForbidden(t *testing.T) {
	router := mcpMutationRouter(&mutationErrorMCPServices{deleteErr: types.ErrMCPServiceBuiltin})
	w := mcpMutationRequest(t, router, http.MethodDelete, "/mcp-services/deepwiki", "")
	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
	got := decodeMCPError(t, w)
	assert.False(t, got.Success)
	assert.Equal(t, 1002, got.Error.Code)
	assert.Equal(t, "builtin MCP services cannot be deleted", got.Error.Message)
}

func TestUpdateMCPService_NotFound(t *testing.T) {
	router := mcpMutationRouter(&mutationErrorMCPServices{updateErr: types.ErrMCPServiceNotFound})
	w := mcpMutationRequest(t, router, http.MethodPut, "/mcp-services/missing", `{"name":"x"}`)
	require.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
	got := decodeMCPError(t, w)
	assert.Equal(t, 1003, got.Error.Code)
	assert.Equal(t, "MCP service not found", got.Error.Message)
}

func TestDeleteMCPService_NotFound(t *testing.T) {
	router := mcpMutationRouter(&mutationErrorMCPServices{deleteErr: types.ErrMCPServiceNotFound})
	w := mcpMutationRequest(t, router, http.MethodDelete, "/mcp-services/missing", "")
	require.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
	got := decodeMCPError(t, w)
	assert.Equal(t, 1003, got.Error.Code)
	assert.Equal(t, "MCP service not found", got.Error.Message)
}

func TestUpdateMCPService_UnexpectedErrorIsGeneric500(t *testing.T) {
	inner := fmt.Errorf("ERROR: duplicate key value violates unique constraint")
	router := mcpMutationRouter(&mutationErrorMCPServices{updateErr: inner})
	w := mcpMutationRequest(t, router, http.MethodPut, "/mcp-services/svc-1", `{"name":"x"}`)
	require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
	got := decodeMCPError(t, w)
	assert.Equal(t, 1007, got.Error.Code)
	assert.Equal(t, "Failed to update MCP service", got.Error.Message)
	assert.NotContains(t, w.Body.String(), "duplicate key")
}

func TestDeleteMCPService_UnexpectedErrorIsGeneric500(t *testing.T) {
	inner := fmt.Errorf("ERROR: duplicate key value violates unique constraint")
	router := mcpMutationRouter(&mutationErrorMCPServices{deleteErr: inner})
	w := mcpMutationRequest(t, router, http.MethodDelete, "/mcp-services/svc-1", "")
	require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
	got := decodeMCPError(t, w)
	assert.Equal(t, 1007, got.Error.Code)
	assert.Equal(t, "Failed to delete MCP service", got.Error.Message)
	assert.NotContains(t, w.Body.String(), "duplicate key")
}
