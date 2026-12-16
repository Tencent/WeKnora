package service

import (
	"context"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// recordingAuditService captures every audit row so tests can assert the
// best-effort management events (design §9.8) and the "same role PUT is not
// audited" idempotency rule (R8).
type recordingAuditService struct {
	entries []*types.AuditLog
}

func (r *recordingAuditService) Log(_ context.Context, entry *types.AuditLog) error {
	if entry == nil {
		return nil
	}
	copied := *entry
	r.entries = append(r.entries, &copied)
	return nil
}

func (r *recordingAuditService) LogDenied(
	context.Context, *gin.Context, uint64, string, string, types.TenantRole,
) error {
	return nil
}

func (r *recordingAuditService) List(
	context.Context, uint64, *interfaces.AuditLogQuery,
) ([]*types.AuditLog, error) {
	return nil, nil
}

func (r *recordingAuditService) Purge(context.Context, int) (int64, error) {
	return 0, nil
}

// actions returns the captured audit actions in write order.
func (r *recordingAuditService) actions() []types.AuditAction {
	out := make([]types.AuditAction, 0, len(r.entries))
	for _, entry := range r.entries {
		out = append(out, entry.Action)
	}
	return out
}

func contextWithCaller(tenantID uint64, userID string, role types.TenantRole) context.Context {
	return types.WithCaller(context.Background(), types.Caller{
		TenantID: tenantID, UserID: userID, Role: role,
	})
}

// serviceWithAudit rebuilds the fixture service with a recording audit sink.
func serviceWithAudit(f *kbMemberTestFixture, audit interfaces.AuditLogService) *KBMemberService {
	return NewKBMemberService(
		f.svc.repo, f.svc.kbRepo, f.svc.tenantMember, f.svc.userRepo, f.svc.probe, audit,
	)
}

// seedMemberRow inserts a kb_members row directly (bypassing the service) so
// authority tests do not depend on the add path under test.
func seedMemberRow(
	t *testing.T, db *gorm.DB, kbID, userID string, role types.OrgMemberRole,
) {
	t.Helper()
	require.NoError(t, apprepo.NewKBMemberRepository(db).Create(context.Background(), &types.KBMember{
		TenantID:    7,
		KBID:        kbID,
		SubjectType: types.KBMemberSubjectTypeUser,
		SubjectID:   userID,
		Role:        role,
	}))
}

func TestKBMemberCapabilityMatrix(t *testing.T) {
	f := newKBMemberTestFixture(t)
	kb, err := f.svc.loadKB(context.Background(), f.kbID)
	require.NoError(t, err)
	seedMemberRow(t, f.db, f.kbID, "kb-admin-member", types.OrgRoleAdmin)
	seedMemberRow(t, f.db, f.kbID, "kb-editor-member", types.OrgRoleEditor)

	cases := []struct {
		name        string
		caller      types.Caller
		wantManage  bool
		wantMyRole  types.OrgMemberRole
		wantGrantor types.OrgMemberRole
	}{
		{
			name:       "tenant admin",
			caller:     types.Caller{TenantID: 7, UserID: "admin", Role: types.TenantRoleAdmin},
			wantManage: true, wantMyRole: types.OrgRoleAdmin, wantGrantor: types.OrgRoleAdmin,
		},
		{
			name:       "tenant owner",
			caller:     types.Caller{TenantID: 7, UserID: "owner", Role: types.TenantRoleOwner},
			wantManage: true, wantMyRole: types.OrgRoleAdmin, wantGrantor: types.OrgRoleAdmin,
		},
		{
			name:       "creator contributor",
			caller:     types.Caller{TenantID: 7, UserID: f.creator, Role: types.TenantRoleContributor},
			wantManage: true, wantMyRole: types.OrgRoleAdmin, wantGrantor: types.OrgRoleAdmin,
		},
		{
			name:       "demoted viewer creator",
			caller:     types.Caller{TenantID: 7, UserID: f.creator, Role: types.TenantRoleViewer},
			wantManage: false, wantMyRole: "",
		},
		{
			name:       "stored kb admin contributor",
			caller:     types.Caller{TenantID: 7, UserID: "kb-admin-member", Role: types.TenantRoleContributor},
			wantManage: true, wantMyRole: types.OrgRoleAdmin, wantGrantor: types.OrgRoleAdmin,
		},
		{
			name:       "stored kb admin viewer",
			caller:     types.Caller{TenantID: 7, UserID: "kb-admin-member", Role: types.TenantRoleViewer},
			wantManage: false, wantMyRole: types.OrgRoleAdmin,
		},
		{
			name:       "stored kb editor contributor",
			caller:     types.Caller{TenantID: 7, UserID: "kb-editor-member", Role: types.TenantRoleContributor},
			wantManage: false, wantMyRole: types.OrgRoleEditor,
		},
		{
			name:       "plain contributor non member",
			caller:     types.Caller{TenantID: 7, UserID: "plain", Role: types.TenantRoleContributor},
			wantManage: false, wantMyRole: "",
		},
		{
			name:       "cross tenant admin",
			caller:     types.Caller{TenantID: 9, UserID: "foreign-admin", Role: types.TenantRoleAdmin},
			wantManage: false, wantMyRole: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := types.WithCaller(context.Background(), tc.caller)
			capability, err := f.svc.resolveMemberCapability(ctx, kb)
			require.NoError(t, err)
			require.Equal(t, tc.wantManage, capability.CanManage)
			require.Equal(t, tc.wantMyRole, capability.MyKBRole)
			if tc.wantManage {
				require.Equal(t, tc.wantGrantor, capability.GrantCap)
				_, err := f.svc.requireMemberManagement(ctx, kb)
				require.NoError(t, err)
			} else {
				_, err := f.svc.requireMemberManagement(ctx, kb)
				require.ErrorIs(t, err, ErrKBMemberNoAuthority)
			}
		})
	}
}

func TestKBMemberAddMemberRules(t *testing.T) {
	f := newKBMemberTestFixture(t)
	ctx := f.ctx
	f.seedWorkspaceUserWithRole(t, "subject-contributor", types.TenantRoleContributor)
	f.seedWorkspaceUserWithRole(t, "subject-viewer", types.TenantRoleViewer)
	f.seedWorkspaceUserWithRole(t, "subject-admin", types.TenantRoleAdmin)

	// R3: Contributor may hold at most editor.
	_, err := f.svc.AddMember(ctx, f.kbID, &types.AddKBMemberRequest{
		UserID: "subject-contributor", Role: types.OrgRoleAdmin,
	})
	require.ErrorIs(t, err, ErrKBMemberRoleExceedsTenantCap)
	_, err = f.svc.AddMember(ctx, f.kbID, &types.AddKBMemberRequest{
		UserID: "subject-contributor", Role: types.OrgRoleEditor,
	})
	require.NoError(t, err)

	// R3: Viewer may hold at most viewer.
	_, err = f.svc.AddMember(ctx, f.kbID, &types.AddKBMemberRequest{
		UserID: "subject-viewer", Role: types.OrgRoleEditor,
	})
	require.ErrorIs(t, err, ErrKBMemberRoleExceedsTenantCap)

	// R3: Admin may hold admin.
	_, err = f.svc.AddMember(ctx, f.kbID, &types.AddKBMemberRequest{
		UserID: "subject-admin", Role: types.OrgRoleAdmin,
	})
	require.NoError(t, err)

	// R6: suspended workspace membership is not an eligible subject.
	suspendedUser := "subject-suspended"
	require.NoError(t, f.db.Create(&types.User{
		ID: suspendedUser, Username: suspendedUser, Email: suspendedUser + "@example.com",
		PasswordHash: "x", IsActive: true,
	}).Error)
	require.NoError(t, f.db.Create(&types.TenantMember{
		UserID: suspendedUser, TenantID: 7, Role: types.TenantRoleContributor,
		Status: types.TenantMemberStatusSuspended,
	}).Error)
	_, err = f.svc.AddMember(ctx, f.kbID, &types.AddKBMemberRequest{
		UserID: suspendedUser, Role: types.OrgRoleViewer,
	})
	require.ErrorIs(t, err, ErrKBMemberNotInWorkspace)

	// R7: a second active POST is 409 member_exists.
	_, err = f.svc.AddMember(ctx, f.kbID, &types.AddKBMemberRequest{
		UserID: "subject-contributor", Role: types.OrgRoleViewer,
	})
	require.ErrorIs(t, err, apprepo.ErrKBMemberExists)

	// R4: the creator can never be added as a regular member.
	_, err = f.svc.AddMember(ctx, f.kbID, &types.AddKBMemberRequest{
		UserID: f.creator, Role: types.OrgRoleViewer,
	})
	require.ErrorIs(t, err, ErrKBMemberCreatorProtected)

	// Cross-tenant caller has no authority at all.
	foreignCtx := contextWithCaller(9, "foreign-admin", types.TenantRoleAdmin)
	_, err = f.svc.AddMember(foreignCtx, f.kbID, &types.AddKBMemberRequest{
		UserID: "subject-viewer", Role: types.OrgRoleViewer,
	})
	require.ErrorIs(t, err, ErrKBMemberNoAuthority)
}

func TestKBMemberKBAdminMemberManagementAndSelfRemoval(t *testing.T) {
	f := newKBMemberTestFixture(t)
	f.seedWorkspaceUserWithRole(t, "kb-admin-member", types.TenantRoleContributor)
	f.seedWorkspaceUserWithRole(t, "target", types.TenantRoleContributor)
	// The KB admin member grants/removes another member and then removes themself
	// (R5: self-management is allowed, creator/tenant Admin is the fallback).
	seedMemberRow(t, f.db, f.kbID, "kb-admin-member", types.OrgRoleAdmin)
	kbAdminCtx := contextWithCaller(7, "kb-admin-member", types.TenantRoleContributor)

	_, err := f.svc.AddMember(kbAdminCtx, f.kbID, &types.AddKBMemberRequest{
		UserID: "target", Role: types.OrgRoleEditor,
	})
	require.NoError(t, err)

	require.NoError(t, f.svc.RemoveMember(kbAdminCtx, f.kbID, "target"))
	require.NoError(t, f.svc.RemoveMember(kbAdminCtx, f.kbID, "kb-admin-member"))

	role, err := f.svc.MemberRole(context.Background(), f.kbID, "kb-admin-member")
	require.NoError(t, err)
	require.Empty(t, role)
}

func TestKBMemberUpdateSameRoleIsIdempotentWithoutAudit(t *testing.T) {
	f := newKBMemberTestFixture(t)
	audit := &recordingAuditService{}
	svc := serviceWithAudit(f, audit)
	f.seedWorkspaceUserWithRole(t, "member-1", types.TenantRoleAdmin)
	_, err := svc.AddMember(f.ctx, f.kbID, &types.AddKBMemberRequest{
		UserID: "member-1", Role: types.OrgRoleEditor,
	})
	require.NoError(t, err)
	require.Equal(t, []types.AuditAction{types.AuditActionKBMemberAdded}, audit.actions())

	_, err = svc.UpdateMemberRole(f.ctx, f.kbID, "member-1", &types.UpdateKBMemberRoleRequest{
		Role: types.OrgRoleEditor,
	})
	require.NoError(t, err)
	require.Len(t, audit.entries, 1, "same-role PUT must not audit (R8)")

	_, err = svc.UpdateMemberRole(f.ctx, f.kbID, "member-1", &types.UpdateKBMemberRoleRequest{
		Role: types.OrgRoleAdmin,
	})
	require.NoError(t, err)
	require.Equal(t,
		[]types.AuditAction{types.AuditActionKBMemberAdded, types.AuditActionKBMemberRoleChanged},
		audit.actions())

	require.NoError(t, svc.RemoveMember(f.ctx, f.kbID, "member-1"))
	require.Equal(t, []types.AuditAction{
		types.AuditActionKBMemberAdded,
		types.AuditActionKBMemberRoleChanged,
		types.AuditActionKBMemberRemoved,
	}, audit.actions())
}

func TestKBMemberListTenantVisibilityRegression(t *testing.T) {
	f := newKBMemberTestFixture(t)
	tenantKBID := f.createKB(t, 7, types.KBVisibilityTenant, "tenant-creator")
	ctx := contextWithCaller(7, "plain-viewer", types.TenantRoleViewer)

	page, err := f.svc.ListMembers(ctx, tenantKBID, types.KBMemberListQuery{Page: 1, PageSize: 20})
	require.NoError(t, err)
	require.Equal(t, int64(1), page.Total)
	require.Len(t, page.Members, 1)
	require.Equal(t, types.KBMemberViewSourceCreator, page.Members[0].Source)
	require.False(t, page.Caller.CanManageMembers)
	require.Empty(t, page.Caller.TenantRole, "non-managers never receive tenant_role")
	require.Empty(t, page.Members[0].TenantRole)

	acl, err := f.svc.LoadKBACL(context.Background(), tenantKBID)
	require.NoError(t, err)
	require.Equal(t, types.KBVisibilityTenant, acl.Visibility)

	// Cross-tenant readers (org-shared KB) must not see the member list.
	foreignCtx := contextWithCaller(9, "foreign-viewer", types.TenantRoleViewer)
	_, err = f.svc.ListMembers(foreignCtx, tenantKBID, types.KBMemberListQuery{Page: 1})
	require.ErrorIs(t, err, ErrKBMemberNoAuthority)
}

func TestKBVisibilitySwitchAuthority(t *testing.T) {
	f := newKBMemberTestFixture(t)
	// Creator switch requires tenant Contributor+ (design §6.1 row 9).
	creatorViewer := contextWithCaller(7, f.creator, types.TenantRoleViewer)
	_, _, err := f.svc.SetVisibility(creatorViewer, f.kbID, types.KBVisibilityTenant)
	require.ErrorIs(t, err, ErrKBMemberNoAuthority)

	plainContributor := contextWithCaller(7, "plain", types.TenantRoleContributor)
	_, _, err = f.svc.SetVisibility(plainContributor, f.kbID, types.KBVisibilityTenant)
	require.ErrorIs(t, err, ErrKBMemberNoAuthority)

	foreignAdmin := contextWithCaller(9, "foreign-admin", types.TenantRoleAdmin)
	_, _, err = f.svc.SetVisibility(foreignAdmin, f.kbID, types.KBVisibilityTenant)
	require.ErrorIs(t, err, ErrKBMemberNoAuthority)

	// Members → tenant is allowed for the creator and does not rebuild shares.
	kb, warnings, err := f.svc.SetVisibility(f.ctx, f.kbID, types.KBVisibilityTenant)
	require.NoError(t, err)
	require.Empty(t, warnings)
	require.Equal(t, types.KBVisibilityTenant, kb.Visibility)
	persisted, err := f.svc.loadKB(context.Background(), f.kbID)
	require.NoError(t, err)
	require.Equal(t, types.KBVisibilityTenant, persisted.Visibility)
	require.Equal(t, types.OrgRoleAdmin, kb.MyKBRole)

	// Switching to the same value is idempotent.
	audit := &recordingAuditService{}
	svc := serviceWithAudit(f, audit)
	kb, warnings, err = svc.SetVisibility(f.ctx, f.kbID, types.KBVisibilityTenant)
	require.NoError(t, err)
	require.Empty(t, warnings)
	require.Equal(t, types.KBVisibilityTenant, kb.Visibility)
	require.Empty(t, audit.entries, "same-value switch must not audit")
}

// seedSharingConflict seeds one sharing surface that references kbID and is
// expected to block the tenant→members switch.
func seedTenantKBWithCreator(t *testing.T, f *kbMemberTestFixture, creator string) string {
	t.Helper()
	return f.createKB(t, 7, types.KBVisibilityTenant, creator)
}

func seedOrganization(t *testing.T, db *gorm.DB, orgID string) {
	t.Helper()
	require.NoError(t, db.Create(&types.Organization{
		ID: orgID, Name: orgID, OwnerID: "owner-user", OwnerTenantID: 7,
	}).Error)
}

func TestKBMemberVisibilitySwitchProbes(t *testing.T) {
	t.Run("org share blocks switch", func(t *testing.T) {
		f := newKBMemberTestFixture(t)
		kbID := seedTenantKBWithCreator(t, f, f.creator)
		seedOrganization(t, f.db, "org-1")
		require.NoError(t, f.db.Create(&types.KnowledgeBaseShare{
			ID: "share-1", KnowledgeBaseID: kbID, OrganizationID: "org-1",
			SharedByUserID: "member-1", SourceTenantID: 7, Permission: types.OrgRoleViewer,
		}).Error)
		_, _, err := f.svc.SetVisibility(f.ctx, kbID, types.KBVisibilityMembers)
		var conflict *KBVisibilityConflictError
		require.ErrorAs(t, err, &conflict)
		require.Equal(t, []string{"kb_shared_to_org"}, conflict.Reasons)
		require.Equal(t, 1, conflict.Refs.OrgShares)
	})

	t.Run("shared agent selected blocks switch", func(t *testing.T) {
		f := newKBMemberTestFixture(t)
		kbID := seedTenantKBWithCreator(t, f, f.creator)
		seedOrganization(t, f.db, "org-1")
		seedAgent(t, f.db, "agent-1", "selected", []string{kbID})
		require.NoError(t, f.db.Create(&types.AgentShare{
			ID: "as-1", AgentID: "agent-1", OrganizationID: "org-1", SourceTenantID: 7,
		}).Error)
		_, _, err := f.svc.SetVisibility(f.ctx, kbID, types.KBVisibilityMembers)
		var conflict *KBVisibilityConflictError
		require.ErrorAs(t, err, &conflict)
		require.Equal(t, []string{"shared_agent_conflict"}, conflict.Reasons)
		require.Equal(t, []string{"agent-1"}, conflict.Refs.SharedAgents)
	})

	t.Run("embed channel blocks switch", func(t *testing.T) {
		f := newKBMemberTestFixture(t)
		kbID := seedTenantKBWithCreator(t, f, f.creator)
		seedAgent(t, f.db, "agent-1", "selected", []string{kbID})
		require.NoError(t, f.db.Create(&types.EmbedChannel{
			ID: "embed-1", TenantID: 7, AgentID: "agent-1", Enabled: true,
			AllowedOrigins: types.JSON("[]"),
		}).Error)
		_, _, err := f.svc.SetVisibility(f.ctx, kbID, types.KBVisibilityMembers)
		var conflict *KBVisibilityConflictError
		require.ErrorAs(t, err, &conflict)
		require.Equal(t, []string{"embed_channel_conflict"}, conflict.Reasons)
		require.Equal(t, []string{"embed-1"}, conflict.Refs.EmbedChannels)
	})

	t.Run("im channel kb binding blocks switch", func(t *testing.T) {
		f := newKBMemberTestFixture(t)
		kbID := seedTenantKBWithCreator(t, f, f.creator)
		require.NoError(t, f.db.Exec(
			`INSERT INTO im_channels (id, tenant_id, agent_id, knowledge_base_id, enabled) VALUES (?, 7, 'agent-im', ?, true)`, //nolint:lll
			"im-1", kbID,
		).Error)
		_, _, err := f.svc.SetVisibility(f.ctx, kbID, types.KBVisibilityMembers)
		var conflict *KBVisibilityConflictError
		require.ErrorAs(t, err, &conflict)
		require.Equal(t, []string{"im_channel_conflict"}, conflict.Reasons)
		require.Equal(t, []string{"im-1"}, conflict.Refs.IMChannels)
	})

	t.Run("all scope shared agent is a warning not a conflict", func(t *testing.T) {
		f := newKBMemberTestFixture(t)
		kbID := seedTenantKBWithCreator(t, f, f.creator)
		seedOrganization(t, f.db, "org-1")
		seedAgent(t, f.db, "agent-all", "all", nil)
		require.NoError(t, f.db.Create(&types.AgentShare{
			ID: "as-all", AgentID: "agent-all", OrganizationID: "org-1", SourceTenantID: 7,
		}).Error)

		kb, warnings, err := f.svc.SetVisibility(f.ctx, kbID, types.KBVisibilityMembers)
		require.NoError(t, err)
		require.Equal(t, types.KBVisibilityMembers, kb.Visibility)
		require.Len(t, warnings, 1)
		require.Equal(t, types.KBVisibilityWarningSharedAgentAllScope, warnings[0].Reason)
		require.Equal(t, "agent-all", warnings[0].AgentID)
	})

	t.Run("automation conflicts cannot fire with the current schema", func(t *testing.T) {
		f := newKBMemberTestFixture(t)
		kbID := seedTenantKBWithCreator(t, f, f.creator)
		refs, err := f.svc.CheckSharedSurfaceReferences(context.Background(), &types.KnowledgeBase{
			ID: kbID, TenantID: 7, Visibility: types.KBVisibilityTenant,
		})
		require.NoError(t, err)
		require.Empty(t, refs.Automations)
	})
}

func seedAgent(t *testing.T, db *gorm.DB, agentID, mode string, kbIDs []string) {
	t.Helper()
	require.NoError(t, db.Create(&types.CustomAgent{
		ID: agentID, TenantID: 7, Name: agentID,
		Config: types.CustomAgentConfig{
			KBSelectionMode: mode,
			KnowledgeBases:  kbIDs,
		},
	}).Error)
}

func TestKBMemberVisibilitySwitchAuditAndBackfill(t *testing.T) {
	t.Run("switch audits and backfills empty creator", func(t *testing.T) {
		f := newKBMemberTestFixture(t)
		kbID := f.createKB(t, 7, types.KBVisibilityTenant, "")
		audit := &recordingAuditService{}
		svc := serviceWithAudit(f, audit)

		kb, warnings, err := svc.SetVisibility(f.ctx, kbID, types.KBVisibilityMembers)
		require.NoError(t, err)
		require.Empty(t, warnings)
		require.Equal(t, types.KBVisibilityMembers, kb.Visibility)
		require.Equal(t, "workspace-admin", kb.CreatorID, "creator is backfilled from the caller")
		require.Equal(t, []types.AuditAction{types.AuditActionKBVisibilityChanged}, audit.actions())

		persisted, err := svc.loadKB(context.Background(), kbID)
		require.NoError(t, err)
		require.Equal(t, types.KBVisibilityMembers, persisted.Visibility)
		require.Equal(t, "workspace-admin", persisted.CreatorID)
	})

	t.Run("blocked switch writes the denied audit row", func(t *testing.T) {
		f := newKBMemberTestFixture(t)
		kbID := seedTenantKBWithCreator(t, f, f.creator)
		seedOrganization(t, f.db, "org-1")
		require.NoError(t, f.db.Create(&types.KnowledgeBaseShare{
			ID: "share-1", KnowledgeBaseID: kbID, OrganizationID: "org-1",
			SharedByUserID: "member-1", SourceTenantID: 7, Permission: types.OrgRoleViewer,
		}).Error)
		audit := &recordingAuditService{}
		svc := serviceWithAudit(f, audit)
		_, _, err := svc.SetVisibility(f.ctx, kbID, types.KBVisibilityMembers)
		require.Error(t, err)
		require.Equal(t, []types.AuditAction{types.AuditActionKBVisibilitySwitchBlocked}, audit.actions())
		require.Equal(t, types.AuditOutcomeDenied, audit.entries[0].Outcome)
	})
}

func TestKBMemberVisibilityProbeFailureFailsClosed(t *testing.T) {
	f := newKBMemberTestFixture(t)
	kbID := seedTenantKBWithCreator(t, f, f.creator)
	broken := *f.svc
	broken.probe = nil
	_, _, err := broken.SetVisibility(f.ctx, kbID, types.KBVisibilityMembers)
	require.ErrorIs(t, err, ErrKBVisibilityProbeFailed)
}

func TestKBMemberInvalidVisibilityRejected(t *testing.T) {
	f := newKBMemberTestFixture(t)
	_, _, err := f.svc.SetVisibility(f.ctx, f.kbID, types.KBVisibility("public"))
	require.ErrorIs(t, err, ErrKBMemberInvalidVisibility)
}

func TestKBMemberAddUnknownKB(t *testing.T) {
	f := newKBMemberTestFixture(t)
	f.seedWorkspaceUser(t, "member-1")
	_, err := f.svc.AddMember(f.ctx, "missing-kb", &types.AddKBMemberRequest{
		UserID: "member-1", Role: types.OrgRoleViewer,
	})
	require.ErrorIs(t, err, apprepo.ErrKnowledgeBaseNotFound)
}
