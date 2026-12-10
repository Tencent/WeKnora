package handler

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type reconnectReader struct {
	interfaces.DocumentReader
	calls int
}

func (r *reconnectReader) Reconnect(string) error { r.calls++; return nil }
func (r *reconnectReader) IsConnected() bool      { return false }

type reconnectAudit struct {
	interfaces.AuditLogService
	entries []*types.AuditLog
}

func (a *reconnectAudit) Log(_ context.Context, e *types.AuditLog) error {
	a.entries = append(a.entries, e)
	return nil
}

func TestDocReaderReconnectHandlerAuthorizationAndAudit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("SSRF_WHITELIST", "8.8.8.8")
	utils.ResetSSRFWhitelistForTest()
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	for _, tc := range []struct {
		name        string
		admin, key  bool
		addr        string
		want, calls int
	}{
		{"ordinary", false, false, "https://8.8.8.8", 403, 0},
		{"key-even-with-admin-flag", true, true, "https://8.8.8.8", 403, 0},
		{"ssrf", true, false, "http://169.254.169.254/latest/meta-data", 400, 0},
		{"system-admin", true, false, "https://8.8.8.8", 200, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &reconnectReader{}
			a := &reconnectAudit{}
			h := &SystemHandler{documentReader: r, auditSvc: a}
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			ctx := context.WithValue(context.Background(), types.SystemAdminContextKey, tc.admin)
			if tc.key {
				ctx = types.WithTenantAPIKeyScope(ctx, types.TenantAPIKeyScope{ScopeType: types.APIKeyScopePlatform})
			}
			c.Request = httptest.NewRequest("POST", "/", strings.NewReader(`{"addr":"`+tc.addr+`"}`)).WithContext(ctx)
			h.ReconnectDocReader(c)
			require.Equal(t, tc.want, w.Code)
			require.Equal(t, tc.calls, r.calls)
			require.Len(t, a.entries, tc.calls)
			if tc.calls > 0 {
				require.Zero(t, a.entries[0].TenantID)
				require.Equal(t, types.AuditActionSystemSettingChanged, a.entries[0].Action)
				require.Equal(t, "docreader", a.entries[0].TargetType)
				require.Empty(t, a.entries[0].Details)
			}
		})
	}
}
