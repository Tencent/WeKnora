package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/handler/dto"
	"github.com/Tencent/WeKnora/internal/mcp"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

// newDynamicHeaderRouter serves create, update and get over the real service
// and a SQLite repository, as a workspace admin of tenant 1.
func newDynamicHeaderRouter(t *testing.T) *gin.Engine {
	t.Helper()
	utils.SetSSRFWhitelistFromRaw("mcp.example.com")
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	// A move clears the service's OAuth state, and responses read the saved
	// tool directory.
	require.NoError(t, db.AutoMigrate(
		&types.MCPService{}, &types.MCPOAuthClient{}, &types.MCPOAuthToken{}, &types.MCPMetadata{},
	))
	manager := mcp.NewMCPManager(nil)
	t.Cleanup(manager.Shutdown)
	svc := service.NewMCPServiceService(repository.NewMCPServiceRepository(db), manager, nil)
	h := NewMCPServiceHandler(svc, nil, nil, nil, nil)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.ErrorHandler(), func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), uint64(1))
		ctx := context.WithValue(c.Request.Context(), types.TenantIDContextKey, uint64(1))
		ctx = context.WithValue(ctx, types.TenantRoleContextKey, types.TenantRoleAdmin)
		c.Request = c.Request.WithContext(ctx)
	})
	r.POST("/mcp-services", h.CreateMCPService)
	r.PUT("/mcp-services/:id", h.UpdateMCPService)
	r.GET("/mcp-services/:id", h.GetMCPService)
	return r
}

func sendMCP(t *testing.T, r *gin.Engine, method, path, body string) (int, *dto.MCPServiceResponse) {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(rec, req)
	var resp struct {
		Data *dto.MCPServiceResponse `json:"data"`
	}
	if rec.Code == http.StatusOK {
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp), rec.Body.String())
	}
	return rec.Code, resp.Data
}

const dynamicHeaderMapping = `[{"header":"X-Scope-Token","source":"session_secret",` +
	`"name":"scope_token","required":true}]`

func createDynamicHeaderService(t *testing.T, r *gin.Engine) string {
	t.Helper()
	code, created := sendMCP(t, r, http.MethodPost, "/mcp-services", `{
		"name":"scoped","transport_type":"http-streamable","url":"https://mcp.example.com/mcp",
		"headers":{"X-Static":"v"},
		"auth_config":{"auth_type":"bearer","dynamic_headers":`+dynamicHeaderMapping+`}}`)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, []types.MCPDynamicHeader{{
		Header: "X-Scope-Token", Source: types.MCPDynamicHeaderSourceSessionSecret, Name: "scope_token", Required: true,
	}}, created.AuthConfig.DynamicHeaders)
	return created.ID
}

func TestUpdateMCPServiceFromTheConsoleKeepsDynamicHeaders(t *testing.T) {
	r := newDynamicHeaderRouter(t)
	id := createDynamicHeaderService(t, r)

	// The console dialog rebuilds auth_config from its own fields and does
	// not know dynamic_headers.
	code, updated := sendMCP(t, r, http.MethodPut, "/mcp-services/"+id, `{
		"name":"scoped","enabled":true,"transport_type":"http-streamable",
		"advanced_config":{"timeout":30,"retry_count":3,"retry_delay":1},
		"url":"https://mcp.example.com/mcp","headers":{"X-Static":"v2"},
		"auth_config":{"auth_type":"bearer"}}`)
	require.Equal(t, http.StatusOK, code)
	require.Len(t, updated.AuthConfig.DynamicHeaders, 1)

	code, kept := sendMCP(t, r, http.MethodPut, "/mcp-services/"+id,
		`{"auth_config":{"dynamic_headers":null}}`)
	require.Equal(t, http.StatusOK, code)
	require.Len(t, kept.AuthConfig.DynamicHeaders, 1)

	code, cleared := sendMCP(t, r, http.MethodPut, "/mcp-services/"+id, `{"auth_config":{"dynamic_headers":[]}}`)
	require.Equal(t, http.StatusOK, code)
	require.Empty(t, cleared.AuthConfig.DynamicHeaders)

	code, replaced := sendMCP(t, r, http.MethodPut, "/mcp-services/"+id,
		`{"auth_config":{"dynamic_headers":[{"header":"X-Tenant","source":"session_secret","name":"tenant"}]}}`)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "X-Tenant", replaced.AuthConfig.DynamicHeaders[0].Header)
}

func TestMCPServiceMoveDropsDynamicHeaders(t *testing.T) {
	for name, update := range map[string]string{
		"origin":    `{"url":"https://new.example.org/mcp"}`,
		"path":      `{"url":"https://mcp.example.com/v2","auth_config":{"dynamic_headers":null}}`,
		"transport": `{"transport_type":"sse","auth_config":{"dynamic_headers":` + dynamicHeaderMapping + `}}`,
	} {
		t.Run(name, func(t *testing.T) {
			r := newDynamicHeaderRouter(t)
			utils.SetSSRFWhitelistFromRaw("mcp.example.com,new.example.org")
			path := "/mcp-services/" + createDynamicHeaderService(t, r)
			code, _ := sendMCP(t, r, http.MethodPut, path, update)
			require.Equal(t, http.StatusOK, code)
			code, saved := sendMCP(t, r, http.MethodGet, path, "")
			require.Equal(t, http.StatusOK, code)
			require.Empty(t, saved.AuthConfig.DynamicHeaders)
		})
	}
}

func TestMCPServiceRejectsUnsafeDynamicHeaders(t *testing.T) {
	r := newDynamicHeaderRouter(t)
	id := createDynamicHeaderService(t, r)

	for name, body := range map[string]string{
		"reserved header": `{"auth_config":{"dynamic_headers":` +
			`[{"header":"Authorization","source":"session_secret","name":"scope_token"}]}}`,
		"static header taken later": `{"headers":{"x-scope-token":"fixed"}}`,
		"custom header taken later": `{"auth_config":{"custom_headers":{"X-Scope-Token":"fixed"}}}`,
		"malformed mapping":         `{"auth_config":{"dynamic_headers":[{"header":5}]}}`,
		"object instead of list":    `{"auth_config":{"dynamic_headers":{"header":"X-Scope-Token"}}}`,
		"string instead of list":    `{"auth_config":{"dynamic_headers":"X-Scope-Token"}}`,
		"required built-in value": `{"auth_config":{"dynamic_headers":` +
			`[{"header":"X-Caller-Id","source":"builtin","name":"principal.id","required":true}]}}`,
		"unknown built-in value": `{"auth_config":{"dynamic_headers":` +
			`[{"header":"X-Caller-Email","source":"builtin","name":"user.email"}]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			code, _ := sendMCP(t, r, http.MethodPut, "/mcp-services/"+id, body)
			require.Equal(t, http.StatusBadRequest, code)
		})
	}
	code, current := sendMCP(t, r, http.MethodGet, "/mcp-services/"+id, "")
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "X-Scope-Token", current.AuthConfig.DynamicHeaders[0].Header, "rejected updates change nothing")

	code, _ = sendMCP(t, r, http.MethodPost, "/mcp-services", `{
		"name":"bad","transport_type":"sse","url":"https://mcp.example.com/sse","headers":{"X-Scope-Token":"v"},
		"auth_config":{"dynamic_headers":`+dynamicHeaderMapping+`}}`)
	require.Equal(t, http.StatusBadRequest, code)
}

func TestMCPServiceStoresBuiltinDynamicHeaders(t *testing.T) {
	r := newDynamicHeaderRouter(t)
	id := createDynamicHeaderService(t, r)
	code, _ := sendMCP(t, r, http.MethodPut, "/mcp-services/"+id, `{"auth_config":{"dynamic_headers":[`+
		`{"header":"X-Scope-Token","source":"session_secret","name":"scope_token","required":true},`+
		`{"header":"X-Conversation-Id","source":"builtin","name":"conversation.id"}]}}`)
	require.Equal(t, http.StatusOK, code)

	code, stored := sendMCP(t, r, http.MethodGet, "/mcp-services/"+id, "")
	require.Equal(t, http.StatusOK, code)
	secret := types.MCPDynamicHeader{
		Header: "X-Scope-Token", Source: types.MCPDynamicHeaderSourceSessionSecret, Name: "scope_token", Required: true,
	}
	builtin := types.MCPDynamicHeader{
		Header: "X-Conversation-Id", Source: types.MCPDynamicHeaderSourceBuiltin, Name: types.MCPBuiltinConversationID,
	}
	require.Equal(t, []types.MCPDynamicHeader{secret, builtin}, stored.AuthConfig.DynamicHeaders)
}

func TestStaleEditorCannotOverwriteDynamicHeaders(t *testing.T) {
	r := newDynamicHeaderRouter(t)
	code, created := sendMCP(t, r, http.MethodPost, "/mcp-services", `{
		"name":"scoped","transport_type":"http-streamable","url":"https://mcp.example.com/mcp",
		"headers":{"X-Static":"v"},
		"auth_config":{"auth_type":"bearer","dynamic_headers":`+dynamicHeaderMapping+`}}`)
	require.Equal(t, http.StatusOK, code)
	path := "/mcp-services/" + created.ID
	createdStamp, err := created.UpdatedAt.MarshalJSON()
	require.NoError(t, err)

	// The updated_at returned on create must be accepted directly on the first update.
	code, afterCreateEdit := sendMCP(t, r, http.MethodPut, path,
		`{"expected_updated_at":`+string(createdStamp)+`,"auth_config":{"dynamic_headers":`+dynamicHeaderMapping+`}}`)
	require.Equal(t, http.StatusOK, code)
	require.NotEqual(t, created.UpdatedAt, afterCreateEdit.UpdatedAt)

	read := func() string {
		code, svc := sendMCP(t, r, http.MethodGet, path, "")
		require.Equal(t, http.StatusOK, code)
		stamp, err := svc.UpdatedAt.MarshalJSON()
		require.NoError(t, err)
		return string(stamp)
	}
	first, second := read(), read()

	code, _ = sendMCP(t, r, http.MethodPut, path,
		`{"expected_updated_at":`+second+`,"auth_config":{"dynamic_headers":[]}}`)
	require.Equal(t, http.StatusOK, code)

	code, _ = sendMCP(t, r, http.MethodPut, path,
		`{"expected_updated_at":`+first+`,"auth_config":{"dynamic_headers":`+dynamicHeaderMapping+`}}`)
	require.Equal(t, http.StatusConflict, code, "the first editor read the mapping the second one removed")

	code, _ = sendMCP(t, r, http.MethodPut, path, `{"name":"renamed","auth_config":{"auth_type":"bearer"}}`)
	require.Equal(t, http.StatusOK, code, "an edit that leaves the mappings out needs no version")
	code, current := sendMCP(t, r, http.MethodGet, path, "")
	require.Equal(t, http.StatusOK, code)
	require.Empty(t, current.AuthConfig.DynamicHeaders)

	code, _ = sendMCP(t, r, http.MethodPut, path, `{"expected_updated_at":"yesterday"}`)
	require.Equal(t, http.StatusBadRequest, code)
}

func TestUpdateMCPServiceOAuthResource(t *testing.T) {
	r := newDynamicHeaderRouter(t)
	code, created := sendMCP(t, r, http.MethodPost, "/mcp-services", `{
		"name": "oauth",
		"enabled": true,
		"transport_type": "http-streamable",
		"url": "https://mcp.example.com/mcp",
		"auth_config": {"auth_type": "oauth", "resource": "https://mcp.example.com/one"}
	}`)
	require.Contains(t, []int{200, 201}, code)
	require.Equal(t, "https://mcp.example.com/one", created.AuthConfig.Resource)
	for _, tc := range []struct{ body, want string }{
		{`{"auth_config":{"resource":"https://mcp.example.com/two"}}`, "https://mcp.example.com/two"},
		{`{"auth_config":{"auth_type":"oauth"}}`, "https://mcp.example.com/two"},
		{`{"auth_config":{"resource":""}}`, ""},
	} {
		code, updated := sendMCP(t, r, http.MethodPut, "/mcp-services/"+created.ID, tc.body)
		require.Equal(t, http.StatusOK, code)
		require.Equal(t, tc.want, updated.AuthConfig.Resource)
	}
}
