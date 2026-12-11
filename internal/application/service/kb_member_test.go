package service

import (
	"context"
	"testing"

	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type kbMemberTestFixture struct {
	db      *gorm.DB
	svc     *KBMemberService
	kbRepo  interfaces.KnowledgeBaseRepository
	creator string
	kbID    string
	// ctx is an authenticated workspace Owner/Admin of tenant 7. Member
	// management requires a real caller identity (design R1), so tests that
	// exercise Add/Update/Remove use this context; lookup-only tests keep using
	// context.Background.
	ctx context.Context
}

func newKBMemberTestFixture(t *testing.T) *kbMemberTestFixture {
	t.Helper()
	// Foreign keys are irrelevant for these unit tests and SQLite would reject
	// some cross-dialect association DDL, so skip constraint generation.
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		DisableForeignKeyConstraintWhenMigrating: true,
	})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&types.KnowledgeBase{}, &types.KBMember{}, &types.TenantMember{}, &types.User{},
		&types.Organization{}, &types.KnowledgeBaseShare{}, &types.CustomAgent{},
		&types.AgentShare{}, &types.EmbedChannel{},
	))
	// im_channels has no entry in the central types package (its struct lives
	// in internal/im); the visibility probe only reads four columns, so the
	// test schema mirrors exactly those.
	require.NoError(t, db.Exec(`CREATE TABLE IF NOT EXISTS im_channels (
		id varchar(36) PRIMARY KEY,
		tenant_id integer NOT NULL,
		agent_id varchar(36) NOT NULL,
		knowledge_base_id varchar(36) DEFAULT '',
		enabled boolean NOT NULL DEFAULT true,
		deleted_at datetime
	)`).Error)
	kbRepo := apprepo.NewKnowledgeBaseRepository(db)
	svc := NewKBMemberService(
		apprepo.NewKBMemberRepository(db),
		kbRepo,
		apprepo.NewTenantMemberRepository(db),
		apprepo.NewUserRepository(db),
		NewKBVisibilityProbe(
			apprepo.NewKBShareRepository(db),
			apprepo.NewCustomAgentRepository(db),
			apprepo.NewAgentShareRepository(db),
			apprepo.NewEmbedChannelRepository(db),
			db,
		),
		nil, // audit: best-effort, service tolerates nil
	)
	f := &kbMemberTestFixture{
		db: db, svc: svc, kbRepo: kbRepo, creator: "creator-user",
		ctx: types.WithCaller(context.Background(), types.Caller{
			TenantID: 7, UserID: "workspace-admin", Role: types.TenantRoleAdmin,
		}),
	}
	f.kbID = f.createKB(t, 7, types.KBVisibilityMembers, f.creator)
	return f
}

func (f *kbMemberTestFixture) createKB(
	t *testing.T, tenantID uint64, visibility types.KBVisibility, creatorID string,
) string {
	t.Helper()
	kb := &types.KnowledgeBase{
		ID: uuid.NewString(), Name: "kb-" + string(visibility.Normalize()), TenantID: tenantID,
		CreatorID: creatorID, Visibility: visibility,
	}
	require.NoError(t, f.kbRepo.CreateKnowledgeBase(context.Background(), kb))
	return kb.ID
}

func (f *kbMemberTestFixture) seedWorkspaceUser(t *testing.T, userID string) {
	t.Helper()
	f.seedWorkspaceUserWithRole(t, userID, types.TenantRoleContributor)
}

func (f *kbMemberTestFixture) seedWorkspaceUserWithRole(
	t *testing.T, userID string, role types.TenantRole,
) {
	t.Helper()
	require.NoError(t, f.db.Create(&types.User{
		ID: userID, Username: userID, Email: userID + "@example.com", PasswordHash: "x", IsActive: true,
	}).Error)
	require.NoError(t, f.db.Create(&types.TenantMember{
		UserID: userID, TenantID: 7, Role: role,
		Status: types.TenantMemberStatusActive,
	}).Error)
}

func (f *kbMemberTestFixture) addMember(t *testing.T, kbID, userID string, role types.OrgMemberRole) {
	t.Helper()
	f.seedWorkspaceUser(t, userID)
	_, err := f.svc.AddMember(f.ctx, kbID, &types.AddKBMemberRequest{UserID: userID, Role: role})
	require.NoError(t, err)
}

func TestKBMemberServiceLookup(t *testing.T) {
	f := newKBMemberTestFixture(t)
	ctx := context.Background()

	acl, err := f.svc.LoadKBACL(ctx, f.kbID)
	require.NoError(t, err)
	require.Equal(t, f.kbID, acl.ID)
	require.Equal(t, uint64(7), acl.TenantID)
	require.Equal(t, f.creator, acl.CreatorID)
	require.Equal(t, types.KBVisibilityMembers, acl.Visibility)

	role, err := f.svc.MemberRole(ctx, f.kbID, "missing-user")
	require.NoError(t, err)
	require.Empty(t, role)

	f.addMember(t, f.kbID, "member-1", types.OrgRoleEditor)
	role, err = f.svc.MemberRole(ctx, f.kbID, "member-1")
	require.NoError(t, err)
	require.Equal(t, types.OrgRoleEditor, role)

	kbIDs, err := f.svc.MemberKBIDs(ctx, 7, "member-1")
	require.NoError(t, err)
	require.Equal(t, []string{f.kbID}, kbIDs)

	_, err = f.svc.LoadKBACL(ctx, "missing-kb")
	require.Error(t, err)
}

func TestKBMemberServiceAddMemberValidation(t *testing.T) {
	f := newKBMemberTestFixture(t)
	ctx := f.ctx

	_, err := f.svc.AddMember(ctx, f.kbID, &types.AddKBMemberRequest{UserID: "user", Role: "superuser"})
	require.ErrorIs(t, err, ErrKBMemberInvalidRole)

	_, err = f.svc.AddMember(ctx, f.kbID, &types.AddKBMemberRequest{UserID: f.creator, Role: types.OrgRoleViewer})
	require.ErrorIs(t, err, ErrKBMemberCreatorProtected)

	_, err = f.svc.AddMember(ctx, f.kbID, &types.AddKBMemberRequest{UserID: "outsider", Role: types.OrgRoleViewer})
	require.ErrorIs(t, err, ErrKBMemberNotInWorkspace)

	f.seedWorkspaceUser(t, "member-1")
	member, err := f.svc.AddMember(ctx, f.kbID, &types.AddKBMemberRequest{
		UserID: "member-1", Role: types.OrgRoleViewer,
	})
	require.NoError(t, err)
	require.Equal(t, "member-1", member.UserID)
	require.Equal(t, types.OrgRoleViewer, member.Role)
	require.Equal(t, types.KBMemberViewSourceMember, member.Source)
	require.Equal(t, types.TenantRoleContributor, member.TenantRole)

	row, err := f.svc.repo.Get(ctx, f.kbID, types.KBMemberSubjectTypeUser, "member-1")
	require.NoError(t, err)
	require.NotNil(t, row)
	require.Equal(t, uint64(7), row.TenantID, "tenant_id is filled from the authoritative KB row")
	require.Equal(t, f.kbID, row.KBID)

	_, err = f.svc.AddMember(ctx, f.kbID, &types.AddKBMemberRequest{UserID: "member-1", Role: types.OrgRoleEditor})
	require.ErrorIs(t, err, apprepo.ErrKBMemberExists)

	require.NoError(t, f.svc.EnsureMembersTenantConsistency(ctx, f.kbID))
}

func TestKBMemberServiceUpdateAndRemoveMember(t *testing.T) {
	f := newKBMemberTestFixture(t)
	ctx := f.ctx
	// The subject is a workspace Admin so granting KB admin is within the
	// tenant-role cap (design R3).
	f.seedWorkspaceUserWithRole(t, "member-1", types.TenantRoleAdmin)
	_, err := f.svc.AddMember(ctx, f.kbID, &types.AddKBMemberRequest{
		UserID: "member-1", Role: types.OrgRoleViewer,
	})
	require.NoError(t, err)

	view, err := f.svc.UpdateMemberRole(ctx, f.kbID, "member-1", &types.UpdateKBMemberRoleRequest{
		Role: types.OrgRoleAdmin,
	})
	require.NoError(t, err)
	require.Equal(t, types.OrgRoleAdmin, view.Role)
	role, err := f.svc.MemberRole(ctx, f.kbID, "member-1")
	require.NoError(t, err)
	require.Equal(t, types.OrgRoleAdmin, role)

	// R8: same-role PUT is an idempotent success.
	view, err = f.svc.UpdateMemberRole(ctx, f.kbID, "member-1", &types.UpdateKBMemberRoleRequest{
		Role: types.OrgRoleAdmin,
	})
	require.NoError(t, err)
	require.Equal(t, types.OrgRoleAdmin, view.Role)

	_, err = f.svc.UpdateMemberRole(ctx, f.kbID, f.creator, &types.UpdateKBMemberRoleRequest{
		Role: types.OrgRoleAdmin,
	})
	require.ErrorIs(t, err, ErrKBMemberCreatorProtected)
	_, err = f.svc.UpdateMemberRole(ctx, f.kbID, "missing", &types.UpdateKBMemberRoleRequest{
		Role: types.OrgRoleAdmin,
	})
	require.ErrorIs(t, err, apprepo.ErrKBMemberNotFound)

	require.NoError(t, f.svc.RemoveMember(ctx, f.kbID, "member-1"))
	role, err = f.svc.MemberRole(ctx, f.kbID, "member-1")
	require.NoError(t, err)
	require.Empty(t, role)
	require.ErrorIs(t, f.svc.RemoveMember(ctx, f.kbID, f.creator), ErrKBMemberCreatorProtected)

	// Removing an already removed member is 404 member_not_found (R8).
	require.ErrorIs(t, f.svc.RemoveMember(ctx, f.kbID, "member-1"), apprepo.ErrKBMemberNotFound)
}

func TestKBMemberServiceListMembersPagingAndVisibility(t *testing.T) {
	f := newKBMemberTestFixture(t)
	ctx := types.WithCaller(context.Background(), types.Caller{
		TenantID: 7, UserID: "admin-user", Role: types.TenantRoleAdmin,
	})
	page, err := f.svc.ListMembers(ctx, f.kbID, types.KBMemberListQuery{Page: 1, PageSize: 20})
	require.NoError(t, err)
	require.Equal(t, int64(1), page.Total, "creator is the only logical row")
	require.Len(t, page.Members, 1)
	require.Equal(t, types.KBMemberViewSourceCreator, page.Members[0].Source)
	require.Equal(t, types.OrgRoleAdmin, page.Caller.MyKBRole)
	require.True(t, page.Caller.CanManageMembers)
	require.Equal(t, types.TenantRoleAdmin, page.Caller.TenantRole)

	f.addMember(t, f.kbID, "member-1", types.OrgRoleViewer)
	f.addMember(t, f.kbID, "member-2", types.OrgRoleEditor)
	// member-3 is granted KB admin, which requires the subject to be a
	// workspace Admin (design R3 tenant-role cap).
	f.seedWorkspaceUserWithRole(t, "member-3", types.TenantRoleAdmin)
	_, addErr := f.svc.AddMember(f.ctx, f.kbID, &types.AddKBMemberRequest{
		UserID: "member-3", Role: types.OrgRoleAdmin,
	})
	require.NoError(t, addErr)

	first, err := f.svc.ListMembers(ctx, f.kbID, types.KBMemberListQuery{Page: 1, PageSize: 2})
	require.NoError(t, err)
	require.Equal(t, int64(4), first.Total)
	require.Len(t, first.Members, 2)
	require.Equal(t, types.KBMemberViewSourceCreator, first.Members[0].Source)
	require.Equal(t, "member-1", first.Members[1].UserID)

	second, err := f.svc.ListMembers(ctx, f.kbID, types.KBMemberListQuery{Page: 2, PageSize: 2})
	require.NoError(t, err)
	require.Equal(t, int64(4), second.Total)
	require.Len(t, second.Members, 2)
	require.Equal(t, "member-2", second.Members[0].UserID, "creator only occupies page 1")
	require.Equal(t, "member-3", second.Members[1].UserID)

	// Search filters explicit members only.
	searched, err := f.svc.ListMembers(ctx, f.kbID, types.KBMemberListQuery{Page: 1, PageSize: 20, Search: "member-2"})
	require.NoError(t, err)
	require.Equal(t, int64(2), searched.Total)
	require.Len(t, searched.Members, 2)
	require.Equal(t, "member-2", searched.Members[1].UserID)

	// A caller without member-management authority does not receive tenant_role.
	plainCtx := types.WithCaller(context.Background(), types.Caller{
		TenantID: 7, UserID: "plain-user", Role: types.TenantRoleContributor,
	})
	plain, err := f.svc.ListMembers(plainCtx, f.kbID, types.KBMemberListQuery{Page: 1, PageSize: 20})
	require.NoError(t, err)
	require.False(t, plain.Caller.CanManageMembers)
	require.Empty(t, plain.Caller.TenantRole)
	for _, member := range plain.Members {
		require.Empty(t, member.TenantRole)
	}
}

func TestKBMemberServiceCloneMembers(t *testing.T) {
	f := newKBMemberTestFixture(t)
	ctx := context.Background()
	f.addMember(t, f.kbID, "member-1", types.OrgRoleEditor)
	f.addMember(t, f.kbID, "member-2", types.OrgRoleViewer)
	targetKBID := f.createKB(t, 7, types.KBVisibilityMembers, "copier")

	require.NoError(t, f.svc.CloneMembers(ctx, f.kbID, targetKBID, types.Caller{UserID: "copier"}))
	target, err := f.svc.repo.ListActiveByKB(ctx, targetKBID)
	require.NoError(t, err)
	require.Len(t, target, 2)
	require.Equal(t, "member-1", target[0].SubjectID)
	require.Equal(t, types.OrgRoleEditor, target[0].Role)
	require.Equal(t, "copier", target[0].CreatedBy)

	// Retried worker copy is idempotent.
	require.NoError(t, f.svc.CloneMembers(ctx, f.kbID, targetKBID, types.Caller{UserID: "copier"}))
	target, err = f.svc.repo.ListActiveByKB(ctx, targetKBID)
	require.NoError(t, err)
	require.Len(t, target, 2)

	tenantKBID := f.createKB(t, 7, types.KBVisibilityTenant, "copier")
	require.ErrorIs(t, f.svc.CloneMembers(ctx, tenantKBID, targetKBID, types.Caller{UserID: "copier"}),
		ErrKBMemberSourceIsMembersOnly)

	otherTenantKBID := f.createKB(t, 8, types.KBVisibilityMembers, "copier")
	require.ErrorIs(t, f.svc.CloneMembers(ctx, f.kbID, otherTenantKBID, types.Caller{UserID: "copier"}),
		ErrKBMemberTenantMismatch)
}

// TestCreateKnowledgeBaseForcesTenantVisibility locks the PR-A dormancy guard:
// the create endpoint deserialises the full KnowledgeBase struct, so a body
// that carries visibility=members must be forced back to tenant until the
// member/visibility API exists (design §4.1).
func TestCreateKnowledgeBaseForcesTenantVisibility(t *testing.T) {
	repo := newFakeKBRepo()
	svc := newPR3KBService(repo, &fakeRegistry{registered: map[string]struct{}{}}, &fakeOwnership{})

	kb, err := svc.CreateKnowledgeBase(ctxWithTenantStorage(1, ""), &types.KnowledgeBase{
		Name: "kb", Visibility: types.KBVisibilityMembers,
	})
	require.NoError(t, err)
	require.Equal(t, types.KBVisibilityTenant, kb.Visibility,
		"user-facing KB creation must never narrow visibility in the dormant PR")
}
