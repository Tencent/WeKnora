package store

import (
	"context"
)

// LegacyFilesUnrestricted gates unscoped legacy file URLs when historical
// provenance cannot be established. Orphan policies also keep the gate shut.
func (s *Store) LegacyFilesUnrestricted(ctx context.Context, tenant int64) (bool, error) {
	if s == nil || s.db == nil || ctx == nil || tenant <= 0 {
		return false, ErrInvalid
	}
	if IsNativeSQLite(s.db) {
		return true, nil
	}
	var blocked bool
	err := s.db.WithContext(ctx).Raw(`
SELECT EXISTS (
 SELECT 1 FROM knowledges WHERE tenant_id = ? AND acl_protected = TRUE
 UNION ALL
 SELECT 1 FROM acl_document_policies WHERE tenant_id = ? AND (mode <> 'inherit' OR status <> 'active')
)`, tenant, tenant).Scan(&blocked).Error
	if err != nil {
		return false, err
	}
	return !blocked, nil
}
