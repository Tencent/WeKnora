package repository

import (
	"context"
	"fmt"
	"slices"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

// UpdateRebuiltLinks updates only derived links under the existing provenance,
// recovery and row-snapshot guards. Incoming sources are checked after locking
// the target so a stale graph cannot recreate a concurrently removed backlink.
func (r *wikiPageRepository) UpdateRebuiltLinks(
	ctx context.Context,
	before, after *types.WikiPage,
	dependencies map[string]*types.WikiPage,
) error {
	if before == nil || after == nil || before.ID != after.ID ||
		before.KnowledgeBaseID != after.KnowledgeBaseID || before.TenantID != after.TenantID {
		return fmt.Errorf("wiki link rebuild requires matching page snapshots")
	}
	proposed := *after
	proposed.ReadETag, proposed.ReadBodyETag = before.ReadETag, before.ReadBodyETag
	err := r.guardedWikiWrite(ctx, &proposed, false, func(tx *gorm.DB) error {
		var current types.WikiPage
		if err := tx.Where("id=?", before.ID).First(&current).Error; err != nil {
			return err
		}
		// Generation writes may normally merge concurrent incoming links. A
		// whole incoming-set rebuild needs the stricter original graph snapshot.
		if current.ReadETag != before.ReadETag {
			return ErrWikiPageConflict
		}
		if err := verifyRebuiltLinkSources(tx, before, dependencies); err != nil {
			return err
		}
		result := tx.Model(&current).Updates(map[string]interface{}{
			"in_links": after.InLinks, "out_links": after.OutLinks, "updated_at": after.UpdatedAt,
		})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrWikiPageConflict
		}
		return nil
	})
	if err == nil {
		after.ReadETag, after.ReadBodyETag = proposed.ReadETag, proposed.ReadBodyETag
	}
	return err
}

func verifyRebuiltLinkSources(tx *gorm.DB, page *types.WikiPage, expected map[string]*types.WikiPage) error {
	slugs := make([]string, 0, len(expected))
	for slug := range expected {
		slugs = append(slugs, slug)
	}
	slices.Sort(slugs)
	// Full canonical rows retain the existing source-proof read checks. Limit
	// each allocation; a popular target must not load every source body at once.
	const batchSize = 32
	for start := 0; start < len(slugs); start += batchSize {
		batch := slugs[start:min(start+batchSize, len(slugs))]
		var current []*types.WikiPage
		if err := tx.Where("knowledge_base_id=? AND tenant_id=? AND slug IN ? AND status <> ?",
			page.KnowledgeBaseID, page.TenantID, batch, types.WikiPageStatusArchived).Find(&current).Error; err != nil {
			return err
		}
		found := make(map[string]*types.WikiPage, len(current))
		for _, source := range current {
			found[source.Slug] = source
		}
		for _, slug := range batch {
			before, after := expected[slug], found[slug]
			if before == nil && after == nil {
				continue
			}
			// OutLinks can have been corrected earlier in this same rebuild;
			// topology depends on the original body, identity, status and version.
			if before == nil || after == nil || before.ID != after.ID || before.Version != after.Version ||
				before.Content != after.Content || before.Status != after.Status {
				return ErrWikiPageConflict
			}
		}
	}
	return nil
}
