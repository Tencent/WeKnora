package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type stubMCPToolApprovalService struct {
	interfaces.MCPToolApprovalService
	toolName        string
	requireApproval *bool
	enabled         *bool
	risk            *string
	rows            []*types.MCPToolApproval
	err             error
}

func (s *stubMCPToolApprovalService) ListByService(
	_ context.Context, _ uint64, _ string,
) ([]*types.MCPToolApproval, error) {
	return s.rows, s.err
}

func (s *stubMCPToolApprovalService) SetPolicy(
	_ context.Context, _ uint64, _, toolName string, patch types.MCPToolPolicyPatch,
) error {
	s.toolName = toolName
	s.requireApproval = patch.RequireApproval
	s.enabled = patch.Enabled
	s.risk = patch.Risk
	return s.err
}

func newMCPToolApprovalRouter(svc interfaces.MCPToolApprovalService) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.Use(func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), uint64(7))
		c.Next()
	})
	h := &MCPServiceHandler{mcpToolApprovalService: svc}
	r.GET("/mcp-services/:id/tool-approvals", h.ListMCPToolApprovals)
	r.PUT("/mcp-services/:id/tool-approvals/:tool_name", h.SetMCPToolApproval)
	return r
}

func TestSetMCPToolApprovalRejectsEmptyBody(t *testing.T) {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/mcp-services/svc-1/tool-approvals/get_forecast", bytes.NewBufferString(`{}`))
	req.Header.Set("Content-Type", "application/json")
	newMCPToolApprovalRouter(&stubMCPToolApprovalService{}).ServeHTTP(w, req)
	require.Equal(t, http.StatusBadRequest, w.Code)
}

func TestSetMCPToolApprovalPartialEnabled(t *testing.T) {
	stub := &stubMCPToolApprovalService{}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(
		http.MethodPut,
		"/mcp-services/svc-1/tool-approvals/get_forecast",
		bytes.NewBufferString(`{"enabled":false}`),
	)
	req.Header.Set("Content-Type", "application/json")
	newMCPToolApprovalRouter(stub).ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	require.Nil(t, stub.requireApproval)
	require.NotNil(t, stub.enabled)
	require.False(t, *stub.enabled)
}

func TestSetMCPToolApprovalPartialRequireApproval(t *testing.T) {
	stub := &stubMCPToolApprovalService{}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(
		http.MethodPut,
		"/mcp-services/svc-1/tool-approvals/get_forecast",
		bytes.NewBufferString(`{"require_approval":true}`),
	)
	req.Header.Set("Content-Type", "application/json")
	newMCPToolApprovalRouter(stub).ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	require.NotNil(t, stub.requireApproval)
	require.True(t, *stub.requireApproval)
	require.Nil(t, stub.enabled)
}

func TestSetMCPToolApprovalCombinedFields(t *testing.T) {
	stub := &stubMCPToolApprovalService{}
	body, err := json.Marshal(map[string]bool{"require_approval": true, "enabled": false})
	require.NoError(t, err)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/mcp-services/svc-1/tool-approvals/get_forecast", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	newMCPToolApprovalRouter(stub).ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	require.NotNil(t, stub.requireApproval)
	require.True(t, *stub.requireApproval)
	require.NotNil(t, stub.enabled)
	require.False(t, *stub.enabled)
}

func TestSetMCPToolApprovalPartialRisk(t *testing.T) {
	stub := &stubMCPToolApprovalService{}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(
		http.MethodPut,
		"/mcp-services/svc-1/tool-approvals/delete_record",
		bytes.NewBufferString(`{"risk":"destructive"}`),
	)
	req.Header.Set("Content-Type", "application/json")
	newMCPToolApprovalRouter(stub).ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	require.Nil(t, stub.requireApproval)
	require.Nil(t, stub.enabled)
	require.NotNil(t, stub.risk)
	require.Equal(t, "destructive", *stub.risk)
}

func TestSetMCPToolApprovalClearRiskToAuto(t *testing.T) {
	stub := &stubMCPToolApprovalService{}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(
		http.MethodPut,
		"/mcp-services/svc-1/tool-approvals/delete_record",
		bytes.NewBufferString(`{"risk":""}`),
	)
	req.Header.Set("Content-Type", "application/json")
	newMCPToolApprovalRouter(stub).ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	require.NotNil(t, stub.risk)
	require.Equal(t, "", *stub.risk)
}

func TestSetMCPToolApprovalRejectsInvalidRisk(t *testing.T) {
	stub := &stubMCPToolApprovalService{err: types.ErrInvalidMCPToolPolicy}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(
		http.MethodPut,
		"/mcp-services/svc-1/tool-approvals/delete_record",
		bytes.NewBufferString(`{"risk":"superadmin"}`),
	)
	req.Header.Set("Content-Type", "application/json")
	newMCPToolApprovalRouter(stub).ServeHTTP(w, req)
	require.Equal(t, http.StatusBadRequest, w.Code)
}

func TestSetMCPToolApprovalDecodesSpecialToolName(t *testing.T) {
	stub := &stubMCPToolApprovalService{}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(
		http.MethodPut,
		"/mcp-services/svc-1/tool-approvals/ns%3Atool%20100%25",
		bytes.NewBufferString(`{"risk":"probe"}`),
	)
	req.Header.Set("Content-Type", "application/json")
	newMCPToolApprovalRouter(stub).ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "ns:tool 100%", stub.toolName)
	require.NotNil(t, stub.risk)
	require.Equal(t, "probe", *stub.risk)
}

func TestListMCPToolApprovalsReturnsRiskAndObservedRisk(t *testing.T) {
	stub := &stubMCPToolApprovalService{
		rows: []*types.MCPToolApproval{
			{
				ID:              "row-1",
				ServiceID:       "svc-1",
				ToolName:        "search_docs",
				Enabled:         true,
				RequireApproval: false,
				Risk:            "",
				ObservedRisk:    "write",
			},
			{
				ID:              "row-2",
				ServiceID:       "svc-1",
				ToolName:        "drop_table",
				Enabled:         true,
				RequireApproval: true,
				Risk:            "destructive",
				ObservedRisk:    "write",
			},
		},
	}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/mcp-services/svc-1/tool-approvals", nil)
	newMCPToolApprovalRouter(stub).ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Success bool                    `json:"success"`
		Data    []types.MCPToolApproval `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.True(t, resp.Success)
	require.Len(t, resp.Data, 2)
	require.Equal(t, "", resp.Data[0].Risk)
	require.Equal(t, "write", resp.Data[0].ObservedRisk)
	require.Equal(t, "destructive", resp.Data[1].Risk)
	require.Equal(t, "write", resp.Data[1].ObservedRisk)
}
