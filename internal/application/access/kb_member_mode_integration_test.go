package access_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func TestKBMemberModeRepositoryAndLegacyShareLock(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+filepath.Join(t.TempDir(), "member-mode.db")+"?_busy_timeout=5000&_journal_mode=WAL"),
		&gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	for _, query := range []string{
		"CREATE TABLE tenants (id bigint PRIMARY KEY, deleted_at timestamp)",
		"INSERT INTO tenants (id) VALUES (1)",
		"CREATE TABLE knowledge_bases (id text PRIMARY KEY, tenant_id bigint, name text, type text, creator_id text, created_at timestamp, updated_at timestamp, deleted_at timestamp)",
		"CREATE TABLE knowledges (id text PRIMARY KEY, tenant_id bigint, knowledge_base_id text, file_path text, description text, metadata text, deleted_at timestamp)",
		"CREATE TABLE chunks (id text PRIMARY KEY, tenant_id bigint, knowledge_base_id text, content text, source_content text, metadata text, image_info text, video_info text, deleted_at timestamp)",
		"CREATE TABLE chunk_revisions (tenant_id bigint, knowledge_base_id text, chunk_id text, content text)",
		"CREATE TABLE wiki_pages (id text PRIMARY KEY, tenant_id bigint, knowledge_base_id text, content text, summary text, page_metadata text, deleted_at timestamp)",
		"CREATE TABLE wiki_page_revisions (tenant_id bigint, knowledge_base_id text, page_id text, content text, summary text)",
		"CREATE TABLE resources (id text PRIMARY KEY, tenant_id bigint, handle text, physical_path text, location_hash text, storage_backend_id text, state text, deleted_at timestamp)",
		"CREATE TABLE resource_bindings (tenant_id bigint, resource_id text, owner_type text, owner_id text)",
		"CREATE TABLE users (id text PRIMARY KEY, username text, email text, is_active boolean, deleted_at timestamp)",
		"CREATE TABLE organizations (id text PRIMARY KEY, deleted_at timestamp)",
		"CREATE TABLE organization_tenant_members (organization_id text, tenant_id bigint)",
		"CREATE TABLE kb_shares (id text PRIMARY KEY, knowledge_base_id text, organization_id text, source_tenant_id bigint, shared_by_user_id text, permission text, created_at timestamp, updated_at timestamp, deleted_at timestamp)",
		"INSERT INTO knowledge_bases (id, tenant_id, name, type, creator_id) VALUES ('library', 1, 'Library', 'wiki', 'owner'), ('race', 1, 'Race', 'wiki', 'owner')",
		"INSERT INTO users (id, username, email, is_active) VALUES ('owner','Owner','owner@example.com',TRUE), ('recipient','Recipient','recipient@example.com',TRUE), ('outsider','Outsider','outsider@example.com',TRUE)",
		"INSERT INTO organizations (id) VALUES ('old-org')",
		"INSERT INTO organization_tenant_members VALUES ('old-org', 1)",
	} {
		require.NoError(t, db.Exec(query).Error)
	}
	migration, err := os.ReadFile("../../../migrations/sqlite/000058_kb_member_shares.up.sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(migration)).Error)

	kbs := repository.NewKnowledgeBaseRepository(db)
	legacy := repository.NewKBShareRepository(db)
	invites := service.NewKBMemberShareService(repository.NewKBMemberShareRepository(db))
	shares := service.NewKBShareServiceWithMembers(legacy, nil, kbs, nil, nil, nil, repository.NewKBMemberSharePolicyRepository(db))
	identity := func(id string, role types.TenantRole) context.Context {
		ctx := types.WithCaller(context.Background(), types.Caller{TenantID: 1, UserID: id, Role: role})
		return types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: id})
	}
	owner := identity("owner", types.TenantRoleContributor)
	recipient := identity("recipient", types.TenantRoleContributor)
	outsider := identity("outsider", types.TenantRoleAdmin)
	check := func(ctx context.Context, permission types.OrgMemberRole, scoped bool) {
		t.Helper()
		got, memberScoped, err := access.CheckMemberKB(ctx, shares, "library", types.CallerFromContext(ctx))
		require.NoError(t, err)
		require.Equal(t, permission, got)
		require.Equal(t, scoped, memberScoped)
	}

	check(outsider, "", false)
	issued, err := invites.Issue(owner, "library", types.KBMemberInviteRequest{UserID: "recipient", Permission: types.OrgRoleEditor})
	require.NoError(t, err)
	check(owner, types.OrgRoleAdmin, true)
	check(outsider, "", true)
	check(recipient, "", true)
	_, err = invites.Accept(recipient, issued.InviteToken)
	require.NoError(t, err)
	check(recipient, types.OrgRoleEditor, true)
	check(identity("recipient", types.TenantRoleViewer), types.OrgRoleViewer, true)
	api := types.WithPrincipal(recipient, types.Principal{Type: types.PrincipalAPITenant, ID: "recipient"})
	check(api, "", true)
	list, err := shares.ListSharedKnowledgeBases(recipient, 1, types.TenantRoleContributor)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.True(t, list[0].MemberScoped)
	require.Equal(t, types.OrgRoleEditor, list[0].Permission)
	list, err = shares.ListSharedKnowledgeBases(outsider, 1, types.TenantRoleAdmin)
	require.NoError(t, err)
	require.Empty(t, list)

	var mode bool
	require.NoError(t, db.Table("knowledge_bases").Where("id = ?", "library").Pluck("member_sharing_enabled", &mode).Error)
	require.True(t, mode)
	require.NoError(t, db.Model(&types.KnowledgeBase{}).Where("id = ?", "library").
		Select("name", "member_sharing_enabled").Updates(&types.KnowledgeBase{Name: "Renamed"}).Error)
	check(outsider, "", true)
	organizationGrant := &types.KnowledgeBaseShare{
		ID: "legacy", KnowledgeBaseID: "library", OrganizationID: "old-org",
		SourceTenantID: 1, SharedByUserID: "owner", Permission: types.OrgRoleViewer,
	}
	require.ErrorIs(t, legacy.Create(owner, organizationGrant), repository.ErrKBShareMemberScoped)
	require.NoError(t, db.Create(organizationGrant).Error)
	oldPaths, err := legacy.ListByKnowledgeBase(owner, "library")
	require.NoError(t, err)
	require.Empty(t, oldPaths)
	_, err = invites.Revoke(owner, "library", "")
	require.NoError(t, err)
	check(recipient, "", true)

	organizationGrant.ID, organizationGrant.KnowledgeBaseID = "race-share", "race"
	begin := make(chan struct{})
	organizationResult := make(chan error, 1)
	memberResult := make(chan error, 1)
	go func() {
		<-begin
		organizationResult <- legacy.Create(owner, organizationGrant)
	}()
	go func() {
		<-begin
		_, err := invites.Issue(owner, "race", types.KBMemberInviteRequest{UserID: "recipient"})
		memberResult <- err
	}()
	close(begin)
	legacyErr, memberErr := <-organizationResult, <-memberResult
	if legacyErr == nil {
		require.ErrorIs(t, memberErr, repository.ErrKBMemberActiveOrgShare)
	} else {
		require.NoError(t, memberErr)
		require.ErrorIs(t, legacyErr, repository.ErrKBShareMemberScoped)
	}
}
