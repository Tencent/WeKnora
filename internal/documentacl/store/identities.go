package store

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	"gorm.io/gorm"
)

// IdentityMapping links a tenant user to an external identity and records its verification status.
type IdentityMapping struct {
	ID                  string     `json:"id"`
	TenantID            int64      `json:"-"`
	UserID              string     `json:"user_id"`
	IdentityNamespace   string     `json:"identity_namespace"`
	ExternalSubjectType string     `json:"external_subject_type"`
	ExternalSubjectID   string     `json:"external_subject_id"`
	Status              string     `json:"status"`
	VerifiedAt          *time.Time `json:"verified_at"`
	ExpiresAt           *time.Time `json:"expires_at"`
}

// IdentityAuditWriter records a mapping change in the caller's transaction.
type IdentityAuditWriter func(*gorm.DB, IdentityMapping) error

// ListIdentityMappings pages through the external mappings for one user in a tenant.
func (s *Store) ListIdentityMappings(
	ctx context.Context,
	tenant int64,
	userID string,
	page, size int,
) ([]IdentityMapping, bool, error) {
	if !validDocument(tenant, userID) || page < 1 || page > 1000000 || size < 1 || size > 100 {
		return nil, false, ErrInvalid
	}
	rows := make([]IdentityMapping, 0)
	err := s.db.WithContext(ctx).Table("acl_external_identities").
		Where("tenant_id=? AND user_id=?", tenant, userID).
		Order("created_at DESC, id DESC").Offset((page - 1) * size).Limit(size + 1).Find(&rows).Error
	if err != nil {
		return nil, false, err
	}
	if len(rows) > size {
		return rows[:size], true, nil
	}
	return rows, false, nil
}

// RegisterIdentityMapping persists and audits a verified external identity mapping.
func (s *Store) RegisterIdentityMapping(
	ctx context.Context,
	mapping IdentityMapping,
	audit IdentityAuditWriter,
) (IdentityMapping, error) {
	now := time.Now().UTC()
	validText := func(value string) bool {
		return value != "" && len(value) <= 255 && strings.TrimSpace(value) == value
	}
	if !validDocument(mapping.TenantID, mapping.UserID) || !validText(mapping.IdentityNamespace) ||
		!validText(mapping.ExternalSubjectID) || audit == nil ||
		(mapping.ExpiresAt != nil && !now.Before(*mapping.ExpiresAt)) {
		return IdentityMapping{}, ErrInvalid
	}
	switch mapping.ExternalSubjectType {
	case "user", "group", "org":
	default:
		return IdentityMapping{}, ErrInvalid
	}

	var saved IdentityMapping
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Register only for an active member of the mapping workspace. The
		// share graph does not establish membership in that workspace.
		var member struct{ ID uint64 }
		result := tx.Raw(`SELECT tm.id FROM tenant_members tm JOIN users u ON u.id=tm.user_id
			WHERE tm.tenant_id=? AND tm.user_id=? AND tm.status='active' AND tm.deleted_at IS `+
			`NULL AND u.deleted_at IS NULL
			FOR SHARE OF tm, u`, mapping.TenantID, mapping.UserID).Scan(&member)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrNotFound
		}
		result = tx.Raw(`INSERT INTO acl_external_identities
			(tenant_id,user_id,identity_namespace,external_subject_type,external_subject_id,status,`+
			`verified_at,expires_at)
			VALUES (?,?,?,?,?,'active',?,?)
			ON CONFLICT (tenant_id,user_id,identity_namespace,external_subject_type,external_subject_id) DO NOTHING
			RETURNING *`, mapping.TenantID, mapping.UserID, mapping.IdentityNamespace, mapping.ExternalSubjectType,
			mapping.ExternalSubjectID, now, mapping.ExpiresAt).Scan(&saved)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrConflict
		}
		return audit(tx, saved)
	})
	if err != nil {
		return IdentityMapping{}, err
	}
	return saved, nil
}

// RevokeIdentityMapping marks an external identity mapping revoked and audits the operation.
func (s *Store) RevokeIdentityMapping(ctx context.Context, tenant int64, id string, audit IdentityAuditWriter) error {
	if !validDocument(tenant, id) || audit == nil {
		return ErrInvalid
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var revoked IdentityMapping
		result := tx.Raw(`UPDATE acl_external_identities SET status='revoked', updated_at=now()
			WHERE tenant_id=? AND id=? AND status='active' RETURNING *`, tenant, id).Scan(&revoked)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrNotFound
		}
		return audit(tx, revoked)
	})
}

// ListExternalSubjects returns distinct eligible subjects, not the users they
// are mapped to. Scope, validity and deduplication apply before pagination.
func (s *Store) ListExternalSubjects(
	ctx context.Context,
	tenant int64,
	kind policy.SubjectType,
	query string,
	page, size int,
) ([]policy.Subject, bool, error) {
	if tenant <= 0 || tenant > math.MaxInt32 || len(query) > 200 || page < 1 || page > 1000000 || size < 1 ||
		size > 100 {
		return nil, false, ErrInvalid
	}
	switch kind {
	case policy.ExternalUser, policy.ExternalGroup, policy.ExternalOrg:
	default:
		return nil, false, ErrInvalid
	}
	var subjects []policy.Subject
	db := s.db.WithContext(ctx).Table("acl_external_identities AS i").
		Select("DISTINCT i.external_subject_id AS id, i.identity_namespace AS namespace").
		Where("i.tenant_id=? AND i.external_subject_type=? AND i.status='active'", tenant, strings.TrimPrefix(string(
			kind,
		), "external_")).
		Where("i.verified_at <= CURRENT_TIMESTAMP AND (i.expires_at IS NULL OR i.expires_at > CURRENT_TIMESTAMP)").
		Where(`EXISTS (SELECT 1 FROM tenant_members tm JOIN users u ON u.id=tm.user_id
			WHERE tm.tenant_id=i.tenant_id AND tm.user_id=i.user_id AND tm.status='active'
			AND tm.deleted_at IS NULL AND u.deleted_at IS NULL)`)
	if query != "" {
		db = db.Where(
			"strpos(lower(i.identity_namespace),lower(?)) > 0 OR strpos(lower(i.external_subject_id),lower(?)) > 0",
			query,
			query,
		)
	}
	if err := db.Order("namespace, id").Offset((page - 1) * size).Limit(size + 1).Scan(&subjects).Error; err != nil {
		return nil, false, err
	}
	for i := range subjects {
		subjects[i].Type = kind
	}
	if len(subjects) > size {
		return subjects[:size], true, nil
	}
	return subjects, false, nil
}
