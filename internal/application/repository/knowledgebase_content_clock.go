package repository

import (
	"context"

	"gorm.io/gorm"
)

// Project timestamps in the existing authorized KB query. A known content event
// wins; historical rows fall back to the latest live document addition with an
// explicit provenance marker. Personal staging conveys no publication grant.
func (r *knowledgeBaseRepository) contentClockQuery(ctx context.Context) *gorm.DB {
	query := r.db.WithContext(ctx)
	clock := "NULL"
	if r.contentClocks {
		clock = `(SELECT changed_at FROM knowledge_base_content_clocks clock
   WHERE clock.knowledge_base_id=knowledge_bases.id)`
	}
	added := "NULL"
	if r.contentDocuments {
		visible := "COALESCE(k.channel,'')<>'feishu_personal'"
		if r.contentEntries {
			visible = "(" + visible + ` OR EXISTS(SELECT 1 FROM knowledge_content_clocks publication
   WHERE publication.entry_id='personal:'||k.id AND publication.removed=false))`
		}
		added = `(SELECT k.created_at FROM knowledges k
   WHERE k.knowledge_base_id=knowledge_bases.id AND k.tenant_id=knowledge_bases.tenant_id
   AND k.deleted_at IS NULL AND ` + visible + `
   ORDER BY k.created_at DESC LIMIT 1)`
	}
	if r.contentClocks || r.contentDocuments {
		return query.Select(`knowledge_bases.*, ` + clock + ` AS content_updated_at,
   ` + added + ` AS latest_document_added_at`)
	}
	return query
}
