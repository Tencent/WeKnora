package store

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/documentacl/policy"
)

// Summary is internal. Creator IDs are used only to decide which controls to
// display, never returned with document metadata.
type Summary struct {
	ID            string
	Mode          policy.Mode
	Status        policy.Status
	ExpiresAt     *time.Time
	CreatorID     string
	BaseCreatorID string
	Protected     bool
}

// Summaries fetches metadata for a page of already-authorized documents.
func (s *Store) Summaries(ctx context.Context, tenant int64, kb string, ids []string) (map[string]Summary, error) {
	if s == nil || s.db == nil || tenant <= 0 || kb == "" {
		return nil, ErrInvalid
	}
	out := make(map[string]Summary, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	var rows []Summary
	err := s.db.WithContext(ctx).Raw(`
SELECT k.id, k.acl_protected AS protected, COALESCE(p.mode,'inherit') AS mode,
       COALESCE(p.status,'active') AS status, p.expires_at,
       COALESCE(c.user_id,'') AS creator_id, COALESCE(b.creator_id,'') AS base_creator_id
FROM knowledges k JOIN knowledge_bases b ON b.id=k.knowledge_base_id AND b.tenant_id=k.tenant_id
LEFT JOIN acl_document_policies p ON p.tenant_id=k.tenant_id AND p.knowledge_id=k.id
LEFT JOIN acl_document_creators c ON c.tenant_id=k.tenant_id AND c.knowledge_id=k.id
WHERE k.tenant_id=? AND k.knowledge_base_id=? AND k.id IN ? AND k.deleted_at IS NULL AND `+
		`b.deleted_at IS NULL`, tenant, kb, ids).
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if r.Protected != (r.Mode != policy.Inherit) {
			return nil, ErrPolicyInconsistent
		}
		out[r.ID] = r
	}
	if len(out) != len(ids) {
		return nil, ErrNotFound
	}
	return out, nil
}

// RestrictedReference is a management record. Never include a title, path,
// snippet or grant identities here: policy managers may have no read access.
type RestrictedReference struct {
	ID         string    `json:"id"`
	UpdatedAt  time.Time `json:"updated_at"`
	GrantCount int64     `json:"grant_count"`
}

// RestrictedReferences lists only policies the caller can manage in this knowledge base.
func (s *Store) RestrictedReferences(
	ctx context.Context, tenant int64, kb, actor string, admin bool, page int,
) ([]RestrictedReference, bool, error) {
	const size = 30
	if s == nil || s.db == nil || tenant <= 0 || kb == "" || actor == "" || page < 1 || page > 1000000 {
		return nil, false, ErrInvalid
	}
	// Recheck the KB and document creator relationship before pagination.
	rows := make([]RestrictedReference, 0, size+1)
	err := s.db.WithContext(ctx).Raw(`
SELECT k.id, p.updated_at,
       (SELECT COUNT(*) FROM acl_document_grants g WHERE g.tenant_id=k.tenant_id AND g.knowledge_id=k.id) AS grant_count
FROM knowledges k
JOIN knowledge_bases b ON b.id=k.knowledge_base_id AND b.tenant_id=k.tenant_id
JOIN acl_document_policies p ON p.tenant_id=k.tenant_id AND p.knowledge_id=k.id
LEFT JOIN acl_document_creators c ON c.tenant_id=k.tenant_id AND c.knowledge_id=k.id
WHERE k.tenant_id=? AND k.knowledge_base_id=? AND k.deleted_at IS NULL AND b.deleted_at IS NULL
  AND k.acl_protected AND p.mode='restricted' AND (? OR (b.creator_id=? AND c.user_id=?))
ORDER BY p.updated_at DESC, k.id LIMIT ? OFFSET ?`,
		tenant, kb, admin, actor, actor, size+1, (page-1)*size,
	).Scan(&rows).Error
	if err != nil {
		return nil, false, err
	}
	if len(rows) > size {
		return rows[:size], true, nil
	}
	return rows, false, nil
}
