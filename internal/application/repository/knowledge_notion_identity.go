package repository

import (
	"context"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Legacy rows have no block metadata. Canonical attachment writes must carry
// their complete identity so malformed new keys cannot bypass serialization.
func notionCanonicalMetadata(knowledge *types.Knowledge) (map[string]string, bool, error) {
	if knowledge == nil {
		return nil, false, nil
	}
	metadata := knowledge.GetMetadata()
	page, block := metadata[types.MetaKeyNotionPageID], metadata[types.MetaKeyNotionBlockID]
	external := metadata["external_id"]
	separator := strings.IndexAny(external, ":#")
	canonicalKey := separator >= 0 && strings.HasPrefix(external[separator:], "#file#")
	for _, parent := range []string{page, metadata["source_resource_id"]} {
		canonicalKey = canonicalKey || parent != "" && strings.HasPrefix(external, parent+"#file#")
	}
	// A marker after the legacy ':' belongs to the raw filename, not the
	// canonical namespace. Known parent IDs also identify malformed new keys.
	canonical := block != "" ||
		((knowledge.Channel == types.ChannelNotion || metadata["channel"] == types.ChannelNotion) &&
			canonicalKey)
	if !canonical {
		return metadata, false, nil
	}
	if knowledge.ID == "" || knowledge.TenantID == 0 || knowledge.KnowledgeBaseID == "" ||
		knowledge.Type != "file" || knowledge.Channel != types.ChannelNotion ||
		metadata["channel"] != types.ChannelNotion || metadata["object_type"] != "attachment" ||
		metadata["datasource_id"] == "" || page == "" || block == "" ||
		strings.ContainsAny(page+block, "#") || metadata["source_resource_id"] != page ||
		metadata["external_id"] != types.SubtreeChildID(page, "file", block) {
		return nil, false, fmt.Errorf("invalid Notion attachment identity")
	}
	return metadata, true, nil
}

func validNotionLegacySnapshot(knowledge *types.Knowledge, page, dataSourceID string) bool {
	metadata := knowledge.GetMetadata()
	return knowledge.Type == "file" && knowledge.Channel == types.ChannelNotion && page != "" && dataSourceID != "" &&
		metadata["channel"] == types.ChannelNotion && metadata["object_type"] == "attachment" &&
		metadata["datasource_id"] == dataSourceID && metadata["source_resource_id"] == page &&
		strings.HasPrefix(metadata["external_id"], page+":") && len(metadata["external_id"]) > len(page)+1 &&
		metadata[types.MetaKeyNotionBlockID] == "" &&
		(metadata[types.MetaKeyNotionPageID] == "" || metadata[types.MetaKeyNotionPageID] == page)
}

// The existing datasource PK is the common lock for absent canonical keys too.
// SQLite's no-op write takes its writer lock before the uniqueness read.
func lockNotionKnowledgeScope(tx *gorm.DB, knowledge *types.Knowledge, dataSourceID string) error {
	query := tx.Where("id = ? AND tenant_id = ? AND knowledge_base_id = ? AND type = ?",
		dataSourceID, knowledge.TenantID, knowledge.KnowledgeBaseID, types.ConnectorTypeNotion)
	if tx.Name() == "sqlite" {
		result := query.Model(&types.DataSource{}).UpdateColumn("id", dataSourceID)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return fmt.Errorf("notion datasource scope changed")
		}
		return nil
	}
	var source types.DataSource
	return query.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").First(&source).Error
}

func checkNotionCanonicalAvailable(tx *gorm.DB, knowledge *types.Knowledge, excludeID string) error {
	metadata := knowledge.GetMetadata()
	var count int64
	err := tx.Model(&types.Knowledge{}).
		Where("tenant_id = ? AND knowledge_base_id = ? AND id <> ?",
			knowledge.TenantID, knowledge.KnowledgeBaseID, excludeID).
		Where("metadata->>'datasource_id' = ? AND metadata->>'external_id' = ?",
			metadata["datasource_id"], metadata["external_id"]).Count(&count).Error
	if err != nil {
		return err
	}
	if count != 0 {
		return fmt.Errorf("notion attachment identity was claimed concurrently")
	}
	return nil
}

func notionSnapshotDelete(tx *gorm.DB, before *types.Knowledge) error {
	result := tx.Where("id = ? AND tenant_id = ? AND knowledge_base_id = ? AND updated_at = ?",
		before.ID, before.TenantID, before.KnowledgeBaseID, before.UpdatedAt).
		Where("CAST(metadata AS TEXT) = ? AND channel = ? AND file_path = ? AND file_hash = ?",
			string(before.Metadata), before.Channel, before.FilePath, before.FileHash).
		Delete(&types.Knowledge{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("notion attachment changed during retirement")
	}
	return nil
}

func (r *knowledgeRepository) RetireNotionAttachment(ctx context.Context, before *types.Knowledge) error {
	if before == nil || before.ID == "" || before.TenantID == 0 || before.KnowledgeBaseID == "" {
		return fmt.Errorf("invalid Notion attachment retirement")
	}
	metadata := before.GetMetadata()
	if !validNotionLegacySnapshot(before, metadata["source_resource_id"], metadata["datasource_id"]) {
		return fmt.Errorf("invalid Notion attachment retirement")
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockNotionKnowledgeScope(tx, before, metadata["datasource_id"]); err != nil {
			return err
		}
		return notionSnapshotDelete(tx, before)
	})
}
