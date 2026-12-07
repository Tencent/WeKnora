package repository

import (
	"context"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
)

var _ interfaces.InvitationCandidateRepository = (*userRepository)(nil)

// ListInvitationCandidates returns registered, active, not-yet-member accounts
// for the inviting workspace, ordered by (username, id) for stable paging.
//
// It reuses the keyword semantics of ListUsers/ListEnterpriseUsers (escaped
// LIKE, case-insensitive, username/email/work number) and adds the already
// persisted OA names (user_enterprise_profiles.real_name/xm_name/rj_name).
// No schema change is needed. Accounts that are disabled, soft-deleted, or
// already hold any live membership row in the workspace are excluded;
// accounts with a pending per-user invitation are returned flagged Pending.
//
// The query is portable across PostgreSQL and SQLite (no ILIKE).
func (r *userRepository) ListInvitationCandidates(
	ctx context.Context,
	q types.InvitationCandidateQuery,
) ([]types.InvitationCandidateRow, int64, error) {
	rows := []types.InvitationCandidateRow{}
	base := r.db.WithContext(ctx).
		Table("users AS u").
		Joins("LEFT JOIN user_enterprise_profiles p ON p.user_id = u.id").
		Where("u.deleted_at IS NULL").
		Where("u.is_active = ?", true).
		Where(`NOT EXISTS (SELECT 1 FROM tenant_members m
 WHERE m.user_id = u.id AND m.tenant_id = ? AND m.deleted_at IS NULL)`, q.TenantID)

	if kw := strings.TrimSpace(q.Keyword); kw != "" {
		pattern := "%" + escapeLikeKeyword(kw) + "%"
		base = base.Where(`(LOWER(u.username) LIKE LOWER(?) ESCAPE ?
 OR LOWER(u.email) LIKE LOWER(?) ESCAPE ?
 OR LOWER(p.real_name) LIKE LOWER(?) ESCAPE ?
 OR LOWER(p.xm_name) LIKE LOWER(?) ESCAPE ?
 OR LOWER(p.rj_name) LIKE LOWER(?) ESCAPE ?
 OR EXISTS (SELECT 1 FROM external_identities e WHERE e.user_id = u.id
   AND e.provider = 'sourceid' AND LOWER(e.employee_no) LIKE LOWER(?) ESCAPE ?)
 OR EXISTS (SELECT 1 FROM source_id_enrollments s WHERE s.user_id = u.id
   AND LOWER(s.employee_no) LIKE LOWER(?) ESCAPE ?))`,
			pattern, likeEscapeChar,
			pattern, likeEscapeChar,
			pattern, likeEscapeChar,
			pattern, likeEscapeChar,
			pattern, likeEscapeChar,
			pattern, likeEscapeChar,
			pattern, likeEscapeChar)
	}

	var total int64
	if err := base.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if total == 0 {
		return rows, 0, nil
	}

	offset := q.Offset
	if offset < 0 {
		offset = 0
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 20
	}
	err := base.Session(&gorm.Session{}).Select(`u.id AS user_id, u.username AS username, u.email AS email,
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
   THEN 1 ELSE 0 END AS pending`, q.TenantID, types.TenantInvitationStatusPending, time.Now().UTC()).
		Order("u.username ASC, u.id ASC").
		Offset(offset).Limit(limit).
		Scan(&rows).Error
	if err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}
