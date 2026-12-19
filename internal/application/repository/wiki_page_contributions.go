package repository

import (
	"context"
	"slices"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Called with the source claims, page receipts and existing page locked.
// Only the affected source rows are read, even on a very large hub.
func prepareWikiContributions(
	tx *gorm.DB, page *types.WikiPage, claims []types.WikiProgressClaim, changes []types.WikiPageContribution,
) error {
	owners := make(map[string]string, len(claims))
	for _, claim := range claims {
		owners[claim.KnowledgeID] = claim.Op
	}
	ids := make([]string, 0, len(changes))
	for _, change := range changes {
		op, ok := owners[change.KnowledgeID]
		if !ok || change.KnowledgeID == "" || (change.Content != "" && op != wikiProgressIngestOp) {
			return types.ErrWikiProgressClaimLost
		}
		ids = append(ids, change.KnowledgeID)
		delete(owners, change.KnowledgeID)
	}
	if len(owners) != 0 {
		return types.ErrWikiProgressIncomplete
	}
	var old []types.WikiPageContribution
	query := tx.Select("chunk_refs").Where("page_id = ? AND knowledge_id IN ?", page.ID, ids)
	if err := query.Find(&old).Error; err != nil {
		return err
	}
	// Each physical chunk belongs to one source. Preserve all other chunk IDs,
	// including those in legacy pages with no per-source attribution.
	removed := make(map[string]bool)
	for _, c := range old {
		for _, id := range c.ChunkRefs {
			removed[id] = true
		}
	}
	chunks := slices.DeleteFunc(slices.Clone(page.ChunkRefs), func(id string) bool { return removed[id] })
	seen := make(map[string]bool, len(chunks))
	for _, id := range chunks {
		seen[id] = true
	}
	for _, c := range changes {
		for _, id := range c.ChunkRefs {
			if id != "" && !seen[id] {
				chunks = append(chunks, id)
				seen[id] = true
			}
		}
	}
	page.ChunkRefs = chunks
	return nil
}

func writeWikiContributions(tx *gorm.DB, pageID string, changes []types.WikiPageContribution) error {
	var purge []string
	var rows []types.WikiPageContribution
	for _, c := range changes {
		if c.Content == "" {
			purge = append(purge, c.KnowledgeID)
			continue
		}
		c.PageID = pageID
		rows = append(rows, c)
	}
	if len(purge) > 0 {
		err := tx.Where("page_id = ? AND knowledge_id IN ?", pageID, purge).Delete(&types.WikiPageContribution{}).Error
		if err != nil {
			return err
		}
	}
	if len(rows) == 0 {
		return nil
	}
	return tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "page_id"}, {Name: "knowledge_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"content", "chunk_refs"}),
	}).Create(&rows).Error
}

// A removed source stops displaying even if its queued retract is still waiting.
func (r *wikiPageRepository) ListPageContributions(
	ctx context.Context, page *types.WikiPage,
) ([]types.WikiPageContribution, error) {
	type contributionRow struct {
		KnowledgeID string
		Title       string
		Content     string
	}
	var scanned []contributionRow
	err := r.db.WithContext(ctx).Table("wiki_page_contributions AS c").
		Select("c.knowledge_id, COALESCE(NULLIF(k.title, ''), k.file_name, '') AS title, c.content").
		Joins("JOIN wiki_pages p ON p.id=c.page_id").
		Joins("JOIN knowledges k ON k.id=c.knowledge_id AND k.tenant_id=p.tenant_id "+
			"AND k.knowledge_base_id=p.knowledge_base_id AND k.deleted_at IS NULL").
		Where("p.id=? AND p.tenant_id=? AND p.knowledge_base_id=? AND p.deleted_at IS NULL",
			page.ID, page.TenantID, page.KnowledgeBaseID).
		Order("c.knowledge_id ASC").Scan(&scanned).Error
	if err != nil {
		return nil, err
	}
	live := make(map[string]bool, len(page.SourceRefs))
	for _, ref := range page.SourceRefs {
		live[types.WikiSourceKnowledgeID(ref)] = true
	}
	rows := make([]types.WikiPageContribution, 0, len(scanned))
	for _, row := range scanned {
		if !live[row.KnowledgeID] {
			continue
		}
		rows = append(rows, types.WikiPageContribution{
			KnowledgeID: row.KnowledgeID,
			Title:       row.Title,
			Content:     row.Content,
		})
	}
	return rows, nil
}
