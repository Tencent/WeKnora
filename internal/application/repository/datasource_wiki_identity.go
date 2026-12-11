package repository

import (
	"context"
	"errors"
	"regexp"

	"github.com/Tencent/WeKnora/internal/types"
)

var wikiHistoryTokenPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// ListWikiIdentityHistory reads identity metadata only. A cursor can lose an
// alias during an old scope edit; losing the cursor must not rekey published
// knowledge or leave an existing duplicate serving an obsolete version.
func (r *DataSourceRepository) ListWikiIdentityHistory(ctx context.Context, tenant uint64, kb, source string) ([]types.WikiPublishedIdentity, error) {
	if tenant == 0 || kb == "" || source == "" {
		return nil, errors.New("invalid Wiki identity scope")
	}
	var rows []types.WikiPublishedIdentity
	if err := r.db.WithContext(ctx).Table("knowledges").Select(
		"metadata->>'external_id' AS external_id, metadata->>'source_resource_id' AS resource_id, "+
			"metadata->>'obj_type' AS obj_type, metadata->>'obj_token' AS obj_token").
		Where("tenant_id=? AND knowledge_base_id=? AND deleted_at IS NULL AND parse_status=?", tenant, kb, types.ParseStatusCompleted).
		Where("metadata->>'datasource_id'=?", source).Order("id").Scan(&rows).Error; err != nil {
		return nil, err
	}
	var out []types.WikiPublishedIdentity
	seen := map[string]bool{}
	for _, meta := range rows {
		if meta.ObjType == "" || meta.ObjToken == "" || !wikiHistoryTokenPattern.MatchString(meta.ExternalID) || seen[meta.ExternalID] {
			continue // Attachment sub-items and reference-link identities are not Wiki nodes.
		}
		seen[meta.ExternalID] = true
		out = append(out, meta)
	}
	return out, nil
}
