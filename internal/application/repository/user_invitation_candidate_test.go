package repository

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func candidateTestDB(t *testing.T) (*userRepository, *gorm.DB) {
	t.Helper()
	r, db := sourceIDTestDB(t)
	up, err := os.ReadFile("../../../migrations/sqlite/003058_user_enterprise_profiles.up.sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(up)).Error)
	require.NoError(t, db.AutoMigrate(&types.Tenant{}, &types.TenantMember{}, &types.TenantInvitation{}))
	require.NoError(t, db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_tenant_invitations_unique_pending
		ON tenant_invitations(tenant_id, invitee_user_id)
		WHERE status = 'pending' AND deleted_at IS NULL AND invitee_user_id <> ''`).Error)
	return r, db
}

func seedCandidateUser(
	t *testing.T, db *gorm.DB, id, username, email string, active, deleted bool,
) {
	t.Helper()
	u := &types.User{
		ID:           id,
		Username:     username,
		Email:        email,
		PasswordHash: "hash",
		IsActive:     true,
		TenantID:     1,
	}
	require.NoError(t, NewUserRepository(db).CreateUser(context.Background(), u))
	if !active {
		require.NoError(t, db.Model(u).Update("is_active", false).Error)
	}
	if deleted {
		require.NoError(t, db.Delete(u).Error)
	}
}

func TestListInvitationCandidates_EmptySearchPagingAndFilters(t *testing.T) {
	r, db := candidateTestDB(t)
	ctx := context.Background()

	seedCandidateUser(t, db, "u-1", "alice", "Alice.Team@Corp.Test", true, false)
	seedCandidateUser(t, db, "u-2", "bob_oa", "bob@corp.test", true, false)
	seedCandidateUser(t, db, "u-3", "charlie", "charlie_100%@corp.test", true, false)
	seedCandidateUser(t, db, "u-4", "diana", "diana@corp.test", true, false)
	seedCandidateUser(t, db, "u-member", "member_already", "member@corp.test", true, false)
	seedCandidateUser(t, db, "u-disabled", "disabled_user", "disabled@corp.test", false, false)
	seedCandidateUser(t, db, "u-deleted", "deleted_user", "deleted@corp.test", true, true)

	// OA enterprise profiles + employee numbers (both external_identities and source_id_enrollments).
	require.NoError(t, db.Table("user_enterprise_profiles").Create(map[string]any{
		"user_id":        "u-1",
		"real_name":      "张伟",
		"xm_name":        "张伟",
		"rj_name":        "伟哥",
		"org_unit_id":    "RAW-UNIT-99",
		"org_unit_code":  "D099",
		"org_unit_name":  "基础架构部",
		"last_synced_at": time.Now().UTC(),
	}).Error)
	require.NoError(t, db.Table("user_enterprise_profiles").Create(map[string]any{
		"user_id":        "u-2",
		"real_name":      "",
		"xm_name":        "李敏",
		"rj_name":        "MinLi",
		"org_unit_id":    "RAW-UNIT-12",
		"org_unit_code":  "D012",
		"org_unit_name":  "",
		"last_synced_at": time.Now().UTC(),
	}).Error)
	require.NoError(t, db.Create(&types.ExternalIdentity{
		ID:          uuid.NewString(),
		Provider:    "sourceid",
		Issuer:      "https://sid.corp.test",
		Subject:     "sub-u1",
		EmployeeNo:  "GH0088",
		UserID:      "u-1",
		LastLoginAt: time.Now().UTC(),
	}).Error)
	require.NoError(t, db.Create(&types.SourceIDEnrollment{
		ID:              uuid.NewString(),
		Issuer:          "https://sid.corp.test",
		EmployeeNo:      "EN9021",
		UserID:          "u-2",
		ReviewedBy:      "admin",
		ReviewReference: "ref-1",
		CreatedAt:       time.Now().UTC(),
	}).Error)

	// u-member is already an active member of tenant 10.
	require.NoError(t, db.Create(&types.TenantMember{
		UserID:   "u-member",
		TenantID: 10,
		Role:     types.TenantRoleContributor,
		Status:   types.TenantMemberStatusActive,
		JoinedAt: time.Now().UTC(),
	}).Error)
	// u-4 is a member of another tenant (20), NOT tenant 10 -> still candidate for tenant 10.
	require.NoError(t, db.Create(&types.TenantMember{
		UserID:   "u-4",
		TenantID: 20,
		Role:     types.TenantRoleOwner,
		Status:   types.TenantMemberStatusActive,
		JoinedAt: time.Now().UTC(),
	}).Error)

	// u-3 has a pending invitation in tenant 10 -> shown as pending; u-4 had a revoked one -> available.
	require.NoError(t, db.Create(&types.TenantInvitation{
		TenantID:      10,
		InviteeUserID: "u-3",
		Role:          types.TenantRoleViewer,
		Status:        types.TenantInvitationStatusPending,
		ExpiresAt:     time.Now().UTC().Add(24 * time.Hour),
	}).Error)
	require.NoError(t, db.Create(&types.TenantInvitation{
		TenantID:      10,
		InviteeUserID: "u-4",
		Role:          types.TenantRoleViewer,
		Status:        types.TenantInvitationStatusRevoked,
		ExpiresAt:     time.Now().UTC().Add(24 * time.Hour),
	}).Error)

	// 1. Empty keyword returns all 4 eligible accounts ordered by (username, id) across pages.
	page1, total, err := r.ListInvitationCandidates(ctx, types.InvitationCandidateQuery{
		TenantID: 10, Offset: 0, Limit: 2,
	})
	require.NoError(t, err)
	require.EqualValues(t, 4, total)
	require.Len(t, page1, 2)
	require.Equal(t, []string{"u-1", "u-2"}, []string{page1[0].UserID, page1[1].UserID})

	page2, total2, err := r.ListInvitationCandidates(ctx, types.InvitationCandidateQuery{
		TenantID: 10, Offset: 2, Limit: 2,
	})
	require.NoError(t, err)
	require.EqualValues(t, 4, total2)
	require.Len(t, page2, 2)
	require.Equal(t, []string{"u-3", "u-4"}, []string{page2[0].UserID, page2[1].UserID})

	// Check hydrated identity, reliable department, and pending status.
	require.Equal(t, "张伟", page1[0].RealName)
	require.Equal(t, "伟哥", page1[0].RJName)
	require.Equal(t, "GH0088", page1[0].EmployeeNo)
	require.Equal(t, "基础架构部", page1[0].Department)
	require.False(t, page1[0].Pending)

	require.Equal(t, "李敏", page1[1].RealName) // falls back to xm_name when real_name is empty
	require.Equal(t, "EN9021", page1[1].EmployeeNo)
	require.Equal(t, "", page1[1].Department) // raw org_unit_id/code not leaked

	require.True(t, page2[0].Pending)
	require.False(t, page2[1].Pending)

	// 2. Chinese name (XM & RJXM) search.
	rows, total, err := r.ListInvitationCandidates(
		ctx, types.InvitationCandidateQuery{TenantID: 10, Keyword: "张伟", Limit: 10},
	)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Equal(t, "u-1", rows[0].UserID)

	rows, total, err = r.ListInvitationCandidates(
		ctx, types.InvitationCandidateQuery{TenantID: 10, Keyword: "minli", Limit: 10},
	)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Equal(t, "u-2", rows[0].UserID)

	// 3. Employee no & OA account & case-insensitive partial email search.
	rows, total, err = r.ListInvitationCandidates(
		ctx, types.InvitationCandidateQuery{TenantID: 10, Keyword: "gh0088", Limit: 10},
	)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Equal(t, "u-1", rows[0].UserID)

	rows, total, err = r.ListInvitationCandidates(
		ctx, types.InvitationCandidateQuery{TenantID: 10, Keyword: "en9021", Limit: 10},
	)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Equal(t, "u-2", rows[0].UserID)

	rows, total, err = r.ListInvitationCandidates(
		ctx, types.InvitationCandidateQuery{TenantID: 10, Keyword: "ALICE.TEAM", Limit: 10},
	)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Equal(t, "u-1", rows[0].UserID)

	// 4. LIKE special characters '%' and '_' are escaped literally.
	rows, total, err = r.ListInvitationCandidates(
		ctx, types.InvitationCandidateQuery{TenantID: 10, Keyword: "100%", Limit: 10},
	)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Equal(t, "u-3", rows[0].UserID)

	rows, total, err = r.ListInvitationCandidates(
		ctx, types.InvitationCandidateQuery{TenantID: 10, Keyword: "bob_oa", Limit: 10},
	)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Equal(t, "u-2", rows[0].UserID)

	rows, total, err = r.ListInvitationCandidates(
		ctx, types.InvitationCandidateQuery{TenantID: 10, Keyword: "%", Limit: 10},
	)
	require.NoError(t, err)
	require.EqualValues(t, 1, total) // only charlie_100%@corp.test, NOT all rows
	require.Equal(t, "u-3", rows[0].UserID)
}

func TestTenantInvitationRepository_ConcurrentCreateMapsConflict(t *testing.T) {
	_, db := candidateTestDB(t)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	// SQLite immediately returns SQLITE_BUSY (bypassing busy_timeout) when two
	// DEFERRED transactions try to upgrade from read to write concurrently.
	// Serializing connections at the pool lets all goroutines execute cleanly.
	sqlDB.SetMaxOpenConns(1)
	repo := NewTenantInvitationRepository(db)
	ctx := context.Background()

	const workers = 6
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			errs[idx] = repo.Create(ctx, &types.TenantInvitation{
				TenantID:      10,
				InviteeUserID: "u-concurrent",
				Role:          types.TenantRoleContributor,
				Status:        types.TenantInvitationStatusPending,
				ExpiresAt:     time.Now().UTC().Add(24 * time.Hour),
			})
		}(i)
	}
	wg.Wait()

	okCount, conflictCount := 0, 0
	for _, err := range errs {
		switch err {
		case nil:
			okCount++
		case ErrPendingInvitationExists:
			conflictCount++
		default:
			t.Fatalf("unexpected error from concurrent Create: %v", err)
		}
	}
	require.Equal(t, 1, okCount)
	require.Equal(t, workers-1, conflictCount)

	// Verify unique-violation error classifier on PostgreSQL & SQLite errors.
	require.True(t, isUniqueViolation(gorm.ErrDuplicatedKey))
	require.True(t, isUniqueViolation(errors.New("UNIQUE constraint failed: tenant_invitations")))
	require.True(t, isUniqueViolation(errors.New("ERROR: duplicate key value violates unique constraint (23505)")))
	require.False(t, isUniqueViolation(errors.New("connection reset")))
}

func TestListInvitationCandidates_IgnoresExpiredAndDeletedPendingRows(t *testing.T) {
	r, db := candidateTestDB(t)
	ctx := context.Background()

	seedCandidateUser(t, db, "u-exp", "exp_user", "exp@corp.test", true, false)
	seedCandidateUser(t, db, "u-del-inv", "del_inv_user", "delinv@corp.test", true, false)
	seedCandidateUser(t, db, "u-live", "live_user", "live@corp.test", true, false)

	require.NoError(t, db.Create(&types.TenantInvitation{
		TenantID:      10,
		InviteeUserID: "u-exp",
		Role:          types.TenantRoleViewer,
		Status:        types.TenantInvitationStatusPending,
		ExpiresAt:     time.Now().UTC().Add(-time.Hour),
	}).Error)
	delInv := &types.TenantInvitation{
		TenantID:      10,
		InviteeUserID: "u-del-inv",
		Role:          types.TenantRoleViewer,
		Status:        types.TenantInvitationStatusPending,
		ExpiresAt:     time.Now().UTC().Add(24 * time.Hour),
	}
	require.NoError(t, db.Create(delInv).Error)
	require.NoError(t, db.Delete(delInv).Error)
	require.NoError(t, db.Create(&types.TenantInvitation{
		TenantID:      10,
		InviteeUserID: "u-live",
		Role:          types.TenantRoleViewer,
		Status:        types.TenantInvitationStatusPending,
		ExpiresAt:     time.Now().UTC().Add(24 * time.Hour),
	}).Error)

	rows, total, err := r.ListInvitationCandidates(ctx, types.InvitationCandidateQuery{TenantID: 10, Limit: 20})
	require.NoError(t, err)
	require.EqualValues(t, 3, total)

	pendingByID := map[string]bool{}
	for _, row := range rows {
		pendingByID[row.UserID] = row.Pending
	}
	require.False(t, pendingByID["u-exp"])
	require.False(t, pendingByID["u-del-inv"])
	require.True(t, pendingByID["u-live"])
}
