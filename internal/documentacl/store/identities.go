package store

import (
	"context"
	"math"
	"strings"

	"github.com/Tencent/WeKnora/internal/documentacl/policy"
)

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
