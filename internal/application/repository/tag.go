package repository

import (
	"context"
	"strings"

	"github.com/Tencent/WeKnora/internal/database/workspacedb"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
)

// knowledgeTagRepository is a repository for knowledge tags
type knowledgeTagRepository struct {
	db      *gorm.DB
	chunkDB workspacedb.Router
}

// NewKnowledgeTagRepository creates a new tag repository.
func NewKnowledgeTagRepository(db *gorm.DB) interfaces.KnowledgeTagRepository {
	return &knowledgeTagRepository{db: db}
}

// NewKnowledgeTagRepositoryWithRouter builds the container instance.
func NewKnowledgeTagRepositoryWithRouter(db *gorm.DB, r workspacedb.Router) interfaces.KnowledgeTagRepository {
	return &knowledgeTagRepository{db: db, chunkDB: r}
}

// chunkConn resolves the DB that holds this workspace's chunk rows.
func (r *knowledgeTagRepository) chunkConn(ctx context.Context, tenantID uint64) (*gorm.DB, error) {
	if r.chunkDB == nil {
		return r.db, nil
	}
	return r.chunkDB.For(ctx, tenantID)
}

// Create creates a new knowledge tag
func (r *knowledgeTagRepository) Create(ctx context.Context, tag *types.KnowledgeTag) error {
	return r.db.WithContext(ctx).Create(tag).Error
}

// Update updates a knowledge tag
func (r *knowledgeTagRepository) Update(ctx context.Context, tag *types.KnowledgeTag) error {
	return r.db.WithContext(ctx).Save(tag).Error
}

// GetByID gets a knowledge tag by ID
func (r *knowledgeTagRepository) GetByID(ctx context.Context, tenantID uint64, id string) (*types.KnowledgeTag, error) {
	var tag types.KnowledgeTag
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND id = ?", tenantID, id).
		First(&tag).Error; err != nil {
		return nil, err
	}
	return &tag, nil
}

// GetByIDs retrieves multiple tags by their IDs in a single query
func (r *knowledgeTagRepository) GetByIDs(ctx context.Context, tenantID uint64, ids []string) ([]*types.KnowledgeTag, error) {
	if len(ids) == 0 {
		return []*types.KnowledgeTag{}, nil
	}
	var tags []*types.KnowledgeTag
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND id IN (?)", tenantID, ids).
		Find(&tags).Error; err != nil {
		return nil, err
	}
	return tags, nil
}

// GetBySeqID retrieves a tag by its seq_id
func (r *knowledgeTagRepository) GetBySeqID(ctx context.Context, tenantID uint64, seqID int64) (*types.KnowledgeTag, error) {
	var tag types.KnowledgeTag
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND seq_id = ?", tenantID, seqID).
		First(&tag).Error; err != nil {
		return nil, err
	}
	return &tag, nil
}

// GetBySeqIDs retrieves multiple tags by their seq_ids in a single query
func (r *knowledgeTagRepository) GetBySeqIDs(ctx context.Context, tenantID uint64, seqIDs []int64) ([]*types.KnowledgeTag, error) {
	if len(seqIDs) == 0 {
		return []*types.KnowledgeTag{}, nil
	}
	var tags []*types.KnowledgeTag
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND seq_id IN (?)", tenantID, seqIDs).
		Find(&tags).Error; err != nil {
		return nil, err
	}
	return tags, nil
}

// GetByName gets a knowledge tag by name
func (r *knowledgeTagRepository) GetByName(ctx context.Context, tenantID uint64, kbID string, name string) (*types.KnowledgeTag, error) {
	var tag types.KnowledgeTag
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND knowledge_base_id = ? AND name = ?", tenantID, kbID, name).
		First(&tag).Error; err != nil {
		return nil, err
	}
	return &tag, nil
}

// ListByKB lists knowledge tags by knowledge base ID with pagination and optional keyword filtering.
func (r *knowledgeTagRepository) ListByKB(
	ctx context.Context,
	tenantID uint64,
	kbID string,
	page *types.Pagination,
	keyword string,
) ([]*types.KnowledgeTag, int64, error) {
	if page == nil {
		page = &types.Pagination{}
	}
	keyword = strings.TrimSpace(keyword)

	var total int64
	baseQuery := r.db.WithContext(ctx).Model(&types.KnowledgeTag{}).
		Where("tenant_id = ? AND knowledge_base_id = ?", tenantID, kbID)
	if keyword != "" {
		escaped := escapeLikeKeyword(keyword)
		baseQuery = baseQuery.Where("name LIKE ? ESCAPE ?", "%"+escaped+"%", likeEscapeChar)
	}

	if err := baseQuery.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	dataQuery := r.db.WithContext(ctx).
		Where("tenant_id = ? AND knowledge_base_id = ?", tenantID, kbID)
	if keyword != "" {
		escaped := escapeLikeKeyword(keyword)
		dataQuery = dataQuery.Where("name LIKE ? ESCAPE ?", "%"+escaped+"%", likeEscapeChar)
	}

	var tags []*types.KnowledgeTag
	if err := dataQuery.
		// seq_id tie-breaker keeps OFFSET pagination stable when sort_order and created_at collide.
		Order("sort_order ASC, created_at DESC, seq_id DESC").
		Offset(page.Offset()).
		Limit(page.Limit()).
		Find(&tags).Error; err != nil {
		return nil, 0, err
	}

	return tags, total, nil
}

// Delete deletes a knowledge tag
func (r *knowledgeTagRepository) Delete(ctx context.Context, tenantID uint64, id string) error {
	return r.db.WithContext(ctx).
		Where("tenant_id = ? AND id = ?", tenantID, id).
		Delete(&types.KnowledgeTag{}).Error
}

// CountReferences returns the number of knowledges and chunks that reference this tag
func (r *knowledgeTagRepository) CountReferences(
	ctx context.Context,
	tenantID uint64,
	kbID string,
	tagID string,
) (knowledgeCount int64, chunkCount int64, err error) {
	if err = r.db.WithContext(ctx).
		Table("knowledge_tag_relations AS ktr").
		Joins("JOIN knowledges AS k ON ktr.knowledge_id = k.id AND k.deleted_at IS NULL AND k.tenant_id = ? AND k.knowledge_base_id = ?", tenantID, kbID).
		Where("ktr.tag_id = ?", tagID).
		Count(&knowledgeCount).Error; err != nil {
		return
	}
	chunkDB, err := r.chunkConn(ctx, tenantID)
	if err != nil {
		return
	}
	if err = chunkDB.WithContext(ctx).
		Model(&types.Chunk{}).
		Where("tenant_id = ? AND knowledge_base_id = ? AND tag_id = ?", tenantID, kbID, tagID).
		Count(&chunkCount).Error; err != nil {
		return
	}
	return
}

// tagCountResult is used to scan the result of batch count queries
type tagCountResult struct {
	TagID string `gorm:"column:tag_id"`
	Count int64  `gorm:"column:count"`
}

// BatchCountReferences returns the number of knowledges and chunks for multiple tags in a single query.
func (r *knowledgeTagRepository) BatchCountReferences(
	ctx context.Context,
	tenantID uint64,
	kbID string,
	tagIDs []string,
) (map[string]types.TagReferenceCounts, error) {
	result := make(map[string]types.TagReferenceCounts)
	if len(tagIDs) == 0 {
		return result, nil
	}

	// Initialize result with zero counts for all tagIDs
	for _, tagID := range tagIDs {
		result[tagID] = types.TagReferenceCounts{}
	}

	// Count knowledge references in a single query
	var knowledgeCounts []tagCountResult
	if err := r.db.WithContext(ctx).
		Table("knowledge_tag_relations AS ktr").
		Select("ktr.tag_id, COUNT(*) as count").
		Joins("JOIN knowledges AS k ON ktr.knowledge_id = k.id AND k.deleted_at IS NULL AND k.tenant_id = ? AND k.knowledge_base_id = ?", tenantID, kbID).
		Where("ktr.tag_id IN (?)", tagIDs).
		Group("ktr.tag_id").
		Find(&knowledgeCounts).Error; err != nil {
		return nil, err
	}
	for _, kc := range knowledgeCounts {
		counts := result[kc.TagID]
		counts.KnowledgeCount = kc.Count
		result[kc.TagID] = counts
	}

	// Count chunk references in a single query
	chunkDB, err := r.chunkConn(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	var chunkCounts []tagCountResult
	if err := chunkDB.WithContext(ctx).
		Model(&types.Chunk{}).
		Select("tag_id, COUNT(*) as count").
		Where("tenant_id = ? AND knowledge_base_id = ? AND tag_id IN (?)", tenantID, kbID, tagIDs).
		Group("tag_id").
		Find(&chunkCounts).Error; err != nil {
		return nil, err
	}
	for _, cc := range chunkCounts {
		counts := result[cc.TagID]
		counts.ChunkCount = cc.Count
		result[cc.TagID] = counts
	}

	return result, nil
}

// DeleteUnusedTags deletes tags that are not referenced by any knowledge or chunk.
// Returns the number of deleted tags.
func (r *knowledgeTagRepository) DeleteUnusedTags(ctx context.Context, tenantID uint64, kbID string) (int64, error) {
	// Chunk references may live in another database, so the second subquery is
	// resolved first. Tags live in the main DB and are still deleted atomically
	// with the knowledge-reference check.
	chunkDB, err := r.chunkConn(ctx, tenantID)
	if err != nil {
		return 0, err
	}
	var usedTagIDs []string
	if err := chunkDB.WithContext(ctx).
		Model(&types.Chunk{}).
		Distinct("tag_id").
		Where("tenant_id = ? AND knowledge_base_id = ? AND tag_id IS NOT NULL AND tag_id != ''", tenantID, kbID).
		Pluck("tag_id", &usedTagIDs).Error; err != nil {
		return 0, err
	}
	query := r.db.WithContext(ctx).
		Where("tenant_id = ? AND knowledge_base_id = ?", tenantID, kbID).
		Where("id NOT IN (SELECT DISTINCT ktr.tag_id FROM knowledge_tag_relations ktr JOIN knowledges k ON ktr.knowledge_id = k.id AND k.deleted_at IS NULL AND k.tenant_id = ? AND k.knowledge_base_id = ?)", tenantID, kbID)
	if len(usedTagIDs) > 0 {
		query = query.Where("id NOT IN ?", usedTagIDs)
	}
	result := query.Delete(&types.KnowledgeTag{})
	return result.RowsAffected, result.Error
}
