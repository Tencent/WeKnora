package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// kbWritableMemberLookup is the KBMemberLookup stub for the state-aware
// kbWritableIDs tests.
type kbWritableMemberLookup struct {
	acls    map[string]*types.KBAccessRecord
	roles   map[string]types.OrgMemberRole // "kbID|userID" -> stored KB role
	aclErr  error
	roleErr error
}

func (l *kbWritableMemberLookup) LoadKBACL(
	_ context.Context, kbID string,
) (*types.KBAccessRecord, error) {
	if l.aclErr != nil {
		return nil, l.aclErr
	}
	if acl, ok := l.acls[kbID]; ok {
		return acl, nil
	}
	return nil, errors.New("kb acl not found")
}

func (l *kbWritableMemberLookup) MemberRole(
	_ context.Context, kbID, userID string,
) (types.OrgMemberRole, error) {
	if l.roleErr != nil {
		return "", l.roleErr
	}
	return l.roles[kbID+"|"+userID], nil
}

func (l *kbWritableMemberLookup) MemberKBIDs(
	context.Context, uint64, string,
) ([]string, error) {
	return nil, nil
}

func kbWritableTargets() types.SearchTargets {
	return types.SearchTargets{
		{KnowledgeBaseID: "tenant", TenantID: 42},
		{KnowledgeBaseID: "members", TenantID: 42},
		{KnowledgeBaseID: "shared", TenantID: 7},
	}
}

func kbWritableACLs() map[string]*types.KBAccessRecord {
	return map[string]*types.KBAccessRecord{
		"tenant":  {ID: "tenant", TenantID: 42, CreatorID: "other", Visibility: types.KBVisibilityTenant},
		"members": {ID: "members", TenantID: 42, CreatorID: "creator", Visibility: types.KBVisibilityMembers},
	}
}

func kbWritableCaller(userID string, role types.TenantRole) context.Context {
	return types.WithCaller(context.Background(), types.Caller{
		TenantID: 42, UserID: userID, Role: role,
	})
}

// TestKBWritableIDsMembersOnly locks the state-aware kbWritableIDs decision
// (design §2.2 / review P0-2): a tenant-visibility target keeps the pre-ACL
// "same workspace, Contributor+" rule, while a members-only target needs an
// explicit content-write claim. The returned WritableKBIDs gate the agent's KB
// write tools (wiki pages, assistant writes), so these assertions cover the
// agent tool surface too.
func TestKBWritableIDsMembersOnly(t *testing.T) {
	shares := writableShareLookup{"shared": types.OrgRoleEditor}
	role := func(kbRole types.OrgMemberRole, userID string) map[string]types.OrgMemberRole {
		return map[string]types.OrgMemberRole{"members|" + userID: kbRole}
	}

	for _, tc := range []struct {
		name    string
		members *kbWritableMemberLookup
		ctx     context.Context
		enforce bool
		want    []string
	}{
		{
			name:    "tenant_contributor_keeps_legacy_rule",
			members: &kbWritableMemberLookup{acls: kbWritableACLs()},
			ctx:     kbWritableCaller("u", types.TenantRoleContributor), enforce: true,
			want: []string{"tenant", "shared"},
		},
		{
			name: "members_editor_member_contributor",
			members: &kbWritableMemberLookup{
				acls: kbWritableACLs(), roles: role(types.OrgRoleEditor, "u"),
			},
			ctx: kbWritableCaller("u", types.TenantRoleContributor), enforce: true,
			want: []string{"tenant", "members", "shared"},
		},
		{
			name: "members_kb_admin_member_contributor",
			members: &kbWritableMemberLookup{
				acls: kbWritableACLs(), roles: role(types.OrgRoleAdmin, "u"),
			},
			ctx: kbWritableCaller("u", types.TenantRoleContributor), enforce: true,
			want: []string{"tenant", "members", "shared"},
		},
		{
			name: "members_creator_contributor",
			members: &kbWritableMemberLookup{
				acls: kbWritableACLs(),
			},
			ctx: kbWritableCaller("creator", types.TenantRoleContributor), enforce: true,
			want: []string{"tenant", "members", "shared"},
		},
		{
			name: "members_viewer_member_contributor",
			members: &kbWritableMemberLookup{
				acls: kbWritableACLs(), roles: role(types.OrgRoleViewer, "u"),
			},
			ctx: kbWritableCaller("u", types.TenantRoleContributor), enforce: true,
			want: []string{"tenant", "shared"},
		},
		{
			name:    "members_nonmember_contributor",
			members: &kbWritableMemberLookup{acls: kbWritableACLs()},
			ctx:     kbWritableCaller("u", types.TenantRoleContributor), enforce: true,
			want: []string{"tenant", "shared"},
		},
		{
			name:    "members_workspace_admin_nonmember",
			members: &kbWritableMemberLookup{acls: kbWritableACLs()},
			ctx:     kbWritableCaller("admin", types.TenantRoleAdmin), enforce: true,
			want: []string{"tenant", "members", "shared"},
		},
		{
			// The rollout switch only relaxes tenant-visibility role checks; a
			// members-only KB stays restricted and never widens for a Viewer.
			name: "members_rollout_off_editor_member_viewer",
			members: &kbWritableMemberLookup{
				acls: kbWritableACLs(), roles: role(types.OrgRoleEditor, "u"),
			},
			// A workspace Viewer never gains a cross-tenant share either (it is
			// capped to viewer), so only the same-workspace tenant KB stays.
			ctx: kbWritableCaller("u", types.TenantRoleViewer), enforce: false,
			want: []string{"tenant"},
		},
		{
			name: "members_rollout_off_editor_member_contributor",
			members: &kbWritableMemberLookup{
				acls: kbWritableACLs(), roles: role(types.OrgRoleEditor, "u"),
			},
			ctx: kbWritableCaller("u", types.TenantRoleContributor), enforce: false,
			want: []string{"tenant", "members", "shared"},
		},
		{
			// CreatorRoleFloor still applies on a members-only KB: a demoted
			// creator cannot write, even with the rollout switch off.
			name: "members_rollout_off_demoted_creator",
			members: &kbWritableMemberLookup{
				acls: kbWritableACLs(),
			},
			ctx: kbWritableCaller("creator", types.TenantRoleViewer), enforce: false,
			// A workspace Viewer never gains a cross-tenant share either (it is
			// capped to viewer), so only the same-workspace tenant KB stays.
			want: []string{"tenant"},
		},
		{
			// An ACL lookup failure is a denial: never fail open as writable.
			name: "members_acl_error_fails_closed",
			members: &kbWritableMemberLookup{
				aclErr: errors.New("db down"),
			},
			ctx: kbWritableCaller("u", types.TenantRoleContributor), enforce: true,
			want: []string{"shared"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want,
				kbWritableIDs(tc.ctx, shares, tc.members, kbWritableTargets(), tc.enforce))
		})
	}
}

// TestKBWritableIDsMembersOnlyAPIKey locks the machine rule (§5.3): a full-access
// key or an explicit allow-list is an explicit grant, an empty-allow-list scoped
// key never reaches a members-only KB.
func TestKBWritableIDsMembersOnlyAPIKey(t *testing.T) {
	targets := types.SearchTargets{
		{KnowledgeBaseID: "tenant", TenantID: 42},
		{KnowledgeBaseID: "members", TenantID: 42},
		{KnowledgeBaseID: "members-outside-allowlist", TenantID: 42},
	}
	acls := map[string]*types.KBAccessRecord{
		"tenant":                    {ID: "tenant", TenantID: 42, Visibility: types.KBVisibilityTenant},
		"members":                   {ID: "members", TenantID: 42, Visibility: types.KBVisibilityMembers},
		"members-outside-allowlist": {ID: "members-outside-allowlist", TenantID: 42, Visibility: types.KBVisibilityMembers}, //nolint:lll
	}
	members := &kbWritableMemberLookup{acls: acls}
	ingest := types.StringArray{string(types.APIKeyCapabilityIngest)}
	apiKeyCtx := func(scope types.TenantAPIKeyScope) context.Context {
		ctx := kbWritableCaller("system-42", types.TenantRoleViewer)
		return types.WithTenantAPIKeyScope(ctx, scope)
	}

	require.Equal(t,
		[]string{"tenant", "members", "members-outside-allowlist"},
		kbWritableIDs(apiKeyCtx(types.TenantAPIKeyScope{FullAccess: true}), nil, members, targets, true),
		"a full-access key writes every same-workspace KB")

	require.Equal(t,
		[]string{"tenant", "members"},
		kbWritableIDs(apiKeyCtx(types.TenantAPIKeyScope{
			Capabilities:     ingest,
			KnowledgeBaseIDs: types.StringArray{"tenant", "members"},
		}), nil, members, targets, true),
		"an allow-listed ingest key writes only the members-only KBs it names")

	require.Equal(t,
		[]string{"tenant"},
		kbWritableIDs(apiKeyCtx(types.TenantAPIKeyScope{Capabilities: ingest}), nil, members, targets, true),
		"an empty-allow-list scoped key cannot reach a members-only KB")
}

// TestKBWritableIDsMembersOnlyLookupLegacy keeps the pre-ACL fallback intact: an
// unwired KBMemberLookup (unit tests / legacy callers) resolves every row as
// tenant-visible, so the old behaviour is preserved.
func TestKBWritableIDsMembersOnlyLookupLegacy(t *testing.T) {
	require.Equal(t,
		[]string{"tenant", "members"},
		kbWritableIDs(kbWritableCaller("u", types.TenantRoleContributor), nil, nil,
			types.SearchTargets{
				{KnowledgeBaseID: "tenant", TenantID: 42},
				{KnowledgeBaseID: "members", TenantID: 42},
			}, true),
		"a nil lookup predates members-only KBs and keeps same-tenant writability")
}

// TestAgentWikiWriteToolsFollowMembersOnlyWritableIDs ties the state-aware
// kbWritableIDs decision to the agent tool surface: the wiki write tools are
// registered only when the turn's WritableKBIDs contains the wiki KB, so a KB
// viewer member of a members-only KB gets read-only wiki tools while a KB editor
// member gets the write tools (design §2.2 "agent wiki/assistant 写工具目标同语义").
func TestAgentWikiWriteToolsFollowMembersOnlyWritableIDs(t *testing.T) {
	kb := &types.KnowledgeBase{
		ID: "kb", TenantID: 42, CreatorID: "owner",
		Visibility: types.KBVisibilityMembers, ACLLoaded: true,
	}
	kb.IndexingStrategy.WikiEnabled = true
	members := &kbWritableMemberLookup{
		acls: map[string]*types.KBAccessRecord{
			"kb": {ID: "kb", TenantID: 42, CreatorID: "owner", Visibility: types.KBVisibilityMembers},
		},
		roles: map[string]types.OrgMemberRole{"kb|u": types.OrgRoleViewer, "kb|editor": types.OrgRoleEditor},
	}
	targets := types.SearchTargets{{
		Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb", TenantID: 42,
	}}
	wikiTools := []string{
		tools.ToolWikiWritePage, tools.ToolWikiReplaceText, tools.ToolWikiRenamePage,
		tools.ToolWikiDeletePage, tools.ToolWikiFlagIssue, tools.ToolWikiUpdateIssue,
	}
	allowed := append([]string{tools.ToolWikiReadPage, tools.ToolWikiReadIssue}, wikiTools...)
	surface := func(ctx context.Context) []string {
		cfg := toolSurfaceConfig(allowed...)
		cfg.KnowledgeBases = []string{"kb"}
		cfg.SearchTargets = targets
		cfg.WritableKBIDs = kbWritableIDs(ctx, nil, members, targets, true)
		registry := tools.NewToolRegistry()
		require.NoError(t, newToolSurfaceService(kb).registerTools(t.Context(), registry, cfg, nil, nil, "s", nil))
		return registry.ListTools()
	}

	viewerNames := surface(kbWritableCaller("u", types.TenantRoleContributor))
	require.Contains(t, viewerNames, tools.ToolWikiReadPage)
	for _, name := range wikiTools {
		require.NotContains(t, viewerNames, name,
			"a KB viewer member must not get wiki write tools")
	}

	editorNames := surface(kbWritableCaller("editor", types.TenantRoleContributor))
	for _, name := range wikiTools {
		require.Contains(t, editorNames, name,
			"a KB editor member must get wiki write tools")
	}
}
