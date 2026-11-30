package handler

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/service"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type preferenceLocalAgents struct {
	interfaces.CustomAgentService
	exists bool
}

func (s preferenceLocalAgents) GetAgentByID(_ context.Context, id string) (*types.CustomAgent, error) {
	if !s.exists {
		return nil, service.ErrAgentNotFound
	}
	return &types.CustomAgent{ID: id, TenantID: 7}, nil
}

type preferenceSharedAgents struct {
	interfaces.AgentShareService
	writes []uint64
}

func (s *preferenceSharedAgents) GetSharedAgentForTenant(
	_ context.Context,
	tenant uint64,
	_ types.TenantRole,
	id string,
	sources ...uint64,
) (*types.CustomAgent, error) {
	source := sources[0]
	if source == 0 {
		source = 42
	}
	if tenant != 7 || id != "same" || (source != 42 && source != 43) {
		return nil, service.ErrAgentSharePermission
	}
	return &types.CustomAgent{ID: id, TenantID: source}, nil
}

func (s *preferenceSharedAgents) SetSharedAgentDisabledByMe(
	_ context.Context,
	_ uint64,
	_ string,
	source uint64,
	_ bool,
) error {
	s.writes = append(s.writes, source)
	return nil
}

func TestAgentPreferenceChecksSourceBeforeWriting(t *testing.T) {
	for _, tc := range []struct {
		name   string
		local  bool
		source string
		want   uint64
	}{
		{"selected share shadows neither local nor first share", true, `,"source_tenant_id":43`, 43},
		{"explicit local", true, `,"source_tenant_id":7`, 7},
		{"unshared source", true, `,"source_tenant_id":99`, 0},
		{"missing local cannot fall back to share", false, `,"source_tenant_id":7`, 0},
		{"legacy local", true, "", 7},
		{"legacy shared", false, "", 42},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shares := &preferenceSharedAgents{}
			h := &OrganizationHandler{
				agentShareService:  shares,
				customAgentService: preferenceLocalAgents{exists: tc.local},
			}
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Set(types.TenantIDContextKey.String(), uint64(7))
			body := fmt.Sprintf(`{"agent_id":"same","disabled":true%s}`, tc.source)
			c.Request = httptest.NewRequest(http.MethodPost, "/shared-agents/disabled", strings.NewReader(body))
			h.SetSharedAgentDisabledByMe(c)
			if tc.want == 0 {
				require.Len(t, c.Errors, 1)
				var appErr *apperrors.AppError
				require.ErrorAs(t, c.Errors.Last().Err, &appErr)
				require.Equal(t, http.StatusForbidden, appErr.HTTPCode)
				require.Empty(t, shares.writes)
				return
			}
			require.Empty(t, c.Errors)
			require.Equal(t, http.StatusOK, w.Code)
			require.Equal(t, []uint64{tc.want}, shares.writes)
		})
	}
}
