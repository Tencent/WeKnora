package repository

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ErrManualKnowledgeConflict indicates that another edit won the source version.
var ErrManualKnowledgeConflict = errors.New("manual knowledge changed; reload before saving")

// Reparse writes process overrides into metadata. Preserve the current source
// fields under the same row lock used by edits, even if reparse loaded an older
// document before a new revision committed.
func (r *knowledgeRepository) updateMetadataPreservingManualSource(ctx context.Context, id string, value any) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current types.Knowledge
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).First(&current).Error; err != nil {
			return err
		}
		if !current.IsManual() {
			return tx.Model(&types.Knowledge{}).Where("id = ?", id).Update("metadata", value).Error
		}
		merged, err := metadataWithManualSource(value, current.Metadata)
		if err != nil {
			return err
		}
		return tx.Model(&types.Knowledge{}).Where("id = ?", id).Update("metadata", types.JSON(merged)).Error
	})
}

// updateManualKnowledge retains source fields without dropping operational
// metadata such as transfer checkpoints and process overrides.
func (r *knowledgeRepository) updateManualKnowledge(
	ctx context.Context, knowledge *types.Knowledge, omit []string,
) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current types.Knowledge
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND tenant_id = ?", knowledge.ID, knowledge.TenantID).First(&current).Error; err != nil {
			return err
		}
		updated := *knowledge
		var err error
		updated.Metadata, err = metadataWithManualSource(knowledge.Metadata, current.Metadata)
		if err != nil {
			return err
		}
		omit = append(append([]string{}, omit...), "Title", "FileName")
		if err := tx.Omit(omit...).Save(&updated).Error; err != nil {
			return err
		}
		knowledge.UpdatedAt = updated.UpdatedAt
		return nil
	})
}

func metadataWithManualSource(value any, current types.JSON) (types.JSON, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var incoming map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &incoming); err != nil {
		return nil, err
	}
	if incoming == nil {
		incoming = make(map[string]json.RawMessage)
	}
	var source map[string]json.RawMessage
	if len(current) > 0 {
		if err := json.Unmarshal(current, &source); err != nil {
			return nil, err
		}
	}
	// Legacy rows without a source can still be initialized by existing workers.
	if _, tracked := source["version"]; tracked {
		for _, key := range []string{"content", "format", "status", "version", "updated_at"} {
			if raw, ok := source[key]; ok {
				incoming[key] = raw
			} else {
				delete(incoming, key)
			}
		}
	}
	merged, err := json.Marshal(incoming)
	return types.JSON(merged), err
}

// SaveManualKnowledgeRevision keeps the editable source and its snapshots in one
// transaction. A legacy document gets a baseline on its first tracked edit;
// neither the editor nor earlier versions of that baseline are invented.
func (r *knowledgeRepository) SaveManualKnowledgeRevision(
	ctx context.Context, knowledge *types.Knowledge, expectedVersion int,
) error {
	meta, err := knowledge.ManualMetadata()
	if err != nil || meta == nil || !knowledge.IsManual() {
		return errors.New("manual source metadata required")
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		changed := true
		if expectedVersion > 0 {
			var current types.Knowledge
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("id = ? AND tenant_id = ?", knowledge.ID, knowledge.TenantID).First(&current).Error; err != nil {
				return err
			}
			previous, err := current.ManualMetadata()
			if err != nil || previous == nil || previous.Version != expectedVersion ||
				meta.Version != expectedVersion+1 {
				return ErrManualKnowledgeConflict
			}
			changed = current.Title != knowledge.Title || previous.Content != meta.Content
			var count int64
			if err := tx.Model(&types.ManualKnowledgeRevision{}).
				Where("knowledge_id = ?", knowledge.ID).Count(&count).Error; err != nil {
				return err
			}
			if count == 0 {
				baseline := manualRevision(&current, previous, "")
				baseline.CreatedAt = current.UpdatedAt
				if err := tx.Create(baseline).Error; err != nil {
					return err
				}
			}
			omit := append([]string{}, omitFieldsOnUpdate...)
			if knowledge.CustomMetadata == nil {
				omit = append(omit, "custom_metadata")
			}
			if err := tx.Omit(omit...).Save(knowledge).Error; err != nil {
				return err
			}
		} else if err := tx.Create(knowledge).Error; err != nil {
			return err
		}
		if changed {
			return tx.Create(manualRevision(knowledge, meta, types.CallerFromContext(ctx).UserID)).Error
		}
		return nil
	})
}

func manualRevision(
	k *types.Knowledge, meta *types.ManualKnowledgeMetadata, editor string,
) *types.ManualKnowledgeRevision {
	return &types.ManualKnowledgeRevision{
		KnowledgeID: k.ID, TenantID: k.TenantID, Version: meta.Version,
		Title: k.Title, Content: meta.Content, Status: meta.Status, EditorID: editor, CreatedAt: k.UpdatedAt,
	}
}

// ListManualKnowledgeRevisions bounds history reads and never loads source bodies.
func (r *knowledgeRepository) ListManualKnowledgeRevisions(
	ctx context.Context, tenantID uint64, id string, before, limit int,
) ([]types.ManualKnowledgeRevision, error) {
	query := r.db.WithContext(ctx).
		Select("knowledge_id", "tenant_id", "version", "title", "status", "editor_id", "created_at").
		Where("tenant_id = ? AND knowledge_id = ?", tenantID, id)
	if before > 0 {
		query = query.Where("version < ?", before)
	}
	rows := make([]types.ManualKnowledgeRevision, 0)
	err := query.Order("version DESC").Limit(limit).Find(&rows).Error
	return rows, err
}

// GetManualKnowledgeRevision always scopes the snapshot by document and tenant.
func (r *knowledgeRepository) GetManualKnowledgeRevision(
	ctx context.Context, tenantID uint64, id string, version int,
) (*types.ManualKnowledgeRevision, error) {
	var row types.ManualKnowledgeRevision
	err := r.db.WithContext(ctx).Where("tenant_id = ? AND knowledge_id = ? AND version = ?", tenantID, id, version).
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrKnowledgeNotFound
	}
	return &row, err
}
