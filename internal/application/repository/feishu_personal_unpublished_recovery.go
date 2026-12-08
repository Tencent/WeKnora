package repository

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// retireUnpublishedFailed runs under Prepare's canonical resource advisory lock
// inside its admission transaction. It performs a zero-delete retirement of a
// prior unpublished, ownerless, failed user_oauth import so either another
// authorized writer in the same KB can import the document or the same user
// can retry after the upstream Feishu revision changed.
func (r *PersonalRecoveryRepository) retireUnpublishedFailed(
	tx *gorm.DB,
	previous, incoming *types.FeishuPersonalImport,
	next *types.FeishuPersonalAttempt,
	reason string,
) error {
	if !r.FirstCreateOnly {
		return ErrPersonalIdentity
	}
	if next.Revision == "" || next.AppConfigVersion == "" ||
		types.FeishuAuthMode(incoming.AuthMode) != types.FeishuAuthMode(next.AuthMode) ||
		types.FeishuAuthMode(incoming.AuthMode) != types.FeishuUserOAuth ||
		incoming.OpenID == "" || incoming.ApplicationID != "" ||
		next.GrantEpoch == "" || next.ApplicationID != "" {
		return ErrPersonalIdentity
	}
	fallbackErr := ErrPersonalUpdateDisabled
	if previous.UserID != incoming.UserID {
		fallbackErr = ErrPersonalAlreadyImported
	}
	if types.FeishuAuthMode(previous.AuthMode) != types.FeishuUserOAuth ||
		previous.Status != "needs_attention" || previous.KnowledgeID != "" {
		return fallbackErr
	}

	var resource types.FeishuPersonalResource
	var old types.FeishuPersonalAttempt
	var current types.FeishuPersonalImport
	lock := clause.Locking{Strength: "UPDATE"}
	if err := tx.Clauses(lock).Where("import_id = ?", previous.ID).First(&resource).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrPersonalReviewRequired
		}
		return err
	}
	if resource.CurrentAttemptID == "" {
		return ErrPersonalReviewRequired
	}
	if err := tx.Clauses(lock).Where("id = ?", resource.CurrentAttemptID).First(&old).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrPersonalReviewRequired
		}
		return err
	}
	if err := tx.Clauses(lock).Where("id = ?", previous.ID).First(&current).Error; err != nil {
		return err
	}

	if old.OwnerNonce != "" || old.LeaseUntil != nil || current.SyncLease != "" {
		return ErrPersonalBusy
	}
	if current.AppID != incoming.AppID || current.KBID != incoming.KBID ||
		current.DocumentToken != incoming.DocumentToken || current.ResourceType != incoming.ResourceType ||
		types.FeishuAuthMode(current.AuthMode) != types.FeishuUserOAuth || current.ApplicationID != "" ||
		current.Status != "needs_attention" || current.KnowledgeID != "" ||
		resource.ActiveVersionID != "" ||
		types.FeishuAuthMode(old.AuthMode) != types.FeishuUserOAuth || old.ImportID != current.ID ||
		old.Status != "needs_attention" || old.ExpectedActiveVersion != "" ||
		old.LogicalKnowledgeID != resource.LogicalKnowledgeID ||
		old.CandidateVersionID != resource.CandidateVersionID {
		return fallbackErr
	}

	var history []types.FeishuPersonalAttempt
	if err := tx.Where("import_id = ?", current.ID).Limit(65).Find(&history).Error; err != nil {
		return err
	}
	if len(history) > 64 {
		return ErrPersonalReviewRequired
	}
	idSet := map[string]struct{}{}
	addID := func(v string) {
		if v != "" {
			idSet[v] = struct{}{}
		}
	}
	addID(resource.LogicalKnowledgeID)
	addID(resource.CandidateVersionID)
	for _, h := range history {
		if h.OwnerNonce != "" || h.LeaseUntil != nil {
			return ErrPersonalBusy
		}
		if h.Status != "needs_attention" && h.Status != "obsolete" {
			return ErrPersonalReviewRequired
		}
		addID(h.LogicalKnowledgeID)
		addID(h.CandidateVersionID)
	}
	ids := make([]string, 0, len(idSet))
	for id := range idSet {
		ids = append(ids, id)
	}

	var count int64
	if len(ids) > 0 {
		for _, check := range []struct {
			table string
			query func() *gorm.DB
		}{
			{"knowledges", func() *gorm.DB { return tx.Table("knowledges").Where("id IN ?", ids) }},
			{"chunks", func() *gorm.DB { return tx.Table("chunks").Where("knowledge_id IN ?", ids) }},
			{"embeddings", func() *gorm.DB { return tx.Table("embeddings").Where("knowledge_id IN ?", ids) }},
			{"resource_bindings", func() *gorm.DB {
				return tx.Table("resource_bindings").Where("owner_type = 'knowledge' AND owner_id IN ?", ids)
			}},
			{"feishu_legacy_resources", func() *gorm.DB {
				return tx.Table("feishu_legacy_resources").
					Where("knowledge_id IN ? OR data_source_id = ?", ids, current.ID)
			}},
			{"task_pending_ops", func() *gorm.DB {
				return tx.Table("task_pending_ops").Where("scope IN ? AND scope_id IN ?",
					[]string{types.PersonalExactReceiptScope, "personal_index_receipt"}, ids)
			}},
		} {
			if !tx.Migrator().HasTable(check.table) {
				continue
			}
			if err := check.query().Count(&count).Error; err != nil {
				return err
			}
			if count != 0 {
				return ErrPersonalReviewRequired
			}
		}
	}
	if tx.Migrator().HasTable("data_sources") {
		if err := tx.Table("data_sources").Where("id = ?", current.ID).Count(&count).Error; err != nil {
			return err
		}
		if count != 0 {
			return ErrPersonalReviewRequired
		}
	}
	if len(ids) > 0 && tx.Migrator().HasTable("task_pending_ops") {
		if err := tx.Model(&types.TaskPendingOp{}).Where(
			"scope = ? AND scope_id IN ? AND (claimed_at IS NOT NULL OR op NOT IN ?)",
			types.KnowledgeDispatchScope, ids, []string{"attention", "obsolete", "completed"},
		).Count(&count).Error; err != nil {
			return err
		}
		if count != 0 {
			return ErrPersonalBusy
		}
	}

	// Validate incoming caller principal BEFORE mutating any prior row.
	if err := r.lockPrincipal(tx, incoming, next); err != nil {
		return err
	}

	now := time.Now()
	if err := tx.Model(&types.FeishuPersonalAttempt{}).
		Where("id = ?", old.ID).
		Updates(map[string]any{
			"status":      "obsolete",
			"owner_nonce": "",
			"lease_until": nil,
			"retry_after": nil,
			"updated_at":  now,
		}).Error; err != nil {
		return err
	}
	if err := tx.Model(&types.FeishuPersonalResource{}).
		Where("import_id = ?", current.ID).
		Update("generation", resource.Generation+1).Error; err != nil {
		return err
	}
	if len(ids) > 0 && tx.Migrator().HasTable("task_pending_ops") {
		if err := tx.Model(&types.TaskPendingOp{}).
			Where("scope = ? AND scope_id IN ? AND op = ? AND claimed_at IS NULL",
				types.KnowledgeDispatchScope, ids, "attention").
			Update("op", "obsolete").Error; err != nil {
			return err
		}
	}
	if err := tx.Model(&current).Updates(map[string]any{
		"status":     "obsolete",
		"sync_lease": "",
		"updated_at": now,
	}).Error; err != nil {
		return err
	}

	if tx.Migrator().HasTable(&types.AuditLog{}) {
		details, err := json.Marshal(map[string]any{
			"reason":               reason,
			"old_attempt_id":       old.ID,
			"old_user_id":          current.UserID,
			"new_user_id":          incoming.UserID,
			"logical_knowledge_id": resource.LogicalKnowledgeID,
			"previous_generation":  resource.Generation,
			"new_generation":       resource.Generation + 1,
			"old_revision":         old.Revision,
			"new_revision":         next.Revision,
		})
		if err != nil {
			return err
		}
		if err := tx.Create(&types.AuditLog{
			TenantID:     next.CallerTenantID,
			ActorUserID:  incoming.UserID,
			Action:       "feishu.unpublished_failed_import_retired",
			TargetType:   "feishu_import",
			TargetID:     current.ID,
			TargetUserID: current.UserID,
			ScopeType:    "knowledge_base",
			ScopeID:      current.KBID,
			Outcome:      "success",
			Details:      types.JSON(details),
			CreatedAt:    now,
		}).Error; err != nil {
			return err
		}
	}
	return nil
}
