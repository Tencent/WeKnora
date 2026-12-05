package repository

import (
	"context"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
)

var ErrKnowledgeBaseNotFound = errors.New("knowledge base not found")

// knowledgeBaseRepository implements the KnowledgeBaseRepository interface
type knowledgeBaseRepository struct {
	db               *gorm.DB
	contentClocks    bool
	contentDocuments bool
	contentEntries   bool
}

// NewKnowledgeBaseRepository creates a new knowledge base repository
func NewKnowledgeBaseRepository(db *gorm.DB) interfaces.KnowledgeBaseRepository {
	return &knowledgeBaseRepository{
		db:             db,
		contentClocks:  db.Migrator().HasTable("knowledge_base_content_clocks"),
		contentEntries: db.Migrator().HasTable("knowledge_content_clocks"),
		contentDocuments: db.Migrator().HasColumn("knowledges", "created_at") &&
			db.Migrator().HasColumn("knowledges", "tenant_id") &&
			db.Migrator().HasColumn("knowledges", "channel") &&
			db.Migrator().HasColumn("knowledges", "deleted_at"),
	}
}

// CreateKnowledgeBase creates a new knowledge base
func (r *knowledgeBaseRepository) CreateKnowledgeBase(ctx context.Context, kb *types.KnowledgeBase) error {
	tenant, _ := types.TenantIDFromContext(ctx)
	if kb.Type == types.KnowledgeBaseTypeEvaluation && (!kb.IsTemporary ||
		!types.EvaluationCorpusCreationAllowed(ctx) || kb.TenantID != tenant) {
		return types.ErrPrivateKnowledgeBase
	}
	if owner := types.PrivateKBCreationOwner(ctx); owner != "" {
		user, ok := types.UserIDFromContext(ctx)
		if !ok || user != owner || types.IsSyntheticUserID(user) || !types.PrivateKBGuardsEnabled(r.db) {
			return types.ErrPrivateKnowledgeBase
		}
		return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := tx.Create(kb).Error; err != nil {
				return err
			}
			return tx.Exec("INSERT INTO feishu_private_kbs(kb_id,owner_id) VALUES (?,?)", kb.ID, owner).Error
		})
	}
	return r.db.WithContext(ctx).Create(kb).Error
}

// GetKnowledgeBaseByID gets a knowledge base by id (no tenant scope; caller must enforce isolation where needed)
func (r *knowledgeBaseRepository) GetKnowledgeBaseByID(
	ctx context.Context,
	id string,
) (*types.KnowledgeBase, error) {
	var kb types.KnowledgeBase
	query := r.contentClockQuery(ctx)
	if scoped, err := types.CheckOrdinaryTaskKBConfiguration(query, id); scoped {
		if err != nil {
			return nil, err
		}
		query = r.db.WithContext(types.WithLegacyKBAdminMetadata(ctx, id)).Select(`
id,tenant_id,creator_id,name,type,chunking_config,image_processing_config,
embedding_model_id,summary_model_id,vlm_config,asr_config,storage_provider_config,
storage_backend_id,cos_config,vector_store_id,extract_config,faq_config,
question_generation_config,auto_tag_config,profile_config,indexing_strategy`)
	}
	if types.IsKBDeletionMetadata(ctx, id) {
		// Private-owner checks still run in AfterFind. Never select generated
		// profile, summary or source content for administrative deletion.
		query = r.db.WithContext(types.WithLegacyKBAdminMetadata(ctx, id)).
			Select("id, tenant_id, creator_id, name, type, vector_store_id, " +
				"storage_backend_id, storage_provider_config, cos_config, indexing_strategy")
	}
	if err := query.Where("id = ?", id).First(&kb).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrKnowledgeBaseNotFound
		}
		return nil, err
	}
	return &kb, nil
}

// GetKnowledgeBaseByIDAndTenant gets a knowledge base by id only if it belongs to the given tenant (enforces tenant isolation)
func (r *knowledgeBaseRepository) GetKnowledgeBaseByIDAndTenant(
	ctx context.Context,
	id string,
	tenantID uint64,
) (*types.KnowledgeBase, error) {
	var kb types.KnowledgeBase
	if err := r.contentClockQuery(ctx).Where("id = ? AND tenant_id = ?", id, tenantID).First(&kb).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrKnowledgeBaseNotFound
		}
		return nil, err
	}
	return &kb, nil
}

// GetKnowledgeBaseByIDs gets knowledge bases by multiple ids
func (r *knowledgeBaseRepository) GetKnowledgeBaseByIDs(
	ctx context.Context,
	ids []string,
) ([]*types.KnowledgeBase, error) {
	if len(ids) == 0 {
		return []*types.KnowledgeBase{}, nil
	}
	var kbs []*types.KnowledgeBase
	if err := r.contentClockQuery(ctx).Where("id IN ?", ids).Find(&kbs).Error; err != nil {
		return nil, err
	}
	return kbs, nil
}

// ListKnowledgeBases lists all knowledge bases
func (r *knowledgeBaseRepository) ListKnowledgeBases(ctx context.Context) ([]*types.KnowledgeBase, error) {
	var ids []string
	if err := r.db.
		WithContext(ctx).
		Table("knowledge_bases").
		Where("deleted_at IS NULL").
		Order("id").
		Pluck("id",
			&ids).Error; err != nil {
		return nil, err
	}
	return r.GetReadKnowledgeBasesByIDs(ctx, ids)
}

// ListKnowledgeBasesByTenantID lists all knowledge bases by tenant id.
//
// Ordering used to also include `is_pinned DESC, pinned_at DESC` so the
// repository would return tenant-wide pinned rows first. That column is
// no longer the source of truth (see migration 000050) — pin state is
// now per (user, kb) and applied by the service layer after enrichment.
// We keep `created_at DESC` here so callers that don't enrich (chat
// pipeline, agent editor, IM commands) still get a stable ordering.
func (r *knowledgeBaseRepository) ListKnowledgeBasesByTenantID(
	ctx context.Context,
	tenantID uint64,
) ([]*types.KnowledgeBase, error) {
	var ids []string
	if err := r.db.
		WithContext(ctx).
		Table("knowledge_bases").
		Where("tenant_id=? AND is_temporary=false AND deleted_at IS NULL",
			tenantID).
		Order("created_at DESC,id").
		Pluck("id",
			&ids).Error; err != nil {
		return nil, err
	}
	return r.GetReadKnowledgeBasesByIDs(ctx, ids)
}

// userKBPinRow mirrors the user_kb_pins table. Kept local to the
// repository because it never escapes the package; callers see the
// higher-level map[kb_id]pinned_at returned by ListUserKBPinIDs.
type userKBPinRow struct {
	TenantID uint64    `gorm:"column:tenant_id"`
	UserID   string    `gorm:"column:user_id"`
	KBID     string    `gorm:"column:kb_id"`
	PinnedAt time.Time `gorm:"column:pinned_at"`
}

func (userKBPinRow) TableName() string { return "user_kb_pins" }

// SetUserKBPin upserts (pinned=true) or deletes (pinned=false) the row
// for the given (tenant, user, kb) triple. The returned pinned_at is
// nil when pinned=false; otherwise it carries the timestamp written
// to the row (either the existing one if the row already existed, or
// the current time on insert) so the caller can stamp the response
// without a follow-up SELECT.
func (r *knowledgeBaseRepository) SetUserKBPin(
	ctx context.Context, tenantID uint64, userID string, kbID string, pinned bool,
) (*time.Time, error) {
	if userID == "" {
		return nil, errors.New("user_kb_pins: empty user_id")
	}
	if !pinned {
		err := r.db.WithContext(ctx).
			Where("tenant_id = ? AND user_id = ? AND kb_id = ?", tenantID, userID, kbID).
			Delete(&userKBPinRow{}).Error
		if err != nil {
			return nil, err
		}
		return nil, nil
	}

	// Upsert with idempotent INSERT … ON CONFLICT DO NOTHING. We then
	// SELECT to learn whether an existing row's pinned_at survived (so
	// repeated calls return a stable timestamp instead of bumping it).
	row := userKBPinRow{
		TenantID: tenantID,
		UserID:   userID,
		KBID:     kbID,
		PinnedAt: time.Now(),
	}
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND user_id = ? AND kb_id = ?", tenantID, userID, kbID).
		Attrs(userKBPinRow{PinnedAt: row.PinnedAt}).
		FirstOrCreate(&row).Error; err != nil {
		return nil, err
	}
	pa := row.PinnedAt
	return &pa, nil
}

// ListUserKBPinIDs returns every KB id this user has personally pinned
// in this tenant, mapped to its pinned_at. Returns an empty map (not
// nil) when there are no pins, so callers can do `len(m) == 0` checks
// without a nil guard.
func (r *knowledgeBaseRepository) ListUserKBPinIDs(
	ctx context.Context, tenantID uint64, userID string,
) (map[string]time.Time, error) {
	out := make(map[string]time.Time)
	if userID == "" {
		return out, nil
	}
	var rows []userKBPinRow
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND user_id = ?", tenantID, userID).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.KBID] = row.PinnedAt
	}
	return out, nil
}

// UpdateKnowledgeBase updates a knowledge base
func (r *knowledgeBaseRepository) UpdateKnowledgeBase(ctx context.Context, kb *types.KnowledgeBase) error {
	if types.EvaluationCorpusGuardsEnabled(r.db) {
		return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var current struct {
				ID       string
				TenantID uint64
				Type     string
			}
			query := "SELECT id,tenant_id,type FROM knowledge_bases WHERE id=?"
			if tx.Name() == "postgres" {
				query += " FOR UPDATE"
			}
			if err := tx.Raw(query, kb.ID).Scan(&current).Error; err != nil {
				return err
			}
			if current.ID == "" {
				return ErrKnowledgeBaseNotFound
			}
			protected, err := types.IsEvaluationCorpus(tx, current.ID)
			if err != nil {
				return err
			}
			if protected {
				if !types.CanReadEvaluationCorpus(ctx, current.TenantID, current.ID) ||
					kb.TenantID != current.TenantID {
					return types.ErrPrivateKnowledgeBase
				}
				// Adopt historical run-associated corpora permanently. A stale
				// Save must never publish retained data by clearing its marker.
				kb.Type = types.KnowledgeBaseTypeEvaluation
				kb.IsTemporary = true
			} else if kb.Type == types.KnowledgeBaseTypeEvaluation {
				return types.ErrPrivateKnowledgeBase
			}
			return tx.Model(kb).Select("*").Updates(kb).Error
		})
	}
	return r.db.WithContext(ctx).Save(kb).Error
}

// UpdateKnowledgeBaseGeneratedProfile writes the generated_profile column
// only. The rest of the row is left untouched so a settings save that lands
// while a profile is being generated is not overwritten by the worker.
func (r *knowledgeBaseRepository) UpdateKnowledgeBaseGeneratedProfile(
	ctx context.Context, id string, profile *types.KnowledgeBaseProfile,
) error {
	if id == "" {
		return errors.New("knowledge base ID cannot be empty")
	}
	var value interface{}
	if profile != nil {
		value = *profile
	}
	return r.db.WithContext(ctx).Model(&types.KnowledgeBase{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"generated_profile": value,
			"updated_at":        time.Now(),
		}).Error
}

// DeleteKnowledgeBase deletes a knowledge base
func (r *knowledgeBaseRepository) DeleteKnowledgeBase(ctx context.Context, id string) error {
	return r.db.WithContext(ctx).Where("id = ?", id).Delete(&types.KnowledgeBase{}).Error
}

// CountByVectorStoreID counts active knowledge bases that are bound to the
// given vector store within a tenant scope.
//
// Soft-delete filter is applied automatically by GORM because KnowledgeBase
// has a gorm.DeletedAt column — we deliberately do not add an explicit
// `deleted_at IS NULL` predicate to keep the single source of truth on the
// auto-scope.
//
// Pass db == nil to use the repository's default db handle; pass a *gorm.DB
// bound to a transaction (e.g., from db.Transaction) to share the same
// write-lock context as the caller. Query column order matches the
// composite index idx_knowledge_bases_tenant_vector_store(tenant_id,
// vector_store_id).
func (r *knowledgeBaseRepository) CountByVectorStoreID(
	ctx context.Context, db *gorm.DB, tenantID uint64, storeID string,
) (int64, error) {
	if db == nil {
		db = r.db
	}
	var count int64
	err := db.WithContext(ctx).
		Model(&types.KnowledgeBase{}).
		Where("tenant_id = ? AND vector_store_id = ?", tenantID, storeID).
		Count(&count).Error
	return count, err
}

// CountByModelID counts active knowledge bases that reference modelID in any
// model-binding column (scalar fields or JSON config blobs).
func (r *knowledgeBaseRepository) CountByModelID(
	ctx context.Context, tenantID uint64, modelID string,
) (int64, error) {
	var count int64
	query := r.db.WithContext(ctx).
		Model(&types.KnowledgeBase{}).
		Where("tenant_id = ?", tenantID)
	query = scopeKnowledgeBasesByModelID(query, modelID)
	err := query.Count(&count).Error
	return count, err
}

// ListModelUsages returns active knowledge bases that reference modelID. It
// selects only the columns needed to identify the resource and its bindings;
// GORM's default scope excludes soft-deleted rows.
func (r *knowledgeBaseRepository) ListModelUsages(
	ctx context.Context, tenantID uint64, modelID string,
) ([]types.ModelUsageResource, error) {
	rows := make([]*types.KnowledgeBase, 0)
	query := r.db.WithContext(ctx).
		Model(&types.KnowledgeBase{}).
		Select(
			"id", "name", "embedding_model_id", "summary_model_id",
			"image_processing_config", "vlm_config", "asr_config", "wiki_config", "auto_tag_config",
			"question_generation_config",
		).
		Where("tenant_id = ?", tenantID)
	query = scopeKnowledgeBasesByModelID(query, modelID)
	if err := query.Order("name ASC, id ASC").Limit(types.ModelUsageListLimit).Find(&rows).Error; err != nil {
		return nil, err
	}

	usages := make([]types.ModelUsageResource, 0, len(rows))
	for _, row := range rows {
		bindings := knowledgeBaseModelUsageBindings(row, modelID)
		if len(bindings) == 0 {
			continue
		}
		usages = append(usages, types.ModelUsageResource{
			ID:       row.ID,
			Name:     row.Name,
			Bindings: bindings,
		})
	}
	return usages, nil
}
