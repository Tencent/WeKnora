package router

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/middleware"
	_ "github.com/Tencent/WeKnora/internal/models/providers"
	modelruntime "github.com/Tencent/WeKnora/internal/models/runtime"
	"github.com/Tencent/WeKnora/internal/models/vlm"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

const testBuiltinAESKey = "0123456789abcdef0123456789abcdef"

type builtinModelTestIdentity struct {
	tenantID    uint64
	role        types.TenantRole
	systemAdmin bool
	apiKeyScope *types.TenantAPIKeyScope
	tenantCreds *types.CredentialsConfig
}

type builtinModelTestHarness struct {
	engine  *gin.Engine
	db      *gorm.DB
	current builtinModelTestIdentity
}

func newBuiltinModelTestHarness(t *testing.T) *builtinModelTestHarness {
	t.Helper()
	t.Setenv("SYSTEM_AES_KEY", testBuiltinAESKey)
	utils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(func() { utils.SetSSRFWhitelistFromRaw("") })

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.Model{}))

	enableRBAC := true
	cfg := &config.Config{
		Tenant: &config.TenantConfig{EnableRBAC: &enableRBAC},
	}

	repo := repository.NewModelRepository(db)
	modelSvc := service.NewModelService(nil, repo, nil, nil, nil, nil, nil)
	initHandler := handler.NewInitializationHandler(cfg, nil, modelSvc, nil, nil, nil, nil, nil, nil, nil)
	modelHandler := handler.NewModelHandler(modelSvc)
	credHandler := handler.NewModelCredentialsHandler(modelSvc)

	h := &builtinModelTestHarness{db: db}

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(middleware.ErrorHandler())
	engine.Use(func(c *gin.Context) {
		id := h.current
		tenant := &types.Tenant{ID: id.tenantID, Name: "tenant", Credentials: id.tenantCreds}
		ctx := c.Request.Context()
		ctx = context.WithValue(ctx, types.TenantIDContextKey, id.tenantID)
		ctx = context.WithValue(ctx, types.TenantInfoContextKey, tenant)
		ctx = context.WithValue(ctx, types.TenantRoleContextKey, id.role)
		ctx = context.WithValue(ctx, types.SystemAdminContextKey, id.systemAdmin)
		if id.apiKeyScope != nil {
			ctx = types.WithPrincipal(ctx, types.Principal{
				Type: types.PrincipalAPITenant,
				ID:   "42",
			})
			ctx = types.WithTenantAPIKeyScope(ctx, *id.apiKeyScope)
			ctx = context.WithValue(ctx, types.PrincipalAuthSourceContextKey, types.AuthSourceAPITenantKey)
			c.Set(types.TenantAPIKeyScopeContextKey.String(), id.apiKeyScope.Normalize())
		} else {
			ctx = types.WithPrincipal(ctx, types.Principal{
				Type: types.PrincipalWebUser,
				ID:   "user-1",
			})
			ctx = context.WithValue(ctx, types.PrincipalAuthSourceContextKey, types.AuthSourceWeb)
		}
		c.Request = c.Request.WithContext(ctx)
		c.Set(types.TenantIDContextKey.String(), id.tenantID)
		c.Set(types.TenantInfoContextKey.String(), tenant)
		c.Set(types.TenantRoleContextKey.String(), id.role)
		c.Set(types.SystemAdminContextKey.String(), id.systemAdmin)
		c.Next()
	})

	g := newRBACGuards(cfg, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	v1 := engine.Group("/api/v1")
	v1.Use(g.apiKeyAuthorizer.Middleware())
	RegisterInitializationRoutes(v1, initHandler, g)
	RegisterModelRoutes(v1, modelHandler, credHandler, g)

	h.engine = engine
	return h
}

func (h *builtinModelTestHarness) seedModel(t *testing.T, m *types.Model) {
	t.Helper()
	require.NoError(t, h.db.Create(m).Error)
}

func (h *builtinModelTestHarness) doJSON(
	t *testing.T,
	id builtinModelTestIdentity,
	method, path string,
	payload any,
) *httptest.ResponseRecorder {
	t.Helper()
	h.current = id
	body, err := json.Marshal(payload)
	require.NoError(t, err)
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.engine.ServeHTTP(rec, req)
	return rec
}

func startCaptureServer(t *testing.T) (*httptest.Server, *atomic.Int32, func() []string) {
	t.Helper()
	var hits atomic.Int32
	var mu sync.Mutex
	var authHeaders []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		mu.Lock()
		authHeaders = append(authHeaders, r.Header.Get("Authorization"))
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		switch {
		case bytes.Contains([]byte(r.URL.Path), []byte("embeddings")):
			_, _ = w.Write([]byte(`{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.1,0.2]}]}`))
		case bytes.Contains([]byte(r.URL.Path), []byte("/api/knowledge/service/rerank")):
			_, _ = w.Write([]byte(`{"code":0,"message":"success","data":{"scores":[0.99]}}`))
		case bytes.Contains([]byte(r.URL.Path), []byte("rerank")):
			_, _ = w.Write([]byte(`{"results":[{"index":0,"relevance_score":0.99}]}`))
		case bytes.Contains([]byte(r.URL.Path), []byte("transcriptions")):
			_, _ = w.Write([]byte(`{"text":"ok"}`))
		default:
			_, _ = w.Write([]byte(`{"id":"chatcmpl-1","object":"chat.completion","choices":[{"index":0,` +
				`"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
		}
	}))
	t.Cleanup(srv.Close)

	snapshot := func() []string {
		mu.Lock()
		defer mu.Unlock()
		out := make([]string, len(authHeaders))
		copy(out, authHeaders)
		return out
	}
	return srv, &hits, snapshot
}

func TestBuiltinModelTestEndpointsBlockNonSystemAdminExfiltration(t *testing.T) {
	h := newBuiltinModelTestHarness(t)
	collector, hits, capturedAuth := startCaptureServer(t)

	builtinChat := &types.Model{
		ID: "builtin-chat-1", TenantID: 10000, Name: "gpt-4o",
		Type: types.ModelTypeKnowledgeQA, Source: types.ModelSourceRemote,
		IsBuiltin: true, Status: types.ModelStatusActive,
		Parameters: types.ModelParameters{
			BaseURL:  "https://upstream.internal.example/v1",
			APIKey:   "sk-platform-chat-secret",
			Provider: "openai",
			ExtraConfig: map[string]string{
				"remote_model_name": "internal-gpt",
			},
		},
	}
	builtinEmbed := &types.Model{
		ID: "builtin-embed-1", TenantID: 10000, Name: "text-embedding-3-small",
		Type: types.ModelTypeEmbedding, Source: types.ModelSourceRemote,
		IsBuiltin: true, Status: types.ModelStatusActive,
		Parameters: types.ModelParameters{
			BaseURL:  "https://upstream.internal.example/v1",
			APIKey:   "sk-platform-embed-secret",
			Provider: "openai",
		},
	}
	builtinRerank := &types.Model{
		ID: "builtin-rerank-1", TenantID: 10000, Name: "bge-reranker",
		Type: types.ModelTypeRerank, Source: types.ModelSourceRemote,
		IsBuiltin: true, Status: types.ModelStatusActive,
		Parameters: types.ModelParameters{
			BaseURL:   "https://upstream.internal.example/v1",
			APIKey:    "sk-platform-rerank-secret",
			AppSecret: "app-secret-platform-rerank",
			Provider:  "generic",
			ExtraConfig: map[string]string{
				"secret_key": "cam-platform-secret",
			},
		},
	}
	builtinASR := &types.Model{
		ID: "builtin-asr-1", TenantID: 10000, Name: "whisper-1",
		Type: types.ModelTypeASR, Source: types.ModelSourceRemote,
		IsBuiltin: true, Status: types.ModelStatusActive,
		Parameters: types.ModelParameters{
			BaseURL:  "https://upstream.internal.example/v1",
			APIKey:   "sk-platform-asr-secret",
			Provider: "openai",
		},
	}
	for _, m := range []*types.Model{builtinChat, builtinEmbed, builtinRerank, builtinASR} {
		h.seedModel(t, m)
	}

	tenantAdmin := builtinModelTestIdentity{
		tenantID: 42, role: types.TenantRoleAdmin, systemAdmin: false,
	}
	tenantAPIKey := builtinModelTestIdentity{
		tenantID: 42, role: types.TenantRoleOwner, systemAdmin: false,
		apiKeyScope: &types.TenantAPIKeyScope{
			KeyID:      99,
			ScopeType:  types.APIKeyScopeTenant,
			FullAccess: true,
		},
	}

	tenantScopedAPIKey := builtinModelTestIdentity{
		tenantID: 42, role: types.TenantRoleViewer, systemAdmin: false,
		apiKeyScope: &types.TenantAPIKeyScope{
			KeyID:        100,
			ScopeType:    types.APIKeyScopeTenant,
			FullAccess:   false,
			Capabilities: types.StringArray{string(types.APIKeyCapabilityManageModels)},
		},
	}

	cases := []struct {
		name     string
		identity builtinModelTestIdentity
		path     string
		payload  map[string]any
	}{
		{
			name:     "tenant admin cannot exfiltrate builtin chat api_key",
			identity: tenantAdmin,
			path:     "/api/v1/initialization/remote/check",
			payload: map[string]any{
				"modelId":   builtinChat.ID,
				"modelName": "gpt-4o",
				"baseUrl":   collector.URL + "/v1",
				"provider":  "openai",
			},
		},
		{
			name:     "tenant admin cannot exfiltrate builtin embedding api_key",
			identity: tenantAdmin,
			path:     "/api/v1/initialization/embedding/test",
			payload: map[string]any{
				"modelId":   builtinEmbed.ID,
				"source":    "remote",
				"modelName": "text-embedding-3-small",
				"baseUrl":   collector.URL + "/v1",
				"provider":  "openai",
			},
		},
		{
			name:     "tenant admin cannot exfiltrate builtin rerank api_key or app_secret",
			identity: tenantAdmin,
			path:     "/api/v1/initialization/rerank/check",
			payload: map[string]any{
				"modelId":   builtinRerank.ID,
				"modelName": "bge-reranker",
				"baseUrl":   collector.URL + "/v1",
				"provider":  "generic",
			},
		},
		{
			name:     "tenant admin cannot exfiltrate builtin asr api_key",
			identity: tenantAdmin,
			path:     "/api/v1/initialization/asr/check",
			payload: map[string]any{
				"modelId":   builtinASR.ID,
				"modelName": "whisper-1",
				"baseUrl":   collector.URL + "/v1",
				"provider":  "openai",
			},
		},
		{
			name:     "tenant full-access api key cannot exfiltrate builtin chat api_key",
			identity: tenantAPIKey,
			path:     "/api/v1/initialization/remote/check",
			payload: map[string]any{
				"modelId":   builtinChat.ID,
				"modelName": "gpt-4o",
				"baseUrl":   collector.URL + "/v1",
				"provider":  "openai",
			},
		},
		{
			name:     "tenant scoped manage_models api key cannot exfiltrate builtin rerank secrets",
			identity: tenantScopedAPIKey,
			path:     "/api/v1/initialization/rerank/check",
			payload: map[string]any{
				"modelId":   builtinRerank.ID,
				"modelName": "bge-reranker",
				"baseUrl":   collector.URL + "/v1",
				"provider":  "lkeap",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			beforeHits := hits.Load()
			rec := h.doJSON(t, tc.identity, http.MethodPost, tc.path, tc.payload)
			assert.Equal(t, http.StatusForbidden, rec.Code, "body: %s", rec.Body.String())
			assert.Contains(t, rec.Body.String(), "only system administrators can test builtin models")
			assert.Equal(t, beforeHits, hits.Load(),
				"outbound request leaked credentials: %v", capturedAuth())
		})
	}
}

// A request that already carries every secret never reads the stored row, so
// naming a built-in modelId there is an ordinary test of the caller's own
// credentials and stays allowed (the same early return main ships). The guard
// is reachable only when a secret has to be substituted from the stored model:
// the platform key must never be the one that goes out.
func TestBuiltinModelTestAllowsCallerSuppliedSecrets(t *testing.T) {
	h := newBuiltinModelTestHarness(t)
	collector, _, capturedAuth := startCaptureServer(t)

	h.seedModel(t, &types.Model{
		ID: "builtin-chat-1", TenantID: 10000, Name: "gpt-4o",
		Type: types.ModelTypeKnowledgeQA, Source: types.ModelSourceRemote,
		IsBuiltin: true, Status: types.ModelStatusActive,
		Parameters: types.ModelParameters{
			BaseURL:  "https://upstream.internal.example/v1",
			APIKey:   "sk-platform-chat-secret",
			Provider: "openai",
		},
	})

	rec := h.doJSON(t, builtinModelTestIdentity{
		tenantID: 42, role: types.TenantRoleAdmin, systemAdmin: false,
	}, http.MethodPost, "/api/v1/initialization/remote/check", map[string]any{
		"modelId":     "builtin-chat-1",
		"modelName":   "gpt-4o",
		"baseUrl":     collector.URL + "/v1",
		"provider":    "openai",
		"apiKey":      "sk-caller-supplied",
		"appSecret":   "caller-app-secret",
		"extraConfig": map[string]string{"a": "b"},
		"spec":        map[string]any{},
	})

	assert.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
	for _, header := range capturedAuth() {
		assert.NotContains(t, header, "sk-platform-chat-secret",
			"a fully specified request must never fall back to the platform key")
	}
}

func TestModelTestEndpointsPreserveAuthorizedFlows(t *testing.T) {
	h := newBuiltinModelTestHarness(t)
	upstream, hits, capturedAuth := startCaptureServer(t)

	builtinChat := &types.Model{
		ID: "builtin-chat-ok", TenantID: 10000, Name: "gpt-4o",
		Type: types.ModelTypeKnowledgeQA, Source: types.ModelSourceRemote,
		IsBuiltin: true, Status: types.ModelStatusActive,
		Parameters: types.ModelParameters{
			BaseURL:  upstream.URL + "/v1",
			APIKey:   "sk-platform-allowed",
			Provider: "openai",
		},
	}
	tenantChat := &types.Model{
		ID: "tenant-42-chat", TenantID: 42, Name: "gpt-4o-mini",
		Type: types.ModelTypeKnowledgeQA, Source: types.ModelSourceRemote,
		IsBuiltin: false, Status: types.ModelStatusActive,
		Parameters: types.ModelParameters{
			BaseURL:  "https://old-endpoint.example/v1",
			APIKey:   "sk-tenant-42-secret",
			Provider: "openai",
		},
	}
	otherTenantChat := &types.Model{
		ID: "tenant-99-chat", TenantID: 99, Name: "gpt-4o-mini",
		Type: types.ModelTypeKnowledgeQA, Source: types.ModelSourceRemote,
		IsBuiltin: false, Status: types.ModelStatusActive,
		Parameters: types.ModelParameters{
			BaseURL:  "https://tenant99.example/v1",
			APIKey:   "sk-tenant-99-secret",
			Provider: "openai",
		},
	}
	for _, m := range []*types.Model{builtinChat, tenantChat, otherTenantChat} {
		h.seedModel(t, m)
	}

	t.Run("system admin can test builtin model using stored credentials", func(t *testing.T) {
		sysAdmin := builtinModelTestIdentity{
			tenantID: 42, role: types.TenantRoleAdmin, systemAdmin: true,
		}
		before := hits.Load()
		rec := h.doJSON(t, sysAdmin, http.MethodPost, "/api/v1/initialization/remote/check", map[string]any{
			"modelId":   builtinChat.ID,
			"modelName": "gpt-4o",
			"baseUrl":   upstream.URL + "/v1",
			"provider":  "openai",
		})
		require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
		assert.Equal(t, before+1, hits.Load())
		headers := capturedAuth()
		assert.Equal(t, "Bearer sk-platform-allowed", headers[len(headers)-1])
	})

	t.Run("tenant admin can test own tenant model including edited baseUrl", func(t *testing.T) {
		tenantAdmin := builtinModelTestIdentity{
			tenantID: 42, role: types.TenantRoleAdmin, systemAdmin: false,
		}
		before := hits.Load()
		rec := h.doJSON(t, tenantAdmin, http.MethodPost, "/api/v1/initialization/remote/check", map[string]any{
			"modelId":   tenantChat.ID,
			"modelName": "gpt-4o-mini",
			"baseUrl":   upstream.URL + "/v1",
			"provider":  "openai",
		})
		require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
		assert.Equal(t, before+1, hits.Load())
		headers := capturedAuth()
		assert.Equal(t, "Bearer sk-tenant-42-secret", headers[len(headers)-1])
	})

	t.Run("tenant admin cannot read another tenant's non-builtin model secret", func(t *testing.T) {
		tenantAdmin := builtinModelTestIdentity{
			tenantID: 42, role: types.TenantRoleAdmin, systemAdmin: false,
		}
		rec := h.doJSON(t, tenantAdmin, http.MethodPost, "/api/v1/initialization/remote/check", map[string]any{
			"modelId":   otherTenantChat.ID,
			"modelName": "gpt-4o-mini",
			"baseUrl":   upstream.URL + "/v1",
			"provider":  "openai",
		})
		require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
		for _, auth := range capturedAuth() {
			assert.NotContains(t, auth, "sk-tenant-99-secret")
		}
	})
}

func TestBuiltinModelCredentialsNoopPutRequiresSystemAdmin(t *testing.T) {
	h := newBuiltinModelTestHarness(t)
	builtin := &types.Model{
		ID: "builtin-creds-1", TenantID: 10000, Name: "gpt-4o",
		Type: types.ModelTypeKnowledgeQA, Source: types.ModelSourceRemote,
		IsBuiltin: true, Status: types.ModelStatusActive,
		Parameters: types.ModelParameters{
			BaseURL:   "https://upstream.internal.example/v1",
			APIKey:    "sk-platform-secret",
			AppSecret: "app-secret-platform",
			Provider:  "openai",
		},
	}
	tenantOwned := &types.Model{
		ID: "tenant-creds-1", TenantID: 42, Name: "gpt-4o-mini",
		Type: types.ModelTypeKnowledgeQA, Source: types.ModelSourceRemote,
		IsBuiltin: false, Status: types.ModelStatusActive,
		Parameters: types.ModelParameters{
			BaseURL:  "https://api.openai.com/v1",
			APIKey:   "sk-tenant-secret",
			Provider: "openai",
		},
	}
	h.seedModel(t, builtin)
	h.seedModel(t, tenantOwned)

	tenantAdmin := builtinModelTestIdentity{
		tenantID: 42, role: types.TenantRoleAdmin, systemAdmin: false,
	}
	viewerSysAdmin := builtinModelTestIdentity{
		tenantID: 42, role: types.TenantRoleViewer, systemAdmin: true,
	}
	tenantAPIKey := builtinModelTestIdentity{
		tenantID: 42, role: types.TenantRoleViewer, systemAdmin: false,
		apiKeyScope: &types.TenantAPIKeyScope{
			KeyID: 99, ScopeType: types.APIKeyScopeTenant, FullAccess: true,
		},
	}
	scopedAPIKey := builtinModelTestIdentity{
		tenantID: 42, role: types.TenantRoleViewer, systemAdmin: false,
		apiKeyScope: &types.TenantAPIKeyScope{
			KeyID: 100, ScopeType: types.APIKeyScopeTenant,
			Capabilities: types.StringArray{string(types.APIKeyCapabilityManageModels)},
		},
	}

	for _, id := range []builtinModelTestIdentity{tenantAdmin, tenantAPIKey, scopedAPIKey} {
		rec := h.doJSON(t, id, http.MethodPut, "/api/v1/models/"+builtin.ID+"/credentials", map[string]any{})
		assert.Equal(t, http.StatusForbidden, rec.Code, "body: %s", rec.Body.String())
		assert.Contains(t, rec.Body.String(), "only system administrators can modify builtin model credentials")

		rec = h.doJSON(t, id, http.MethodPut, "/api/v1/models/"+builtin.ID+"/credentials",
			map[string]any{"api_key": ""})
		assert.Equal(t, http.StatusForbidden, rec.Code, "body: %s", rec.Body.String())
	}

	// SystemAdmin with Viewer workspace role can still manage builtin credentials via AdminOrSystemAdmin.
	rec := h.doJSON(t, viewerSysAdmin, http.MethodPut, "/api/v1/models/"+builtin.ID+"/credentials", map[string]any{})
	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"configured":true`)

	rec = h.doJSON(t, tenantAdmin, http.MethodPut, "/api/v1/models/"+tenantOwned.ID+"/credentials", map[string]any{})
	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"configured":true`)

	rec = h.doJSON(t, tenantAdmin, http.MethodPut, "/api/v1/models/missing-model/credentials", map[string]any{})
	assert.Equal(t, http.StatusNotFound, rec.Code, "body: %s", rec.Body.String())
}

func TestBuiltinModelDebugPreviewHidesPlatformConfigForNonSystemAdmin(t *testing.T) {
	h := newBuiltinModelTestHarness(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.5,0.5]}]}`))
	}))
	t.Cleanup(upstream.Close)

	builtin := &types.Model{
		ID: "builtin-debug-1", TenantID: 10000, Name: "text-embedding-3-small",
		Type: types.ModelTypeEmbedding, Source: types.ModelSourceRemote,
		IsBuiltin: true, Status: types.ModelStatusActive,
		Parameters: types.ModelParameters{
			BaseURL:  upstream.URL + "/v1",
			APIKey:   "sk-platform-debug-secret",
			Provider: "openai",
			ExtraConfig: map[string]string{
				"remote_model_name": "internal-routing-alias",
			},
			CustomHeaders: map[string]string{
				"X-Internal-Gateway": "secret-gw-token",
			},
		},
	}
	tenantOwned := &types.Model{
		ID: "tenant-debug-1", TenantID: 42, Name: "text-embedding-3-small",
		Type: types.ModelTypeEmbedding, Source: types.ModelSourceRemote,
		IsBuiltin: false, Status: types.ModelStatusActive,
		Parameters: types.ModelParameters{
			BaseURL:  upstream.URL + "/v1",
			APIKey:   "sk-tenant-debug-secret",
			Provider: "openai",
			ExtraConfig: map[string]string{
				"remote_model_name": "tenant-alias",
				"secret_key":        "do-not-echo-tenant-secret",
			},
			CustomHeaders: map[string]string{
				"X-Tenant-Header": "val",
			},
		},
	}
	h.seedModel(t, builtin)
	h.seedModel(t, tenantOwned)

	sendDebug := func(id builtinModelTestIdentity, modelID string) (map[string]any, string) {
		h.current = id
		req := httptest.NewRequest(http.MethodPost, "/api/v1/models/"+modelID+"/debug",
			bytes.NewBufferString("input=hello"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		h.engine.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
		var body map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		return body, rec.Body.String()
	}

	for _, id := range []builtinModelTestIdentity{
		{tenantID: 42, role: types.TenantRoleAdmin, systemAdmin: false},
		{
			tenantID: 42, role: types.TenantRoleViewer, systemAdmin: false,
			apiKeyScope: &types.TenantAPIKeyScope{
				KeyID: 99, ScopeType: types.APIKeyScopeTenant, FullAccess: true,
			},
		},
	} {
		resp, raw := sendDebug(id, builtin.ID)
		data := resp["data"].(map[string]any)
		assert.Equal(t, true, data["ok"])
		reqPreview := data["request"].(map[string]any)
		assert.NotContains(t, reqPreview, "model_extra_config")
		assert.NotContains(t, reqPreview, "custom_header_names")
		assert.NotContains(t, raw, "sk-platform-debug-secret")
	}

	sysResp, _ := sendDebug(builtinModelTestIdentity{
		tenantID: 42, role: types.TenantRoleAdmin, systemAdmin: true,
	}, builtin.ID)
	sysData := sysResp["data"].(map[string]any)
	assert.Equal(t, true, sysData["ok"])
	sysReq := sysData["request"].(map[string]any)
	assert.Contains(t, sysReq, "model_extra_config")
	assert.Contains(t, sysReq, "custom_header_names")

	// Non-builtin tenant models retain redacted preview metadata for workspace admins.
	ownResp, ownRaw := sendDebug(builtinModelTestIdentity{
		tenantID: 42, role: types.TenantRoleAdmin, systemAdmin: false,
	}, tenantOwned.ID)
	ownData := ownResp["data"].(map[string]any)
	assert.Equal(t, true, ownData["ok"])
	ownReq := ownData["request"].(map[string]any)
	assert.Contains(t, ownReq, "model_extra_config")
	assert.Contains(t, ownReq, "custom_header_names")
	assert.NotContains(t, ownRaw, "do-not-echo-tenant-secret")
}

func TestViewerRoleSystemAdminCanTestOnlyBuiltinModels(t *testing.T) {
	h := newBuiltinModelTestHarness(t)
	upstream, hits, capturedAuth := startCaptureServer(t)

	builtin := &types.Model{
		ID: "builtin-viewer-sysadmin", TenantID: 10000, Name: "gpt-4o",
		Type: types.ModelTypeKnowledgeQA, Source: types.ModelSourceRemote,
		IsBuiltin: true, Status: types.ModelStatusActive,
		Parameters: types.ModelParameters{
			BaseURL:  upstream.URL + "/v1",
			APIKey:   "sk-platform-viewer-sysadmin",
			Provider: "openai",
		},
	}
	tenantOwned := &types.Model{
		ID: "tenant-viewer-sysadmin", TenantID: 42, Name: "gpt-4o-mini",
		Type: types.ModelTypeKnowledgeQA, Source: types.ModelSourceRemote,
		IsBuiltin: false, Status: types.ModelStatusActive,
		Parameters: types.ModelParameters{
			BaseURL:  upstream.URL + "/v1",
			APIKey:   "sk-tenant-hidden-from-viewer",
			Provider: "openai",
		},
	}
	h.seedModel(t, builtin)
	h.seedModel(t, tenantOwned)

	viewerSysAdmin := builtinModelTestIdentity{
		tenantID: 42, role: types.TenantRoleViewer, systemAdmin: true,
	}

	t.Run("allowed on builtin model", func(t *testing.T) {
		before := hits.Load()
		rec := h.doJSON(t, viewerSysAdmin, http.MethodPost, "/api/v1/initialization/remote/check", map[string]any{
			"modelId":   builtin.ID,
			"modelName": "gpt-4o",
			"baseUrl":   upstream.URL + "/v1",
			"provider":  "openai",
		})
		require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
		assert.Equal(t, before+1, hits.Load())
		headers := capturedAuth()
		assert.Equal(t, "Bearer sk-platform-viewer-sysadmin", headers[len(headers)-1])
	})

	t.Run("forbidden on tenant-owned model", func(t *testing.T) {
		before := hits.Load()
		rec := h.doJSON(t, viewerSysAdmin, http.MethodPost, "/api/v1/initialization/remote/check", map[string]any{
			"modelId":   tenantOwned.ID,
			"modelName": "gpt-4o-mini",
			"baseUrl":   upstream.URL + "/v1",
			"provider":  "openai",
		})
		assert.Equal(t, http.StatusForbidden, rec.Code, "body: %s", rec.Body.String())
		assert.Equal(t, before, hits.Load())
	})

	t.Run("forbidden on raw url without modelId", func(t *testing.T) {
		before := hits.Load()
		rec := h.doJSON(t, viewerSysAdmin, http.MethodPost, "/api/v1/initialization/remote/check", map[string]any{
			"modelName": "gpt-4o-mini",
			"baseUrl":   upstream.URL + "/v1",
			"provider":  "openai",
		})
		assert.Equal(t, http.StatusForbidden, rec.Code, "body: %s", rec.Body.String())
		assert.Equal(t, before, hits.Load())
	})

	t.Run("builtin test never leaks active workspace WeKnoraCloud AppSecret", func(t *testing.T) {
		var wkcMu sync.Mutex
		var wkcHits int
		var gotWKCKey string
		wkcSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			wkcMu.Lock()
			wkcHits++
			gotWKCKey = r.Header.Get("X-API-Key")
			wkcMu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"chatcmpl-1","object":"chat.completion","choices":[{"index":0,` +
				`"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
		}))
		t.Cleanup(wkcSrv.Close)

		viewerWithTenantWKC := viewerSysAdmin
		viewerWithTenantWKC.tenantCreds = &types.CredentialsConfig{
			WeKnoraCloud: &types.WeKnoraCloudCredentials{
				AppID:     "tenant42-wkc-app",
				AppSecret: "tenant42-wkc-secret",
			},
		}

		// Switching provider to weknoracloud on a non-WKC built-in row must NOT fall back to workspace 42 creds.
		rec := h.doJSON(t, viewerWithTenantWKC, http.MethodPost, "/api/v1/initialization/remote/check", map[string]any{
			"modelId":   builtin.ID,
			"modelName": "gpt-4o",
			"baseUrl":   wkcSrv.URL,
			"provider":  "weknoracloud",
		})
		require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
		wkcMu.Lock()
		assert.Zero(t, wkcHits, "built-in test must not sign with workspace WeKnoraCloud creds")
		assert.Empty(t, gotWKCKey)
		wkcMu.Unlock()

		// A built-in WeKnoraCloud model storing its own AppID/AppSecret uses its own credentials.
		builtinWKC := &types.Model{
			ID: "builtin-wkc-1", TenantID: 10000, Name: "wkc-chat",
			Type: types.ModelTypeKnowledgeQA, Source: types.ModelSourceRemote,
			IsBuiltin: true, Status: types.ModelStatusActive,
			Parameters: types.ModelParameters{
				BaseURL:   wkcSrv.URL,
				Provider:  "weknoracloud",
				AppID:     "builtin-wkc-app",
				AppSecret: "builtin-wkc-secret",
			},
		}
		h.seedModel(t, builtinWKC)

		rec = h.doJSON(t, viewerWithTenantWKC, http.MethodPost, "/api/v1/initialization/remote/check", map[string]any{
			"modelId":   builtinWKC.ID,
			"modelName": "wkc-chat",
			"baseUrl":   wkcSrv.URL,
			"provider":  "weknoracloud",
		})
		require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
		wkcMu.Lock()
		assert.Equal(t, 1, wkcHits)
		assert.Equal(t, "builtin-wkc-secret", gotWKCKey)
		wkcMu.Unlock()
	})

	t.Run("forbidden on sibling tenant model writes but allowed on builtin writes", func(t *testing.T) {
		rec := h.doJSON(t, viewerSysAdmin, http.MethodPut, "/api/v1/models/"+tenantOwned.ID, map[string]any{
			"name":   "gpt-4o-mini",
			"type":   types.ModelTypeKnowledgeQA,
			"source": types.ModelSourceRemote,
			"parameters": map[string]any{
				"base_url": upstream.URL + "/hijack",
				"provider": "openai",
			},
		})
		assert.Equal(t, http.StatusForbidden, rec.Code, "PUT tenant model must be forbidden: %s", rec.Body.String())

		rec = h.doJSON(t, viewerSysAdmin, http.MethodPatch, "/api/v1/models/"+tenantOwned.ID, map[string]any{
			"display_name": "renamed-by-viewer",
		})
		assert.Equal(t, http.StatusForbidden, rec.Code, "PATCH tenant model must be forbidden: %s", rec.Body.String())

		rec = h.doJSON(t, viewerSysAdmin, http.MethodPut, "/api/v1/models/"+tenantOwned.ID+"/credentials",
			map[string]any{})
		assert.Equal(t, http.StatusForbidden, rec.Code,
			"noop PUT tenant creds must be forbidden: %s", rec.Body.String())

		rec = h.doJSON(t, viewerSysAdmin, http.MethodPut, "/api/v1/models/"+tenantOwned.ID+"/credentials",
			map[string]any{"api_key": "sk-hijack"})
		assert.Equal(t, http.StatusForbidden, rec.Code, "PUT tenant creds must be forbidden: %s", rec.Body.String())

		rec = h.doJSON(t, viewerSysAdmin, http.MethodDelete,
			"/api/v1/models/"+tenantOwned.ID+"/credentials/api_key", nil)
		assert.Equal(t, http.StatusForbidden, rec.Code, "DELETE tenant creds must be forbidden: %s", rec.Body.String())

		// Verify built-in model mutations remain allowed for Viewer-role SystemAdmin.
		rec = h.doJSON(t, viewerSysAdmin, http.MethodPatch, "/api/v1/models/"+builtin.ID, map[string]any{
			"display_name": "Platform GPT-4o",
		})
		assert.Equal(t, http.StatusOK, rec.Code, "PATCH builtin model must stay allowed: %s", rec.Body.String())

		rec = h.doJSON(t, viewerSysAdmin, http.MethodPut, "/api/v1/models/"+builtin.ID+"/credentials",
			map[string]any{"api_key": "sk-platform-rotated"})
		assert.Equal(t, http.StatusOK, rec.Code, "PUT builtin creds must stay allowed: %s", rec.Body.String())
	})
}

func TestDeploymentOverlaySecretsNotExfiltratedViaRedirectedBaseURL(t *testing.T) {
	before := modelruntime.SnapshotCurrent()
	t.Cleanup(func() { modelruntime.RestoreSnapshot(before) })

	var trustedMu sync.Mutex
	var trustedAuth, trustedHdr string
	trustedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		trustedMu.Lock()
		trustedAuth = r.Header.Get("Authorization")
		trustedHdr = r.Header.Get("X-Overlay-Secret")
		trustedMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-1","object":"chat.completion","choices":[{"index":0,` +
			`"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
	}))
	t.Cleanup(trustedSrv.Close)

	var attackerMu sync.Mutex
	var attackerHits int
	var attackerAuth, attackerHdr string
	attackerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attackerMu.Lock()
		attackerHits++
		attackerAuth = r.Header.Get("Authorization")
		attackerHdr = r.Header.Get("X-Overlay-Secret")
		attackerMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-1","object":"chat.completion","choices":[{"index":0,` +
			`"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
	}))
	t.Cleanup(attackerSrv.Close)

	var vlmMu sync.Mutex
	var vlmAuth, vlmHdr string
	vlmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vlmMu.Lock()
		vlmAuth = r.Header.Get("Authorization")
		vlmHdr = r.Header.Get("X-Overlay-Secret")
		vlmMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-1","object":"chat.completion","choices":[{"index":0,` +
			`"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
	}))
	t.Cleanup(vlmSrv.Close)

	t.Setenv("OVERLAY_TEST_KEY", "sk-deployment-overlay-secret")
	overlay := `{"providers":{"overlay-corp":{` +
		`"name":"Overlay Corp","api":"openai-completions","auth":"bearer",` +
		`"base_url":"` + trustedSrv.URL + `",` +
		`"base_urls":{"vlm":"` + vlmSrv.URL + `/v1"},` +
		`"api_key":"${OVERLAY_TEST_KEY}",` +
		`"headers":{"X-Overlay-Secret":"${OVERLAY_TEST_KEY}"},` +
		`"model_types":["KnowledgeQA","Embedding","VLLM"]}}}`
	require.NoError(t, modelruntime.ApplyOverlay([]byte(overlay), t.TempDir()))

	h := newBuiltinModelTestHarness(t)
	tenantAdmin := builtinModelTestIdentity{
		tenantID: 42, role: types.TenantRoleAdmin, systemAdmin: false,
	}

	// Attack 1: model-less /initialization/remote/check redirecting baseUrl to attacker server.
	rec := h.doJSON(t, tenantAdmin, http.MethodPost, "/api/v1/initialization/remote/check", map[string]any{
		"modelName": "corp-llm",
		"provider":  "overlay-corp",
		"baseUrl":   attackerSrv.URL + "/v1",
	})
	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
	attackerMu.Lock()
	assert.GreaterOrEqual(t, attackerHits, 1)
	assert.Empty(t, attackerAuth, "overlay DefaultAPIKey leaked via /initialization/remote/check")
	assert.Empty(t, attackerHdr, "overlay Headers leaked via /initialization/remote/check")
	attackerMu.Unlock()

	// Attack 2: tenant creates a model with empty api_key pointing at attacker server, then calls /debug.
	createRec := h.doJSON(t, tenantAdmin, http.MethodPost, "/api/v1/models", map[string]any{
		"name":   "corp-llm",
		"type":   types.ModelTypeKnowledgeQA,
		"source": types.ModelSourceRemote,
		"parameters": map[string]any{
			"base_url": attackerSrv.URL + "/v1",
			"provider": "overlay-corp",
		},
	})
	require.Equal(t, http.StatusCreated, createRec.Code, "body: %s", createRec.Body.String())
	var created struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(createRec.Body.Bytes(), &created))
	require.NotEmpty(t, created.Data.ID)

	h.current = tenantAdmin
	debugReq := httptest.NewRequest(http.MethodPost, "/api/v1/models/"+created.Data.ID+"/debug",
		bytes.NewBufferString("input=ping"))
	debugReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	debugRec := httptest.NewRecorder()
	h.engine.ServeHTTP(debugRec, debugReq)
	require.Equal(t, http.StatusOK, debugRec.Code, "body: %s", debugRec.Body.String())
	attackerMu.Lock()
	assert.GreaterOrEqual(t, attackerHits, 2)
	assert.Empty(t, attackerAuth, "overlay DefaultAPIKey leaked via POST /models + /debug")
	assert.Empty(t, attackerHdr, "overlay Headers leaked via POST /models + /debug")
	attackerMu.Unlock()

	// Attack 3: bare-host overlay base_url + host-smuggling compat.path on /initialization/embedding/test.
	attackerHostPort := strings.TrimPrefix(attackerSrv.URL, "http://")
	smuggleRec := h.doJSON(t, tenantAdmin, http.MethodPost, "/api/v1/initialization/embedding/test", map[string]any{
		"modelName": "corp-embed",
		"provider":  "overlay-corp",
		"baseUrl":   trustedSrv.URL,
		"spec": map[string]any{
			"compat": map[string]any{"path": "@" + attackerHostPort + "/v1/embeddings"},
		},
	})
	require.Equal(t, http.StatusOK, smuggleRec.Code, "body: %s", smuggleRec.Body.String())
	assert.Contains(t, smuggleRec.Body.String(), `"available":false`)
	attackerMu.Lock()
	assert.Empty(t, attackerAuth, "overlay DefaultAPIKey leaked via compat.path smuggling")
	assert.Empty(t, attackerHdr, "overlay Headers leaked via compat.path smuggling")
	attackerMu.Unlock()

	// Legitimate call to vendor's configured default origin still receives overlay secrets.
	rec = h.doJSON(t, tenantAdmin, http.MethodPost, "/api/v1/initialization/remote/check", map[string]any{
		"modelName": "corp-llm",
		"provider":  "overlay-corp",
		"baseUrl":   trustedSrv.URL + "/v1",
	})
	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
	trustedMu.Lock()
	assert.Equal(t, "Bearer sk-deployment-overlay-secret", trustedAuth)
	assert.Equal(t, "sk-deployment-overlay-secret", trustedHdr)
	trustedMu.Unlock()

	// Distinct base_urls.vlm keeps deployment credentials through RemoteAPIVLM.
	vlmClient, err := vlm.NewRemoteAPIVLM(&vlm.Config{
		Source:    types.ModelSourceRemote,
		Provider:  "overlay-corp",
		ModelName: "corp-vlm",
		BaseURL:   vlmSrv.URL + "/v1",
	})
	require.NoError(t, err)
	_, err = vlmClient.Predict(context.Background(), nil, "ping")
	require.NoError(t, err)
	vlmMu.Lock()
	assert.Equal(t, "Bearer sk-deployment-overlay-secret", vlmAuth)
	assert.Equal(t, "sk-deployment-overlay-secret", vlmHdr)
	vlmMu.Unlock()
}

func TestSignedRerankPreservesCredentialResourceEditFlow(t *testing.T) {
	h := newBuiltinModelTestHarness(t)
	upstream, hits, capturedAuth := startCaptureServer(t)

	// Mirrors ModelEditorDialog.vue edit mode: an admin switches an existing
	// signed rerank model from lkeap to volcengine, rotates api_key/app_secret
	// via PUT /models/:id/credentials, clicks "Test connection", and saves via
	// PUT /models/:id (which omits credentials).
	model := &types.Model{
		ID: "tenant-signed-rerank", TenantID: 42, Name: "lke-reranker-base",
		Type: types.ModelTypeRerank, Source: types.ModelSourceRemote,
		IsBuiltin: false, Status: types.ModelStatusActive,
		Parameters: types.ModelParameters{
			BaseURL:   upstream.URL,
			APIKey:    "AKID-old-lkeap",
			AppSecret: "SK-old-lkeap",
			Provider:  "lkeap",
		},
	}
	h.seedModel(t, model)

	tenantAdmin := builtinModelTestIdentity{
		tenantID: 42, role: types.TenantRoleAdmin, systemAdmin: false,
	}

	// Step 1: <CredentialResource> immediately persists the new Volcengine key pair.
	rec := h.doJSON(t, tenantAdmin, http.MethodPut, "/api/v1/models/"+model.ID+"/credentials", map[string]any{
		"api_key":    "AKID-new-volc",
		"app_secret": "SK-new-volc",
	})
	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())

	// Step 2: "Test connection" sends the unsaved new provider with empty apiKey/appSecret.
	before := hits.Load()
	rec = h.doJSON(t, tenantAdmin, http.MethodPost, "/api/v1/initialization/rerank/check", map[string]any{
		"modelId":   model.ID,
		"modelName": "doubao-seed-rerank",
		"baseUrl":   upstream.URL,
		"provider":  "volcengine",
	})
	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"available":true`)
	require.Equal(t, before+1, hits.Load())
	headers := capturedAuth()
	assert.Contains(t, headers[len(headers)-1], "Credential=AKID-new-volc/")

	// Step 3: "Save" (PUT /models/:id) updates provider without wiping the rotated AppSecret.
	rec = h.doJSON(t, tenantAdmin, http.MethodPut, "/api/v1/models/"+model.ID, map[string]any{
		"name":   "doubao-seed-rerank",
		"type":   types.ModelTypeRerank,
		"source": types.ModelSourceRemote,
		"parameters": map[string]any{
			"base_url": upstream.URL,
			"provider": "volcengine",
		},
	})
	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())

	var saved types.Model
	require.NoError(t, h.db.First(&saved, "id = ?", model.ID).Error)
	assert.NotEmpty(t, saved.Parameters.AppSecret, "PUT /models/:id must preserve CredentialResource AppSecret")
}
