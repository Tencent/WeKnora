package repository

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
)

var (
	// ErrKBMemberNotFound signals that no active kb_members row matched. The
	// service maps it to the 404 member_not_found API contract.
	ErrKBMemberNotFound = errors.New("kb member not found")
	// ErrKBMemberExists signals that the user already has an active
	// membership on the KB (POST is not idempotent; PUT handles role changes).
	ErrKBMemberExists = errors.New("kb member already exists")
	// ErrKBMemberTenantMismatch signals a caller tried to persist a member row
	// whose tenant_id differs from the KB's tenant. A KB never moves between
	// tenants, so this is an internal invariant violation.
	ErrKBMemberTenantMismatch = errors.New("kb member tenant does not match knowledge base tenant")
)

// kbMemberRepository implements interfaces.KBMemberRepository.
type kbMemberRepository struct {
	db *gorm.DB
}

// NewKBMemberRepository creates the kb_members repository.
func NewKBMemberRepository(db *gorm.DB) interfaces.KBMemberRepository {
	return &kbMemberRepository{db: db}
}

// Create inserts a new active membership row. The service fills tenant_id from
// the authoritative KB row; a duplicate active row is reported as
// ErrKBMemberExists before the unique index turns it into a driver error.
func (r *kbMemberRepository) Create(ctx context.Context, member *types.KBMember) error {
	if member == nil {
		return errors.New("nil kb member")
	}
	if member.SubjectType == "" {
		member.SubjectType = types.KBMemberSubjectTypeUser
	}
	if member.CreatedAt.IsZero() {
		member.CreatedAt = time.Now().UTC()
	} else {
		member.CreatedAt = member.CreatedAt.UTC()
	}
	member.UpdatedAt = member.CreatedAt

	existing, err := r.Get(ctx, member.KBID, member.SubjectType, member.SubjectID)
	if err != nil {
		return err
	}
	if existing != nil {
		return ErrKBMemberExists
	}
	return r.db.WithContext(ctx).Create(member).Error
}

// Get returns the active membership for (kbID, subjectType, subjectID), or
// (nil, nil) when no such row exists.
func (r *kbMemberRepository) Get(
	ctx context.Context, kbID, subjectType, subjectID string,
) (*types.KBMember, error) {
	if subjectType == "" {
		subjectType = types.KBMemberSubjectTypeUser
	}
	var member types.KBMember
	err := r.db.WithContext(ctx).
		Where("kb_id = ? AND subject_type = ? AND subject_id = ?", kbID, subjectType, subjectID).
		First(&member).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &member, nil
}

// GetByID returns the active membership with the given primary key.
func (r *kbMemberRepository) GetByID(ctx context.Context, id uint64) (*types.KBMember, error) {
	var member types.KBMember
	err := r.db.WithContext(ctx).Where("id = ?", id).First(&member).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrKBMemberNotFound
		}
		return nil, err
	}
	return &member, nil
}

// kbMemberSearchFilter narrows a kb_members query to one KB and, when search
// is set, to subjects whose user email/username matches case-insensitively.
// The subquery keeps the list query on the kb_members indexes while still
// supporting the management UI's search box.
func kbMemberSearchFilter(q *gorm.DB, kbID, search string) *gorm.DB {
	q = q.Where("kb_id = ?", kbID)
	search = strings.TrimSpace(search)
	if search == "" {
		return q
	}
	pattern := "%" + strings.ToLower(search) + "%"
	return q.Where(
		"subject_type = ? AND subject_id IN (SELECT id FROM users WHERE deleted_at IS NULL"+
			" AND (LOWER(email) LIKE ? OR LOWER(username) LIKE ?))",
		types.KBMemberSubjectTypeUser, pattern, pattern,
	)
}

// ListByKB returns one page of active memberships ordered by created_at ASC,
// id ASC (stable pagination; newest members appended at the end).
func (r *kbMemberRepository) ListByKB(
	ctx context.Context, kbID, search string, offset, limit int,
) ([]*types.KBMember, error) {
	if limit <= 0 {
		return []*types.KBMember{}, nil
	}
	q := kbMemberSearchFilter(r.db.WithContext(ctx).Model(&types.KBMember{}), kbID, search)
	var members []*types.KBMember
	if err := q.Order("created_at ASC, id ASC").Offset(offset).Limit(limit).Find(&members).Error; err != nil {
		return nil, err
	}
	return members, nil
}

// CountByKB counts active memberships under the same search filter as
// ListByKB.
func (r *kbMemberRepository) CountByKB(ctx context.Context, kbID, search string) (int64, error) {
	q := kbMemberSearchFilter(r.db.WithContext(ctx).Model(&types.KBMember{}), kbID, search)
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return 0, err
	}
	return total, nil
}

// ListActiveByKB returns every active membership of one KB in stable order.
func (r *kbMemberRepository) ListActiveByKB(ctx context.Context, kbID string) ([]*types.KBMember, error) {
	var members []*types.KBMember
	err := r.db.WithContext(ctx).
		Where("kb_id = ?", kbID).
		Order("created_at ASC, id ASC").
		Find(&members).Error
	if err != nil {
		return nil, err
	}
	return members, nil
}

// UpdateRole changes the stored role of an active membership.
func (r *kbMemberRepository) UpdateRole(ctx context.Context, id uint64, role types.OrgMemberRole) error {
	result := r.db.WithContext(ctx).
		Model(&types.KBMember{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{"role": role, "updated_at": time.Now().UTC()})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrKBMemberNotFound
	}
	return nil
}

// SoftDelete soft-deletes an active membership, keeping the historical row.
func (r *kbMemberRepository) SoftDelete(ctx context.Context, id uint64) error {
	result := r.db.WithContext(ctx).Where("id = ?", id).Delete(&types.KBMember{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrKBMemberNotFound
	}
	return nil
}

// ListMemberKBIDs returns the distinct KB IDs the user actively belongs to in
// the tenant. This is a single index lookup on (tenant_id, subject_type,
// subject_id) and requires no knowledge_bases join.
func (r *kbMemberRepository) ListMemberKBIDs(ctx context.Context, tenantID uint64, userID string) ([]string, error) {
	if tenantID == 0 || userID == "" {
		return nil, nil
	}
	var kbIDs []string
	err := r.db.WithContext(ctx).
		Model(&types.KBMember{}).
		Where("tenant_id = ? AND subject_type = ? AND subject_id = ?",
			tenantID, types.KBMemberSubjectTypeUser, userID).
		Distinct().
		Order("kb_id ASC").
		Pluck("kb_id", &kbIDs).Error
	if err != nil {
		return nil, err
	}
	return kbIDs, nil
}

// CloneMembers snapshots the active members of sourceKBID onto targetKBID.
//
// The target KB defines the tenant of every inserted row; a source member that
// already has an active row on the target is skipped so a retried copy task is
// idempotent (design §2.3, P0-3). Rows are copied one by one because the copy
// volume is bounded by the member list and dialect-level INSERT ... SELECT
// with per-row timestamps would add dialect differences for no benefit.
func (r *kbMemberRepository) CloneMembers(
	ctx context.Context, sourceKBID, targetKBID string, tenantID uint64, createdBy string,
) (int, error) {
	if sourceKBID == "" || targetKBID == "" || tenantID == 0 {
		return 0, errors.New("clone kb members: source/target/tenant must be set")
	}
	if sourceKBID == targetKBID {
		return 0, errors.New("clone kb members: source and target must differ")
	}
	inserted := 0
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var source []*types.KBMember
		if err := tx.Where("kb_id = ?", sourceKBID).Order("created_at ASC, id ASC").Find(&source).Error; err != nil {
			return err
		}
		for _, member := range source {
			var existing int64
			if err := tx.Model(&types.KBMember{}).
				Where("kb_id = ? AND subject_type = ? AND subject_id = ?",
					targetKBID, member.SubjectType, member.SubjectID).
				Count(&existing).Error; err != nil {
				return err
			}
			if existing > 0 {
				continue
			}
			now := time.Now().UTC()
			clone := &types.KBMember{
				TenantID:    tenantID,
				KBID:        targetKBID,
				SubjectType: member.SubjectType,
				SubjectID:   member.SubjectID,
				Role:        member.Role,
				CreatedBy:   createdBy,
				CreatedAt:   now,
				UpdatedAt:   now,
			}
			if err := tx.Create(clone).Error; err != nil {
				return err
			}
			inserted++
		}
		return nil
	})
	return inserted, err
}
