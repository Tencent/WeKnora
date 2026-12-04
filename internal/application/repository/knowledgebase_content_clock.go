package repository

import (
	"context"

	"gorm.io/gorm"
)

// The projection is part of the already-authorized KB read. No per-KB query or
// scan of document metadata is added. The clock lives outside publication rows.
func (r *knowledgeBaseRepository) contentClockQuery(ctx context.Context) *gorm.DB {
	query := r.db.WithContext(ctx)
	if r.contentClocks {
		return query.Select(`knowledge_bases.*,
(SELECT changed_at FROM knowledge_base_content_clocks clock
 WHERE clock.knowledge_base_id=knowledge_bases.id) AS content_updated_at`)
	}
	return query
}
