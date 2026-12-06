package repository

import (
	"context"
	"fmt"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

// ReplaceKnowledge keeps the previous row live if inserting its replacement
// fails. No file, index, queue or other remote operation runs in this transaction.
func (r *knowledgeRepository) ReplaceKnowledge(
	ctx context.Context, before, after *types.Knowledge, tagIDs []string,
) error {
	if before == nil || after == nil || before.ID == "" || after.ID == "" || before.ID == after.ID ||
		before.TenantID != after.TenantID || before.KnowledgeBaseID != after.KnowledgeBaseID {
		return fmt.Errorf("invalid knowledge replacement")
	}
	metadata, canonical, err := notionCanonicalMetadata(after)
	if err != nil {
		return err
	}
	_, wasCanonical, err := notionCanonicalMetadata(before)
	if err != nil || (wasCanonical && !canonical) {
		return fmt.Errorf("invalid Notion attachment replacement")
	}
	if canonical {
		old := before.GetMetadata()
		if old["external_id"] != metadata["external_id"] {
			assignment := metadata[types.MetaKeyNotionIdentityAssignment]
			if !validNotionLegacySnapshot(before, metadata[types.MetaKeyNotionPageID], metadata["datasource_id"]) ||
				metadata[types.MetaKeyLegacyExternalID] != old["external_id"] ||
				metadata[types.MetaKeyNotionAttachmentSnapshotComplete] != "true" ||
				(assignment != "payload_match" && assignment != "filename_fallback") {
				return fmt.Errorf("invalid Notion attachment migration")
			}
		} else if !wasCanonical || old["datasource_id"] != metadata["datasource_id"] ||
			old[types.MetaKeyNotionPageID] != metadata[types.MetaKeyNotionPageID] ||
			old[types.MetaKeyNotionBlockID] != metadata[types.MetaKeyNotionBlockID] {
			return fmt.Errorf("notion attachment identity changed")
		}
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if canonical {
			if err := lockNotionKnowledgeScope(tx, after, metadata["datasource_id"]); err != nil {
				return err
			}
			if err := checkNotionCanonicalAvailable(tx, after, before.ID); err != nil {
				return err
			}
			if err := notionSnapshotDelete(tx, before); err != nil {
				return err
			}
		} else {
			// The primary-key lookup locks only the source row. Comparing the snapshot
			// prevents a second sync from replacing a row another writer has retired
			// or changed while this sync was preparing its replacement.
			result := tx.Where("id = ? AND tenant_id = ? AND knowledge_base_id = ? AND updated_at = ?",
				before.ID, before.TenantID, before.KnowledgeBaseID, before.UpdatedAt).
				Delete(&types.Knowledge{})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return fmt.Errorf("knowledge changed during replacement: %s", before.ID)
			}
		}
		repo := &knowledgeRepository{db: tx}
		if err := repo.createKnowledge(ctx, after); err != nil {
			return err
		}
		if len(tagIDs) > 0 {
			return repo.SetKnowledgeTags(ctx, after.ID, tagIDs)
		}
		return nil
	})
}
