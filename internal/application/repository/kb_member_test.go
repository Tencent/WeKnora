package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func setupKBMemberTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.KBMember{}, &types.User{}))
	return db
}

func seedKBMemberTestUser(t *testing.T, db *gorm.DB, id, username, email string) {
	t.Helper()
	require.NoError(t, db.Create(&types.User{
		ID:           id,
		Username:     username,
		Email:        email,
		PasswordHash: "x",
		IsActive:     true,
	}).Error)
}

func TestKBMemberRepositoryCreateGetSoftDeleteReAdd(t *testing.T) {
	db := setupKBMemberTestDB(t)
	repo := NewKBMemberRepository(db)
	ctx := context.Background()

	member := &types.KBMember{
		TenantID: 1, KBID: "kb-1", SubjectType: types.KBMemberSubjectTypeUser,
		SubjectID: "user-1", Role: types.OrgRoleViewer, CreatedBy: "owner",
	}
	require.NoError(t, repo.Create(ctx, member))
	require.NotZero(t, member.ID)
	require.False(t, member.CreatedAt.IsZero())

	got, err := repo.Get(ctx, "kb-1", types.KBMemberSubjectTypeUser, "user-1")
	require.NoError(t, err)
	require.NotNil(t, got)
	require.Equal(t, types.OrgRoleViewer, got.Role)

	err = repo.Create(ctx, &types.KBMember{
		TenantID: 1, KBID: "kb-1", SubjectType: types.KBMemberSubjectTypeUser,
		SubjectID: "user-1", Role: types.OrgRoleAdmin,
	})
	require.ErrorIs(t, err, ErrKBMemberExists)

	require.NoError(t, repo.UpdateRole(ctx, member.ID, types.OrgRoleEditor))
	got, err = repo.Get(ctx, "kb-1", types.KBMemberSubjectTypeUser, "user-1")
	require.NoError(t, err)
	require.Equal(t, types.OrgRoleEditor, got.Role)

	require.NoError(t, repo.SoftDelete(ctx, member.ID))
	got, err = repo.Get(ctx, "kb-1", types.KBMemberSubjectTypeUser, "user-1")
	require.NoError(t, err)
	require.Nil(t, got)

	// Re-adding inserts a new active row; the historical row is preserved.
	readded := &types.KBMember{
		TenantID: 1, KBID: "kb-1", SubjectType: types.KBMemberSubjectTypeUser,
		SubjectID: "user-1", Role: types.OrgRoleViewer, CreatedBy: "owner",
	}
	require.NoError(t, repo.Create(ctx, readded))
	require.NotEqual(t, member.ID, readded.ID)
	var total int64
	require.NoError(t, db.Model(&types.KBMember{}).Unscoped().
		Where("kb_id = ? AND subject_id = ?", "kb-1", "user-1").Count(&total).Error)
	require.Equal(t, int64(2), total)

	// Missing rows report the not-found sentinel for update/delete.
	require.ErrorIs(t, repo.UpdateRole(ctx, 999999, types.OrgRoleViewer), ErrKBMemberNotFound)
	require.ErrorIs(t, repo.SoftDelete(ctx, 999999), ErrKBMemberNotFound)
}

func TestKBMemberRepositoryListPaginationAndSearch(t *testing.T) {
	db := setupKBMemberTestDB(t)
	repo := NewKBMemberRepository(db)
	ctx := context.Background()

	seedKBMemberTestUser(t, db, "user-a", "Alice", "alice@example.com")
	seedKBMemberTestUser(t, db, "user-b", "Bob", "bob@example.com")
	seedKBMemberTestUser(t, db, "user-c", "Carol", "carol@example.com")
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i, subject := range []string{"user-a", "user-b", "user-c"} {
		require.NoError(t, db.Create(&types.KBMember{
			TenantID: 1, KBID: "kb-list", SubjectType: types.KBMemberSubjectTypeUser,
			SubjectID: subject, Role: types.OrgRoleViewer, CreatedBy: "owner",
			CreatedAt: base.Add(time.Duration(i) * time.Minute),
		}).Error)
	}

	all, err := repo.ListByKB(ctx, "kb-list", "", 0, 10)
	require.NoError(t, err)
	require.Len(t, all, 3)
	require.Equal(t, []string{"user-a", "user-b", "user-c"},
		[]string{all[0].SubjectID, all[1].SubjectID, all[2].SubjectID},
		"stable created_at ASC, id ASC ordering")

	page, err := repo.ListByKB(ctx, "kb-list", "", 1, 1)
	require.NoError(t, err)
	require.Len(t, page, 1)
	require.Equal(t, "user-b", page[0].SubjectID)

	total, err := repo.CountByKB(ctx, "kb-list", "")
	require.NoError(t, err)
	require.Equal(t, int64(3), total)

	matching, err := repo.ListByKB(ctx, "kb-list", "ALICE", 0, 10)
	require.NoError(t, err)
	require.Len(t, matching, 1)
	require.Equal(t, "user-a", matching[0].SubjectID)

	matching, err = repo.ListByKB(ctx, "kb-list", "bob@", 0, 10)
	require.NoError(t, err)
	require.Len(t, matching, 1)
	require.Equal(t, "user-b", matching[0].SubjectID)

	total, err = repo.CountByKB(ctx, "kb-list", "nobody")
	require.NoError(t, err)
	require.Zero(t, total)
}

func TestKBMemberRepositoryListMemberKBIDs(t *testing.T) {
	db := setupKBMemberTestDB(t)
	repo := NewKBMemberRepository(db)
	ctx := context.Background()

	for _, member := range []*types.KBMember{
		{TenantID: 1, KBID: "kb-a", SubjectType: types.KBMemberSubjectTypeUser, SubjectID: "user-1", Role: types.OrgRoleViewer}, //nolint:lll
		{TenantID: 1, KBID: "kb-b", SubjectType: types.KBMemberSubjectTypeUser, SubjectID: "user-1", Role: types.OrgRoleEditor}, //nolint:lll
		{TenantID: 1, KBID: "kb-c", SubjectType: types.KBMemberSubjectTypeUser, SubjectID: "user-2", Role: types.OrgRoleViewer}, //nolint:lll
		{TenantID: 2, KBID: "kb-d", SubjectType: types.KBMemberSubjectTypeUser, SubjectID: "user-1", Role: types.OrgRoleViewer}, //nolint:lll
	} {
		require.NoError(t, db.Create(member).Error)
	}

	kbIDs, err := repo.ListMemberKBIDs(ctx, 1, "user-1")
	require.NoError(t, err)
	require.Equal(t, []string{"kb-a", "kb-b"}, kbIDs)

	// A soft-deleted membership disappears from the list.
	var row types.KBMember
	require.NoError(t, db.Where("kb_id = ? AND subject_id = ?", "kb-a", "user-1").First(&row).Error)
	require.NoError(t, repo.SoftDelete(ctx, row.ID))
	kbIDs, err = repo.ListMemberKBIDs(ctx, 1, "user-1")
	require.NoError(t, err)
	require.Equal(t, []string{"kb-b"}, kbIDs)

	kbIDs, err = repo.ListMemberKBIDs(ctx, 0, "user-1")
	require.NoError(t, err)
	require.Nil(t, kbIDs)
	kbIDs, err = repo.ListMemberKBIDs(ctx, 1, "")
	require.NoError(t, err)
	require.Nil(t, kbIDs)
}

func TestKBMemberRepositoryCloneMembers(t *testing.T) {
	db := setupKBMemberTestDB(t)
	repo := NewKBMemberRepository(db)
	ctx := context.Background()

	source := []*types.KBMember{
		{TenantID: 1, KBID: "kb-src", SubjectType: types.KBMemberSubjectTypeUser, SubjectID: "user-1", Role: types.OrgRoleAdmin, CreatedBy: "source-owner"},  //nolint:lll
		{TenantID: 1, KBID: "kb-src", SubjectType: types.KBMemberSubjectTypeUser, SubjectID: "user-2", Role: types.OrgRoleViewer, CreatedBy: "source-owner"}, //nolint:lll
	}
	require.NoError(t, db.Create(&source).Error)

	inserted, err := repo.CloneMembers(ctx, "kb-src", "kb-dst", 1, "copier")
	require.NoError(t, err)
	require.Equal(t, 2, inserted)

	target, err := repo.ListActiveByKB(ctx, "kb-dst")
	require.NoError(t, err)
	require.Len(t, target, 2)
	require.Equal(t, types.OrgRoleAdmin, target[0].Role)
	require.Equal(t, "user-1", target[0].SubjectID)
	require.Equal(t, "copier", target[0].CreatedBy)
	require.Equal(t, uint64(1), target[0].TenantID)

	// A retried copy is idempotent: no duplicate member rows.
	inserted, err = repo.CloneMembers(ctx, "kb-src", "kb-dst", 1, "copier")
	require.NoError(t, err)
	require.Zero(t, inserted)
	target, err = repo.ListActiveByKB(ctx, "kb-dst")
	require.NoError(t, err)
	require.Len(t, target, 2)

	_, err = repo.CloneMembers(ctx, "kb-src", "kb-src", 1, "copier")
	require.Error(t, err)
	_, err = repo.CloneMembers(ctx, "kb-src", "kb-dst", 0, "copier")
	require.Error(t, err)
}

func TestKnowledgeBaseRepositoryMarksACLLoaded(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.KnowledgeBase{}))
	repo := NewKnowledgeBaseRepository(db)
	ctx := context.Background()

	kb := &types.KnowledgeBase{ID: "kb-acl", Name: "acl", TenantID: 3, CreatorID: "owner"}
	require.NoError(t, repo.CreateKnowledgeBase(ctx, kb))
	require.Equal(t, types.KBVisibilityTenant, kb.Visibility, "new KBs are forced to tenant visibility")

	single, err := repo.GetKnowledgeBaseByID(ctx, "kb-acl")
	require.NoError(t, err)
	require.True(t, single.ACLLoaded)
	require.Equal(t, types.KBVisibilityTenant, single.Visibility)

	byTenant, err := repo.ListKnowledgeBasesByTenantID(ctx, 3)
	require.NoError(t, err)
	require.Len(t, byTenant, 1)
	require.True(t, byTenant[0].ACLLoaded)

	batch, err := repo.GetKnowledgeBaseByIDs(ctx, []string{"kb-acl"})
	require.NoError(t, err)
	require.Len(t, batch, 1)
	require.True(t, batch[0].ACLLoaded)
}
