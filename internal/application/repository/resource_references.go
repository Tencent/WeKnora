package repository

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"gorm.io/gorm"
)

func liveKnowledgeResourceBindings(db *gorm.DB) *gorm.DB {
	return db.Table("resource_bindings AS b").
		Joins("JOIN knowledges AS k ON k.id = b.owner_id AND k.tenant_id = b.tenant_id AND k.deleted_at IS NULL").
		Joins("JOIN knowledge_bases AS kb ON kb.id = k.knowledge_base_id AND kb.tenant_id = k.tenant_id AND kb.deleted_at IS NULL").
		Where("b.owner_type = ?", types.ResourceOwnerKnowledge)
}

// IsReferencedByKnowledgeBase accepts only explicit bindings to live documents.
// Text mentioning a handle or physical path is never ownership evidence.
func (r *resourceRepository) IsReferencedByKnowledgeBase(
	ctx context.Context, tenantID uint64, kbID, resourceID string,
) (bool, error) {
	if kbID == "" {
		return false, nil
	}
	return r.isBoundToLiveKnowledge(ctx, tenantID, resourceID, kbID)
}

// IsReferencedByTenantKnowledgeBase accepts only explicit bindings to a live
// document of any KB in the tenant. It answers "does this workspace own the
// file through knowledge?", which is the widest scope a caller may grant
// without naming a KB.
func (r *resourceRepository) IsReferencedByTenantKnowledgeBase(
	ctx context.Context, tenantID uint64, resourceID string,
) (bool, error) {
	return r.isBoundToLiveKnowledge(ctx, tenantID, resourceID, "")
}

// isBoundToLiveKnowledge requires a knowledge-owned binding whose knowledge
// document and knowledge base are both live. kbID == "" accepts any live KB of
// the tenant; the KB join stays either way so a deleted KB never authorizes.
func (r *resourceRepository) isBoundToLiveKnowledge(
	ctx context.Context, tenantID uint64, resourceID, kbID string,
) (bool, error) {
	if tenantID == 0 || resourceID == "" {
		return false, nil
	}
	query := r.db.WithContext(ctx).Table("resource_bindings AS b").
		Joins("JOIN knowledges AS k ON k.id = b.owner_id AND k.tenant_id = b.tenant_id").
		Joins("JOIN knowledge_bases AS kb ON kb.id = k.knowledge_base_id "+
			"AND kb.tenant_id = k.tenant_id AND kb.deleted_at IS NULL").
		Where("b.resource_id = ? AND b.owner_type = ? AND b.tenant_id = ? AND k.deleted_at IS NULL",
			resourceID, types.ResourceOwnerKnowledge, tenantID)
	if kbID != "" {
		query = query.Where("k.knowledge_base_id = ?", kbID)
	}
	var count int64
	err := query.Count(&count).Error
	return count > 0, err
}

func (r *resourceRepository) GetMessageFileBindings(
	ctx context.Context, tenantID uint64, resourceID, messageID string,
) (*types.MessageFileBindings, error) {
	result := &types.MessageFileBindings{}
	if tenantID == 0 || resourceID == "" {
		return result, nil
	}
	err := liveKnowledgeResourceBindings(r.db.WithContext(ctx)).
		Where("b.resource_id = ? AND b.tenant_id = ?", resourceID, tenantID).
		Distinct("k.knowledge_base_id").Pluck("k.knowledge_base_id", &result.KnowledgeBaseIDs).Error
	if err != nil {
		return nil, err
	}
	if messageID != "" {
		var count int64
		err = r.db.WithContext(ctx).Model(&types.ResourceBinding{}).
			Where("resource_id = ? AND tenant_id = ? AND owner_type = ? AND owner_id = ? AND relation = ?",
				resourceID, tenantID, types.ResourceOwnerMessage, messageID, types.ResourceRelationArtifact).
			Count(&count).Error
		if err != nil {
			return nil, err
		}
		result.MessageArtifact = count > 0
	}
	return result, nil
}

// liveKnowledgeOriginals trusts only the dedicated original-file column.
// The tenant and KB must still own the document and remain live.
func liveKnowledgeOriginals(db *gorm.DB) *gorm.DB {
	return db.Table("knowledges AS k").
		Joins("JOIN knowledge_bases AS kb ON kb.id = k.knowledge_base_id AND kb.tenant_id = k.tenant_id AND kb.deleted_at IS NULL").
		Joins("JOIN tenants AS t ON t.id = k.tenant_id AND t.deleted_at IS NULL").
		Where("k.deleted_at IS NULL AND k.file_path <> ''")
}

// FindKnowledgeOriginalKBIDs uses exact equality on validated locators or
// catalog handles. It never inspects user-editable content or metadata.
func (r *resourceRepository) FindKnowledgeOriginalKBIDs(
	ctx context.Context, tenantID uint64, references []string,
) ([]string, error) {
	return findKnowledgeOriginalKBIDs(r.db.WithContext(ctx), tenantID, references)
}

func findKnowledgeOriginalKBIDs(db *gorm.DB, tenantID uint64, references []string) ([]string, error) {
	return pluckKnowledgeOriginalKBIDs(liveKnowledgeOriginals(db), tenantID, references)
}

func pluckKnowledgeOriginalKBIDs(query *gorm.DB, tenantID uint64, references []string) ([]string, error) {
	var ids []string
	if tenantID == 0 || len(references) == 0 {
		return ids, nil
	}
	err := query.Where("k.tenant_id = ? AND k.file_path IN ?", tenantID, references).
		Distinct("k.knowledge_base_id").Pluck("k.knowledge_base_id", &ids).Error
	return ids, err
}

func (r *resourceRepository) FindVerifiedKnowledgeOriginalKBIDs(ctx context.Context, tenantID uint64, physical string, references []string) ([]string, error) {
	return findVerifiedKnowledgeOriginalKBIDs(r.db.WithContext(ctx), tenantID, physical, references)
}

func findVerifiedKnowledgeOriginalKBIDs(db *gorm.DB, tenantID uint64, physical string, references []string) ([]string, error) {
	if secutils.IsLocalKnowledgeOriginal(physical, tenantID) {
		return findKnowledgeOriginalKBIDs(db, tenantID, references)
	}
	backendID, documentID := types.WrappedLocalOriginal(physical, tenantID)
	if backendID == "" {
		return nil, nil
	}
	// The UUID in the path must name a live document that persisted the
	// same locator. Other live documents may independently reuse those bytes.
	upload := liveKnowledgeOriginals(db).Select("1").
		Joins("JOIN storage_backends AS sb ON sb.tenant_id = k.tenant_id AND sb.id = ? AND sb.provider = 'local' AND sb.status = ? AND sb.deleted_at IS NULL",
			backendID, types.StorageBackendStatusActive).
		Where("k.id = ? AND k.tenant_id = ? AND k.file_path IN ?", documentID, tenantID, references)
	return pluckKnowledgeOriginalKBIDs(liveKnowledgeOriginals(db).Where("EXISTS (?)", upload), tenantID, references)
}

// Old local backends remain alias candidates for vetoes after disable or
// deletion. They can never supply a verified grant through this query.
func (r *resourceRepository) LocalOriginalBackendIDs(ctx context.Context, tenantID uint64) ([]string, error) {
	var ids []string
	err := r.db.WithContext(ctx).Unscoped().Model(&types.StorageBackend{}).
		Where("tenant_id = ? AND provider = 'local'", tenantID).Pluck("id", &ids).Error
	return ids, err
}
