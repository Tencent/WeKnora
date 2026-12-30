package router

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/infrastructure/docparser"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type docReaderAuditRecorder struct {
	interfaces.AuditLogService
	entries []*types.AuditLog
}

func (r *docReaderAuditRecorder) Log(_ context.Context, entry *types.AuditLog) error {
	r.entries = append(r.entries, entry)
	return nil
}

func (r *docReaderAuditRecorder) LogDenied(
	_ context.Context, _ *gin.Context, _ uint64, _, _ string, _ types.TenantRole,
) error {
	return nil
}

func newStubDocReaderHTTPServer(
	t *testing.T, markdown string, validPrefix string, hits *atomic.Int32,
) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits != nil {
			hits.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case validPrefix + docparser.PathListEngines:
			_, _ = w.Write([]byte(`{"engines":[]}`))
		case validPrefix + docparser.PathRead:
			payload, _ := json.Marshal(map[string]any{
				"markdown_content": markdown,
			})
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

type reconnectCaller struct {
	name                string
	userID              string
	role                types.TenantRole
	systemAdmin         bool
	canAccessAllTenants bool
	apiKeyScope         *types.TenantAPIKeyScope
}

func TestDocReaderReconnectBlocksNonSystemAdminAndPreservesGlobalReader(t *testing.T) {
	gin.SetMode(gin.TestMode)
	secutils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(secutils.ResetSSRFWhitelistForTest)

	var legitHits, attackerHits, newLegitHits atomic.Int32
	legitServer := newStubDocReaderHTTPServer(t, "legit-markdown", "", &legitHits)
	attackerServer := newStubDocReaderHTTPServer(t, "poisoned-markdown", "", &attackerHits)
	longSecretPrefix := "/" + strings.Repeat("secret-segment/", 6)
	longSecretPrefix = strings.TrimSuffix(longSecretPrefix, "/")
	newLegitServer := newStubDocReaderHTTPServer(t, "updated-legit-markdown", longSecretPrefix, &newLegitHits)

	globalReader, err := docparser.NewHTTPDocumentReader(legitServer.URL)
	require.NoError(t, err)

	auditRecorder := &docReaderAuditRecorder{}
	sysHandler := handler.NewSystemHandler(
		nil, nil, globalReader, nil, nil, nil, nil, nil, auditRecorder, nil, nil, nil, nil, nil, nil, nil,
	)

	unauthorizedCallers := []reconnectCaller{
		{name: "tenant-viewer", userID: "u-viewer", role: types.TenantRoleViewer},
		{name: "tenant-contributor", userID: "u-contrib", role: types.TenantRoleContributor},
		{name: "tenant-admin", userID: "u-admin", role: types.TenantRoleAdmin},
		{name: "tenant-owner", userID: "u-owner", role: types.TenantRoleOwner},
		{
			name:                "cross-tenant-superuser-not-system-admin",
			userID:              "u-cross",
			role:                types.TenantRoleOwner,
			canAccessAllTenants: true,
		},
		{
			name:   "tenant-full-access-api-key",
			userID: "key:1",
			role:   types.TenantRoleOwner,
			apiKeyScope: &types.TenantAPIKeyScope{
				KeyID:      1,
				ScopeType:  types.APIKeyScopeTenant,
				FullAccess: true,
			},
		},
		{
			name:   "tenant-vector-store-api-key",
			userID: "key:2",
			apiKeyScope: &types.TenantAPIKeyScope{
				KeyID:        2,
				ScopeType:    types.APIKeyScopeTenant,
				Capabilities: types.StringArray{string(types.APIKeyCapabilityManageVectorStores)},
			},
		},
		{
			name:   "platform-runtime-api-key",
			userID: "platform-key:3",
			apiKeyScope: &types.TenantAPIKeyScope{
				KeyID:     3,
				ScopeType: types.APIKeyScopePlatform,
				Capabilities: types.StringArray{
					string(types.APIKeyCapabilitySystemRuntimeManage),
					string(types.APIKeyCapabilitySystemSettingsManage),
				},
			},
		},
	}

	// Gate must hold whether workspace RBAC is enforced or disabled.
	for _, enforceRBAC := range []bool{false, true} {
		enforce := enforceRBAC
		crossTenant := true
		cfg := &config.Config{
			Tenant: &config.TenantConfig{
				EnableRBAC:              &enforce,
				EnableCrossTenantAccess: crossTenant,
			},
		}
		g := &rbacGuards{
			cfg:              cfg,
			apiKeyAuthorizer: middleware.NewAPIKeyRouteAuthorizer(),
		}

		var active reconnectCaller
		r := gin.New()
		v1 := r.Group("/api/v1")
		v1.Use(func(c *gin.Context) {
			ctx := types.WithCaller(c.Request.Context(), types.Caller{
				TenantID: 1001,
				UserID:   active.userID,
				Role:     active.role,
			})
			ctx = context.WithValue(ctx, types.UserIDContextKey, active.userID)
			ctx = context.WithValue(ctx, types.SystemAdminContextKey, active.systemAdmin)
			if active.canAccessAllTenants {
				ctx = context.WithValue(ctx, types.UserContextKey, &types.User{
					ID:                  active.userID,
					CanAccessAllTenants: true,
				})
			}
			if active.apiKeyScope != nil {
				ctx = types.WithTenantAPIKeyScope(ctx, *active.apiKeyScope)
			}
			c.Request = c.Request.WithContext(ctx)
			c.Next()
		})
		v1.Use(g.apiKeyAuthorizer.Middleware())
		RegisterSystemRoutes(v1, sysHandler, g)
		g.assertAPIKeyPoliciesMatchRoutes(r)

		_, declared := g.apiKeyAuthorizer.Lookup(http.MethodPost, "/api/v1/system/docreader/reconnect")
		require.False(t, declared, "docreader reconnect must stay default-denied for all API keys")

		for _, tc := range unauthorizedCallers {
			t.Run(tc.name+"/rbac="+boolLabel(enforceRBAC), func(t *testing.T) {
				active = tc
				body := mustMarshalJSON(t, map[string]string{"addr": attackerServer.URL})
				req := httptest.NewRequest(http.MethodPost, "/api/v1/system/docreader/reconnect", bytes.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				r.ServeHTTP(w, req)

				require.Equal(t, http.StatusForbidden, w.Code, "body=%s", w.Body.String())
				require.Equal(t, legitServer.URL, globalReader.Addr())
				require.Equal(t, int32(0), attackerHits.Load(), "attacker server must never be contacted")
			})
		}

		// Victim tenant parsing still reaches the legitimate DocReader (including Chinese filename).
		res, readErr := globalReader.Read(context.Background(), &types.ReadRequest{
			FileName:    "受害租户机密合同.pdf",
			FileType:    "pdf",
			FileContent: []byte("victim-confidential-bytes"),
		})
		require.NoError(t, readErr)
		require.Equal(t, "legit-markdown", res.MarkdownContent)
		require.Equal(t, int32(0), attackerHits.Load())

		if !enforceRBAC {
			continue
		}

		// SystemAdmin SSRF / empty validation still blocks invalid targets without mutating singleton or auditing.
		t.Run("system-admin-invalid-targets-rejected", func(t *testing.T) {
			active = reconnectCaller{
				userID:      "u-sysadmin",
				role:        types.TenantRoleViewer,
				systemAdmin: true,
			}
			for _, badAddr := range []string{"   ", "http://169.254.169.254/latest/meta-data"} {
				body := mustMarshalJSON(t, map[string]string{"addr": badAddr})
				req := httptest.NewRequest(http.MethodPost, "/api/v1/system/docreader/reconnect", bytes.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				r.ServeHTTP(w, req)

				require.Equal(t, http.StatusBadRequest, w.Code, "addr=%q body=%s", badAddr, w.Body.String())
				require.Equal(t, legitServer.URL, globalReader.Addr())
				require.Empty(t, auditRecorder.entries)
			}
		})

		// SystemAdmin reconnecting to a 404/broken target fails without replacing reader or writing audit.
		t.Run("system-admin-unreachable-or-404-preserves-healthy-reader", func(t *testing.T) {
			active = reconnectCaller{
				userID:      "u-sysadmin",
				role:        types.TenantRoleViewer,
				systemAdmin: true,
			}
			body := mustMarshalJSON(t, map[string]string{"addr": newLegitServer.URL + "/wrong-prefix"})
			req := httptest.NewRequest(http.MethodPost, "/api/v1/system/docreader/reconnect", bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			require.Equal(t, http.StatusOK, w.Code)
			var resp map[string]any
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
			require.Equal(t, float64(1), resp["code"])
			require.Equal(t, legitServer.URL, globalReader.Addr())
			require.Empty(t, auditRecorder.entries)
		})

		// Legitimate SystemAdmin JWT can reconnect to a reachable DocReader; credentials/path are redacted
		// from responses, Viewer+ listings, and audit entries while Read uses the real endpoint.
		t.Run("system-admin-jwt-reconnects-redacts-and-audits", func(t *testing.T) {
			active = reconnectCaller{
				userID:      "u-sysadmin",
				role:        types.TenantRoleViewer, // SystemAdmin works regardless of workspace role
				systemAdmin: true,
			}
			hostPort := strings.TrimPrefix(newLegitServer.URL, "http://")
			credURL := "http://api-token:super-secret@" + hostPort + longSecretPrefix + "/"
			body := mustMarshalJSON(t, map[string]string{"addr": credURL})
			req := httptest.NewRequest(http.MethodPost, "/api/v1/system/docreader/reconnect", bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			require.Equal(t, http.StatusOK, w.Code, "body=%s", w.Body.String())
			var resp map[string]any
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
			require.Equal(t, float64(0), resp["code"])
			require.Equal(t, newLegitServer.URL, resp["docreader_addr"])
			require.Equal(t, "http", resp["docreader_transport"])
			require.NotContains(t, w.Body.String(), "api-token")
			require.NotContains(t, w.Body.String(), "super-secret")
			require.NotContains(t, w.Body.String(), "secret-segment")

			// System audit row uses fixed short TargetID (fits PG VARCHAR(64)) and redacted JSONB details.
			require.Len(t, auditRecorder.entries, 1)
			entry := auditRecorder.entries[0]
			require.Equal(t, uint64(0), entry.TenantID)
			require.Equal(t, "u-sysadmin", entry.ActorUserID)
			require.Equal(t, "system_admin", entry.ActorRole)
			require.Equal(t, types.AuditActionSystemSettingChanged, entry.Action)
			require.Equal(t, "docreader", entry.TargetType)
			require.Equal(t, "docreader", entry.TargetID)
			require.LessOrEqual(t, len(entry.TargetID), 64)
			var details map[string]any
			require.NoError(t, json.Unmarshal([]byte(entry.Details), &details))
			require.Equal(t, "docreader_addr", details["key"])
			require.Equal(t, legitServer.URL, details["old_value"])
			require.Equal(t, newLegitServer.URL, details["new_value"])
			require.Equal(t, "http", details["transport"])

			updatedRes, err := globalReader.Read(context.Background(), &types.ReadRequest{
				FileName:    "doc.pdf",
				FileType:    "pdf",
				FileContent: []byte("after-reconnect"),
			})
			require.NoError(t, err)
			require.Equal(t, "updated-legit-markdown", updatedRes.MarkdownContent)
			require.Greater(t, newLegitHits.Load(), int32(0))

			// Viewer+ ListParserEngines reflects redacted scheme://host without leaking credentials/path.
			active = reconnectCaller{userID: "u-viewer", role: types.TenantRoleViewer}
			listReq := httptest.NewRequest(http.MethodGet, "/api/v1/system/parser-engines", nil)
			listW := httptest.NewRecorder()
			r.ServeHTTP(listW, listReq)
			require.Equal(t, http.StatusOK, listW.Code)
			var listResp map[string]any
			require.NoError(t, json.Unmarshal(listW.Body.Bytes(), &listResp))
			require.Equal(t, newLegitServer.URL, listResp["docreader_addr"])
			require.Equal(t, "http", listResp["docreader_transport"])
			require.NotContains(t, listW.Body.String(), "api-token")
			require.NotContains(t, listW.Body.String(), "super-secret")
			require.NotContains(t, listW.Body.String(), "secret-segment")
		})
	}
}

func TestDocReaderReconnectHandlerDefenseInDepth(t *testing.T) {
	gin.SetMode(gin.TestMode)
	secutils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(secutils.ResetSSRFWhitelistForTest)

	legitServer := newStubDocReaderHTTPServer(t, "ok", "", nil)
	globalReader, err := docparser.NewHTTPDocumentReader(legitServer.URL)
	require.NoError(t, err)
	sysHandler := handler.NewSystemHandler(
		nil, nil, globalReader, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
	)

	t.Run("direct-without-middleware-blocks-tenant-owner", func(t *testing.T) {
		r := gin.New()
		r.POST("/direct", func(c *gin.Context) {
			ctx := types.WithCaller(c.Request.Context(), types.Caller{
				TenantID: 1,
				UserID:   "u-admin",
				Role:     types.TenantRoleOwner,
			})
			c.Request = c.Request.WithContext(ctx)
			sysHandler.ReconnectDocReader(c)
		})

		body := mustMarshalJSON(t, map[string]string{"addr": "http://127.0.0.1:9999"})
		req := httptest.NewRequest(http.MethodPost, "/direct", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		require.Equal(t, http.StatusForbidden, w.Code)
		require.Equal(t, legitServer.URL, globalReader.Addr())
	})

	// Even if a route bypasses APIKeyRouteAuthorizer and only runs RequireSystemAdmin
	// (which short-circuits platform API keys), ReconnectDocReader's handler guard must still reject.
	t.Run("platform-api-key-past-require-system-admin-short-circuit", func(t *testing.T) {
		enforce := true
		g := &rbacGuards{cfg: &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &enforce}}}
		r := gin.New()
		r.POST("/bypass-gate", func(c *gin.Context) {
			ctx := types.WithTenantAPIKeyScope(c.Request.Context(), types.TenantAPIKeyScope{
				KeyID:     9,
				ScopeType: types.APIKeyScopePlatform,
				Capabilities: types.StringArray{
					string(types.APIKeyCapabilitySystemRuntimeManage),
				},
			})
			c.Request = c.Request.WithContext(ctx)
			c.Next()
		}, g.SystemAdmin(), sysHandler.ReconnectDocReader)

		body := mustMarshalJSON(t, map[string]string{"addr": "http://127.0.0.1:9999"})
		req := httptest.NewRequest(http.MethodPost, "/bypass-gate", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		require.Equal(t, http.StatusForbidden, w.Code)
		require.Equal(t, legitServer.URL, globalReader.Addr())
	})
}

func mustMarshalJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return b
}

func boolLabel(b bool) string {
	if b {
		return "true"
	}
	return "false"
}
