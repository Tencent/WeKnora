package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// writableShareLookup mimics CheckTenantKBPermission: editor shares are capped
// at viewer for a tenant Viewer caller.
type writableShareLookup map[string]types.OrgMemberRole

func (l writableShareLookup) CheckTenantKBPermission(
	_ context.Context, kbID string, _ uint64, role types.TenantRole,
) (types.OrgMemberRole, bool, error) {
	permission, ok := l[kbID]
	if ok && role == types.TenantRoleViewer {
		permission = types.OrgRoleViewer
	}
	return permission, ok, nil
}

type testWikiShares struct {
	interfaces.KBShareService
	writableShareLookup
}

func (s *testWikiShares) CheckTenantKBPermission(
	ctx context.Context, id string, tenant uint64, role types.TenantRole,
) (types.OrgMemberRole, bool, error) {
	return s.writableShareLookup.CheckTenantKBPermission(ctx, id, tenant, role)
}

func TestKBWritableIDs(t *testing.T) {
	targets := types.SearchTargets{
		{KnowledgeBaseID: "own", TenantID: 42},
		{KnowledgeBaseID: "shared-editor", TenantID: 7},
		{KnowledgeBaseID: "shared-viewer", TenantID: 7},
		{KnowledgeBaseID: "agent-scope", TenantID: 7},
	}
	shares := writableShareLookup{"shared-editor": types.OrgRoleEditor, "shared-viewer": types.OrgRoleViewer}
	svc := &sessionService{
		cfg: &config.Config{},
		knowledgeBaseService: &tagTargetKnowledgeBaseService{kbs: map[string]*types.KnowledgeBase{
			"own":   {ID: "own", TenantID: 42, CreatorID: "u"},
			"other": {ID: "other", TenantID: 42, CreatorID: "someone-else"},
		}},
		kbShareService: &testWikiShares{writableShareLookup: shares},
	}
	caller := func(role types.TenantRole, userID string) context.Context {
		return types.WithCaller(context.Background(), types.Caller{TenantID: 42, UserID: userID, Role: role})
	}
	apiKey := func(scope types.TenantAPIKeyScope) context.Context {
		return types.WithTenantAPIKeyScope(caller(types.TenantRoleViewer, "system-42"), scope)
	}

	require.Equal(t, []string{"own", "shared-editor"},
		svc.kbWritableIDs(caller(types.TenantRoleContributor, "u"), targets))
	require.Empty(t, svc.kbWritableIDs(caller(types.TenantRoleContributor, ""), targets),
		"callers without a user do not expand through org shares")

	other := types.SearchTargets{{KnowledgeBaseID: "other", TenantID: 42}}
	require.Empty(t, svc.kbWritableIDs(caller(types.TenantRoleContributor, "u"), other))
	require.Equal(t, []string{"other"}, svc.kbWritableIDs(caller(types.TenantRoleAdmin, "u"), other))
	// A tenant Viewer (also the IM / embed / MCP endpoint principals) is
	// read-only, like on the HTTP write routes; with RBAC enforcement off the
	// role check only logs, but a share never grants a Viewer more than read.
	require.Empty(t, svc.kbWritableIDs(caller(types.TenantRoleViewer, "u"), targets))
	svc.cfg = nil
	require.Equal(t, []string{"own"}, svc.kbWritableIDs(caller(types.TenantRoleViewer, "u"), targets))
	svc.cfg = &config.Config{}

	// Scoped API keys write only with the ingest capability.
	chatOnly := types.TenantAPIKeyScope{Capabilities: types.StringArray{string(types.APIKeyCapabilityChat)}}
	require.Empty(t, svc.kbWritableIDs(apiKey(chatOnly), targets))
	ingest := types.TenantAPIKeyScope{Capabilities: types.StringArray{string(types.APIKeyCapabilityIngest)}}
	require.Equal(t, []string{"own"}, svc.kbWritableIDs(apiKey(ingest), targets))
}

type wikiActorRepository struct {
	interfaces.UserRepository
	active bool
}

func (r *wikiActorRepository) GetUserByID(_ context.Context, id string) (*types.User, error) {
	return &types.User{ID: id, IsActive: r.active}, nil
}

type wikiMutation struct {
	types.Tool
	writes int
}

func (m *wikiMutation) Execute(context.Context, json.RawMessage) (*types.ToolResult, error) {
	m.writes++
	return &types.ToolResult{Success: true}, nil
}

func (m *wikiMutation) ApprovalGrant(context.Context, json.RawMessage) (string, string) {
	return "write", "kb"
}

func TestAgentWikiWriteRechecksActorAndCeiling(t *testing.T) {
	ctx := types.WithCaller(t.Context(), types.Caller{TenantID: 7, UserID: "actor", Role: types.TenantRoleAdmin})
	users := &wikiActorRepository{active: true}
	tenants := &collaborationTenants{level: types.AssistantAccessAutoWrite}
	svc := &agentService{tenantService: tenants, userRepo: users}
	cfg := &types.AgentConfig{OperationsAgentID: "assistant", AssistantAccess: types.AssistantAccessAutoWrite}
	mutation := &wikiMutation{}
	tool := svc.guardWikiWrite(ctx, cfg, mutation)
	check := func(allowed bool) {
		t.Helper()
		result, err := tool.Execute(ctx, nil)
		require.NoError(t, err)
		require.Equal(t, allowed, result.Success)
	}
	check(true)
	tenants.level = types.AssistantAccessReadOnly
	check(false)
	tenants.level = types.AssistantAccessConfirm
	check(false)
	tenants.level = types.AssistantAccessAutoWrite
	users.active = false
	check(false)
	require.Equal(t, 1, mutation.writes)
	// The workspace assistant ceiling does not govern custom agents.
	cfg.OperationsAgentID = ""
	tenants.level = types.AssistantAccessReadOnly
	tool = svc.guardWikiWrite(ctx, cfg, mutation)
	check(false)
	users.active = true
	check(true)
	grant, scope := tool.(*agentWikiWriteTool).ApprovalGrant(ctx, nil)
	require.Equal(t, "write", grant)
	require.Equal(t, "kb", scope)
	require.Equal(t, 2, mutation.writes)
}
