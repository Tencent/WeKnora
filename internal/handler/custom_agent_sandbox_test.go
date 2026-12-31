package handler

import (
	"context"
	"encoding/json"
	stderrors "errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/application/service"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
)

// stubSandboxConfigLookup answers the existence check without a database.
type stubSandboxConfigLookup struct {
	entity *types.TenantSandboxConfigEntity
	err    error

	lookups []string
}

func (s *stubSandboxConfigLookup) Get(
	_ context.Context, _ uint64, id string,
) (*types.TenantSandboxConfigEntity, error) {
	s.lookups = append(s.lookups, id)
	return s.entity, s.err
}

func agentTenantContext() context.Context {
	return context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
}

// The field must round-trip through the agent's JSON config column, since that
// is where it is persisted (no dedicated column).
func TestAgentConfigCarriesSandboxConfigID(t *testing.T) {
	cfg := types.CustomAgentConfig{
		AgentMode:       "smart-reasoning",
		SandboxConfigID: "cfg-a",
	}

	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	require.Contains(t, string(raw), `"sandbox_config_id":"cfg-a"`)

	var back types.CustomAgentConfig
	require.NoError(t, json.Unmarshal(raw, &back))
	require.Equal(t, "cfg-a", back.SandboxConfigID)
}

// Empty must be omitted so existing agents keep an unchanged config payload.
func TestAgentConfigOmitsEmptySandboxConfigID(t *testing.T) {
	raw, err := json.Marshal(types.CustomAgentConfig{AgentMode: "quick-answer"})
	require.NoError(t, err)
	require.NotContains(t, string(raw), "sandbox_config_id")
}

// Saving a dangling reference must fail here with a readable message. Deferring
// it means the agent looks fine until its first skill execution, which then dies
// on an opaque resolver error mid-conversation.
func TestAgentSandboxConfigValidationRejectsUnknownID(t *testing.T) {
	lookup := &stubSandboxConfigLookup{}
	h := &CustomAgentHandler{sandboxConfigs: lookup}

	err := h.validateAgentSandboxConfig(agentTenantContext(),
		types.CustomAgentConfig{SandboxConfigID: "cfg-gone"})

	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, http.StatusBadRequest, appErr.HTTPCode)
	require.Equal(t, []string{"cfg-gone"}, lookup.lookups)
}

func TestAgentSandboxConfigValidationAcceptsExistingID(t *testing.T) {
	lookup := &stubSandboxConfigLookup{
		entity: &types.TenantSandboxConfigEntity{ID: "cfg-a", TenantID: 7},
	}
	h := &CustomAgentHandler{sandboxConfigs: lookup}

	require.NoError(t, h.validateAgentSandboxConfig(agentTenantContext(),
		types.CustomAgentConfig{SandboxConfigID: "cfg-a"}))
}

// Most agents run on the deployment default, so the common path must not pay for
// a lookup - and must never be rejected for leaving the field blank.
func TestAgentSandboxConfigValidationSkipsEmptyID(t *testing.T) {
	lookup := &stubSandboxConfigLookup{}
	h := &CustomAgentHandler{sandboxConfigs: lookup}

	require.NoError(t, h.validateAgentSandboxConfig(agentTenantContext(),
		types.CustomAgentConfig{SandboxConfigID: "   "}))
	require.Empty(t, lookup.lookups)
}

// A lookup failure is not the admin's fault; it must not read as "you picked a
// config that does not exist".
func TestAgentSandboxConfigValidationSurfacesLookupFailure(t *testing.T) {
	lookup := &stubSandboxConfigLookup{err: stderrors.New("database is on fire")}
	h := &CustomAgentHandler{sandboxConfigs: lookup}

	err := h.validateAgentSandboxConfig(agentTenantContext(),
		types.CustomAgentConfig{SandboxConfigID: "cfg-a"})

	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, http.StatusInternalServerError, appErr.HTTPCode)
}

// Partially-wired handlers appear in tests and in deployments without the
// config service; they must not reject every agent that selects a backend.
func TestAgentSandboxConfigValidationSkipsWhenServiceMissing(t *testing.T) {
	h := &CustomAgentHandler{}

	require.NoError(t, h.validateAgentSandboxConfig(agentTenantContext(),
		types.CustomAgentConfig{SandboxConfigID: "cfg-a"}))
}

func TestAgentSandboxBindingRequiresAdmin(t *testing.T) {
	const binding = `{"name":"Test","config":{"sandbox_config_id":"cfg-a","agent_mode":"smart-reasoning"}}`
	for _, tc := range []struct {
		name, method, path, before, body string
		role                             types.TenantRole
		want                             int
	}{
		{"create", "POST", "/agents", "", binding, types.TenantRoleContributor, 403},
		{"update", "PUT", "/agents/custom-1", "", binding, types.TenantRoleContributor, 403},
		{"change", "PUT", "/agents/custom-1", "cfg-b", binding, types.TenantRoleContributor, 403},
		{"preserve", "PUT", "/agents/custom-1", "cfg-a", binding, types.TenantRoleContributor, 200},
		{"copy", "POST", "/agents/custom-1/copy", "cfg-a", "", types.TenantRoleContributor, 403},
		{"ordinary", "POST", "/agents", "", `{"name":"Test"}`, types.TenantRoleContributor, 201},
		{"admin", "POST", "/agents", "", binding, types.TenantRoleAdmin, 201},
		{"owner", "POST", "/agents/custom-1/copy", "cfg-a", "", types.TenantRoleOwner, 201},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &agentAvatarRepository{agent: patchTestAgent()}
			repo.agent.Config.SandboxConfigID = tc.before
			lookup := &stubSandboxConfigLookup{entity: &types.TenantSandboxConfigEntity{ID: "cfg-a", TenantID: 1}}
			h := &CustomAgentHandler{
				service:        service.NewCustomAgentService(repo, nil, nil, nil, nil, nil, nil, nil),
				sandboxConfigs: lookup,
			}
			router := gin.New()
			router.Use(middleware.ErrorHandler())
			router.POST("/agents", h.CreateAgent)
			router.PUT("/agents/:id", h.UpdateAgent)
			router.POST("/agents/:id/copy", h.CopyAgent)
			ctx := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(1))
			ctx = context.WithValue(ctx, types.TenantRoleContextKey, tc.role)
			req := httptest.NewRequestWithContext(ctx, tc.method, tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			require.Equal(t, tc.want, w.Code, w.Body.String())
			if tc.want == http.StatusForbidden {
				require.Zero(t, repo.writes)
				require.Empty(t, lookup.lookups)
			} else {
				require.Equal(t, 1, repo.writes)
			}
		})
	}
}
