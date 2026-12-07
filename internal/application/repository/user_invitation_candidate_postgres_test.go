package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func candidatePostgresDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("WEKNORA_REPOSITORY_TEST_POSTGRES_DSN")
	if dsn == "" {
		dsn = os.Getenv("SOURCEID_TEST_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("ephemeral PostgreSQL fixture not configured")
	}
	admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	adminSQL, err := admin.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = adminSQL.Close() })

	schema := "cand_pg_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	require.NoError(t, admin.Exec("CREATE SCHEMA "+schema).Error)
	t.Cleanup(func() { _ = admin.Exec("DROP SCHEMA " + schema + " CASCADE").Error })

	u, err := url.Parse(dsn)
	require.NoError(t, err)
	query := u.Query()
	query.Set("search_path", schema)
	u.RawQuery = query.Encode()

	db, err := gorm.Open(postgres.Open(u.String()), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	require.NoError(t, db.AutoMigrate(
		&types.Tenant{},
		&types.User{},
		&types.AuthToken{},
		&types.TenantMember{},
		&types.TenantInvitation{},
	))
	require.NoError(t, db.Exec("DROP INDEX IF EXISTS idx_auth_tokens_session_id").Error)
	require.NoError(t, db.Exec("ALTER TABLE auth_tokens DROP COLUMN session_id").Error)

	for _, mig := range []string{
		"../../../migrations/versioned/003024_sourceid_oidc.up.sql",
		"../../../migrations/versioned/003058_user_enterprise_profiles.up.sql",
	} {
		raw, readErr := os.ReadFile(mig)
		require.NoError(t, readErr)
		require.NoError(t, db.Exec(string(raw)).Error)
	}
	require.NoError(t, db.Exec(`DROP INDEX IF EXISTS idx_tenant_invitations_unique_pending`).Error)
	require.NoError(t, db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_tenant_invitations_unique_pending
		ON tenant_invitations(tenant_id, invitee_user_id)
		WHERE status = 'pending' AND deleted_at IS NULL AND invitee_user_id <> ''`).Error)
	require.NoError(t, db.Exec(`CREATE INDEX IF NOT EXISTS idx_tenant_invitations_tenant
		ON tenant_invitations(tenant_id) WHERE deleted_at IS NULL`).Error)
	require.NoError(t, db.Exec(`CREATE INDEX IF NOT EXISTS idx_tenant_invitations_invitee
		ON tenant_invitations(invitee_user_id) WHERE deleted_at IS NULL`).Error)
	require.NoError(t, db.Exec(`CREATE INDEX IF NOT EXISTS idx_sourceid_users_normalized_email
		ON users(LOWER(TRIM(email)))`).Error)

	return db
}

func TestInvitationCandidatesPostgres_AccuracyAndExpiredReinvite(t *testing.T) {
	db := candidatePostgresDB(t)
	r := &userRepository{db: db}
	invRepo := NewTenantInvitationRepository(db)
	ctx := context.Background()

	require.NoError(t, db.Create(&types.Tenant{ID: 1, Name: "Home Workspace", Status: "active"}).Error)
	require.NoError(t, db.Create(&types.Tenant{ID: 10, Name: "PG Workspace", Status: "active"}).Error)

	seedCandidateUser(t, db, "u-1", "alice.oa", "Alice.Chen@Corp.Test", true, false)
	seedCandidateUser(t, db, "u-2", "bob_rj", "Bob.Lin@Corp.Test", true, false)
	seedCandidateUser(t, db, "u-3", "carol_100%", "carol_100%_test@corp.test", true, false)
	seedCandidateUser(t, db, "u-4", "david_exp", "david@corp.test", true, false)
	seedCandidateUser(t, db, "u-member", "member_active", "member@corp.test", true, false)
	seedCandidateUser(t, db, "u-disabled", "disabled_pg", "disabled@corp.test", false, false)
	seedCandidateUser(t, db, "u-deleted", "deleted_pg", "deleted@corp.test", true, true)

	now := time.Now().UTC()
	require.NoError(t, db.Table("user_enterprise_profiles").Create(map[string]any{
		"user_id": "u-1", "real_name": "陈明", "xm_name": "陈明", "rj_name": "小明",
		"org_unit_id": "D1", "org_unit_code": "RD01", "org_unit_name": "基础平台部", "last_synced_at": now,
	}).Error)
	require.NoError(t, db.Table("user_enterprise_profiles").Create(map[string]any{
		"user_id": "u-2", "real_name": "", "xm_name": "林静", "rj_name": "JingLin",
		"org_unit_id": "D2", "org_unit_code": "RD02", "org_unit_name": "数据研发部", "last_synced_at": now,
	}).Error)
	require.NoError(t, db.Create(&types.ExternalIdentity{
		ID: uuid.NewString(), Provider: "sourceid", Issuer: "https://sid.pg.test",
		Subject: "sub-1", EmployeeNo: "RJ0099", UserID: "u-1", LastLoginAt: now,
	}).Error)
	require.NoError(t, db.Create(&types.SourceIDEnrollment{
		ID: uuid.NewString(), Issuer: "https://sid.pg.test",
		EmployeeNo: "EN8822", UserID: "u-2", ReviewedBy: "admin", ReviewReference: "pg-1", CreatedAt: now,
	}).Error)
	require.NoError(t, db.Create(&types.TenantMember{
		UserID: "u-member", TenantID: 10, Role: types.TenantRoleContributor,
		Status: types.TenantMemberStatusActive, JoinedAt: now,
	}).Error)
	// u-2 has a live pending invite; u-4 has an overdue pending invite.
	require.NoError(t, db.Create(&types.TenantInvitation{
		TenantID: 10, InviteeUserID: "u-2", Role: types.TenantRoleViewer,
		Status: types.TenantInvitationStatusPending, ExpiresAt: now.Add(24 * time.Hour),
	}).Error)
	require.NoError(t, db.Create(&types.TenantInvitation{
		TenantID: 10, InviteeUserID: "u-4", Role: types.TenantRoleViewer,
		Status: types.TenantInvitationStatusPending, ExpiresAt: now.Add(-2 * time.Hour),
	}).Error)

	// Empty search pagination (4 active non-members).
	all, total, err := r.ListInvitationCandidates(ctx, types.InvitationCandidateQuery{TenantID: 10, Limit: 20})
	require.NoError(t, err)
	require.EqualValues(t, 4, total)
	require.Len(t, all, 4)

	pendingMap := map[string]bool{}
	for _, item := range all {
		pendingMap[item.UserID] = item.Pending
	}
	require.True(t, pendingMap["u-2"])
	require.False(t, pendingMap["u-4"]) // overdue pending is not flagged pending

	// Sweep expired and verify Create succeeds against PG partial unique index.
	swept, err := invRepo.SweepExpired(ctx, now)
	require.NoError(t, err)
	require.EqualValues(t, 1, swept)
	require.NoError(t, invRepo.Create(ctx, &types.TenantInvitation{
		TenantID: 10, InviteeUserID: "u-4", Role: types.TenantRoleAdmin,
		Status: types.TenantInvitationStatusPending, ExpiresAt: now.Add(24 * time.Hour),
	}))

	// Chinese XM / RJXM, OA account, RJGH employee no, partial email, literal LIKE wildcard.
	cases := []struct {
		kw     string
		wantID string
	}{
		{"陈明", "u-1"},
		{"小明", "u-1"},
		{"林静", "u-2"},
		{"jinglin", "u-2"},
		{"ALICE.OA", "u-1"},
		{"rj0099", "u-1"},
		{"en8822", "u-2"},
		{"carol_100%", "u-3"},
		{"%", "u-3"},
	}
	for _, tc := range cases {
		rows, gotTotal, searchErr := r.ListInvitationCandidates(
			ctx, types.InvitationCandidateQuery{TenantID: 10, Keyword: tc.kw, Limit: 10},
		)
		require.NoError(t, searchErr, "keyword=%q", tc.kw)
		require.EqualValues(t, 1, gotTotal, "keyword=%q", tc.kw)
		require.Equal(t, tc.wantID, rows[0].UserID, "keyword=%q", tc.kw)
	}
}

func TestInvitationCandidatesPostgres_ExplainAndPerformance(t *testing.T) {
	db := candidatePostgresDB(t)
	r := &userRepository{db: db}
	ctx := context.Background()

	require.NoError(t, db.Create(&types.Tenant{ID: 77, Name: "Scale PG Workspace", Status: "active"}).Error)

	const totalUsers = 3000
	now := time.Now().UTC()
	users := make([]types.User, 0, totalUsers)
	profiles := make([]map[string]any, 0, totalUsers)
	extIDs := make([]types.ExternalIdentity, 0, totalUsers)
	for i := 0; i < totalUsers; i++ {
		uid := fmt.Sprintf("pg-u-%04d", i)
		users = append(users, types.User{
			ID:           uid,
			Username:     fmt.Sprintf("oa_user_%04d", i),
			Email:        fmt.Sprintf("user_%04d@corp.test", i),
			PasswordHash: "hash",
			IsActive:     i%50 != 0,
			TenantID:     77,
		})
		profiles = append(profiles, map[string]any{
			"user_id":        uid,
			"real_name":      fmt.Sprintf("张伟%04d", i),
			"xm_name":        fmt.Sprintf("张伟%04d", i),
			"rj_name":        fmt.Sprintf("Wei%04d", i),
			"org_unit_id":    "ORG-1",
			"org_unit_code":  "C001",
			"org_unit_name":  "云计算研发部",
			"last_synced_at": now,
		})
		extIDs = append(extIDs, types.ExternalIdentity{
			ID:          uuid.NewString(),
			Provider:    "sourceid",
			Issuer:      "https://sid.scale.test",
			Subject:     "sub-" + uid,
			EmployeeNo:  fmt.Sprintf("GH%04d", i),
			UserID:      uid,
			LastLoginAt: now,
		})
	}
	require.NoError(t, db.CreateInBatches(&users, 500).Error)
	require.NoError(t, db.Table("user_enterprise_profiles").CreateInBatches(profiles, 500).Error)
	require.NoError(t, db.CreateInBatches(&extIDs, 500).Error)

	members := make([]types.TenantMember, 0, 100)
	for i := 0; i < 100; i++ {
		members = append(members, types.TenantMember{
			UserID:   fmt.Sprintf("pg-u-%04d", i),
			TenantID: 77,
			Role:     types.TenantRoleContributor,
			Status:   types.TenantMemberStatusActive,
			JoinedAt: now,
		})
	}
	require.NoError(t, db.CreateInBatches(&members, 100).Error)
	require.NoError(t, db.Exec("ANALYZE").Error)

	type benchCase struct {
		Name     string  `json:"name"`
		Keyword  string  `json:"keyword"`
		Limit    int     `json:"limit"`
		Total    int64   `json:"total"`
		Duration float64 `json:"duration_ms"`
		Plan     string  `json:"explain_analyze"`
	}
	benchCases := []struct {
		name  string
		kw    string
		limit int
	}{
		{"empty_page_size_8", "", 8},
		{"empty_page_size_20", "", 20},
		{"chinese_xm_search", "张伟1500", 8},
		{"oa_account_search", "oa_user_2048", 8},
		{"employee_no_rjgh_search", "GH2500", 8},
		{"partial_email_search", "2999@corp", 8},
	}

	var results []benchCase
	for _, bc := range benchCases {
		start := time.Now()
		rows, total, err := r.ListInvitationCandidates(ctx, types.InvitationCandidateQuery{
			TenantID: 77, Keyword: bc.kw, Offset: 0, Limit: bc.limit,
		})
		elapsedMs := float64(time.Since(start).Microseconds()) / 1000.0
		require.NoError(t, err)
		require.NotEmpty(t, rows, bc.name)
		require.Less(t, elapsedMs, 2000.0, "query %s too slow: %.2fms", bc.name, elapsedMs)

		sqlExplain, args := buildCandidateExplainSQL(77, bc.kw, bc.limit, now)
		var planLines []string
		require.NoError(t, db.Raw("EXPLAIN (ANALYZE, BUFFERS) "+sqlExplain, args...).Scan(&planLines).Error)
		planText := strings.Join(planLines, "\n")
		t.Logf("[%s] total=%d elapsed=%.2fms\n%s", bc.name, total, elapsedMs, planText)
		results = append(results, benchCase{
			Name: bc.name, Keyword: bc.kw, Limit: bc.limit,
			Total: total, Duration: elapsedMs, Plan: planText,
		})
	}

	if outPath := os.Getenv("INVITE_CANDIDATE_PG_EVIDENCE"); outPath != "" {
		require.NoError(t, os.MkdirAll(filepath.Dir(outPath), 0o755))
		payload, err := json.MarshalIndent(map[string]any{
			"total_seeded_users": totalUsers,
			"cases":              results,
		}, "", "  ")
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(outPath, payload, 0o644))
	}
}

func buildCandidateExplainSQL(tenantID uint64, keyword string, limit int, now time.Time) (string, []any) {
	sql := `SELECT u.id AS user_id, u.username AS username, u.email AS email,
 COALESCE(NULLIF(p.real_name, ''), p.xm_name, '') AS real_name, COALESCE(p.rj_name, '') AS rj_name,
 COALESCE(p.org_unit_name, '') AS department,
 COALESCE(
   (SELECT e.employee_no FROM external_identities e
     WHERE e.user_id = u.id AND e.provider = 'sourceid'
     ORDER BY e.last_login_at DESC, e.id ASC LIMIT 1),
   (SELECT s.employee_no FROM source_id_enrollments s
     WHERE s.user_id = u.id ORDER BY s.employee_no ASC LIMIT 1),
   '') AS employee_no,
 CASE WHEN EXISTS (SELECT 1 FROM tenant_invitations ti
   WHERE ti.tenant_id = ? AND ti.invitee_user_id = u.id AND ti.status = ?
     AND ti.deleted_at IS NULL AND (ti.expires_at IS NULL OR ti.expires_at > ?))
   THEN 1 ELSE 0 END AS pending
FROM users AS u
LEFT JOIN user_enterprise_profiles p ON p.user_id = u.id
WHERE u.deleted_at IS NULL AND u.is_active = true
 AND NOT EXISTS (SELECT 1 FROM tenant_members m
  WHERE m.user_id = u.id AND m.tenant_id = ? AND m.deleted_at IS NULL)`
	args := []any{tenantID, types.TenantInvitationStatusPending, now, tenantID}
	if kw := strings.TrimSpace(keyword); kw != "" {
		pattern := "%" + escapeLikeKeyword(kw) + "%"
		sql += ` AND (LOWER(u.username) LIKE LOWER(?) ESCAPE ?
 OR LOWER(u.email) LIKE LOWER(?) ESCAPE ?
 OR LOWER(p.real_name) LIKE LOWER(?) ESCAPE ?
 OR LOWER(p.xm_name) LIKE LOWER(?) ESCAPE ?
 OR LOWER(p.rj_name) LIKE LOWER(?) ESCAPE ?
 OR EXISTS (SELECT 1 FROM external_identities e WHERE e.user_id = u.id
   AND e.provider = 'sourceid' AND LOWER(e.employee_no) LIKE LOWER(?) ESCAPE ?)
 OR EXISTS (SELECT 1 FROM source_id_enrollments s WHERE s.user_id = u.id
   AND LOWER(s.employee_no) LIKE LOWER(?) ESCAPE ?))`
		args = append(args,
			pattern, likeEscapeChar,
			pattern, likeEscapeChar,
			pattern, likeEscapeChar,
			pattern, likeEscapeChar,
			pattern, likeEscapeChar,
			pattern, likeEscapeChar,
			pattern, likeEscapeChar,
		)
	}
	sql += ` ORDER BY u.username ASC, u.id ASC LIMIT ?`
	args = append(args, limit)
	return sql, args
}
