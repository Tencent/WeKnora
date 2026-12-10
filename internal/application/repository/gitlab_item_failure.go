package repository

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

func gitLabRetryKey(external string) string {
	h := sha256.Sum256([]byte(external))
	return hex.EncodeToString(h[:])
}

func gitLabProcessingHash(tx *gorm.DB, source *types.DataSource) (string, error) {
	var processing map[string]interface{}
	if tx.Migrator().HasTable(&types.KnowledgeBase{}) {
		if err := tx.Table("knowledge_bases").
			Select("vlm_config,asr_config,image_processing_config,storage_backend_id").
			Where("id=? AND tenant_id=? AND deleted_at IS NULL", source.KnowledgeBaseID, source.TenantID).
			Take(&processing).Error; err != nil {
			return "", err
		}
	}
	var config any
	if err := json.Unmarshal(source.Config, &config); err != nil {
		return "", err
	}
	b, _ := json.Marshal([]any{config, processing})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// RecordGitLabItemFailure commits a fenced per-file compensation receipt before cursor advancement.
func (r *DataSourceRepository) RecordGitLabItemFailure(ctx context.Context, source *types.DataSource,
	failure *types.GitLabItemFailure,
) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		current, err := ordinarySinkExecution(tx, source.TenantID, source.KnowledgeBaseID, source.ID)
		if err != nil {
			return err
		}
		if current.Type != types.ConnectorTypeGitLab || !legacyConfigEqual(current.Config, source.Config) ||
			failure.ExternalID == "" || failure.ProjectID == "" || failure.Path == "" || failure.CommitSHA == "" {
			return types.ErrStaleSyncExecution
		}
		q := tx.Where("tenant_id=? AND scope=? AND scope_id=? AND dedup_key=?", source.TenantID,
			types.GitLabItemRetryScope, source.ID, gitLabRetryKey(failure.ExternalID))
		var op types.TaskPendingOp
		failure.ConfigurationHash, err = gitLabProcessingHash(tx, current)
		if err != nil {
			return err
		}
		err = q.First(&op).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err == nil {
			var previous types.GitLabItemFailure
			if err := json.Unmarshal(op.Payload, &previous); err != nil {
				return err
			}
			if previous.ContentSHA256 == failure.ContentSHA256 &&
				previous.ConfigurationHash == failure.ConfigurationHash {
				failure.RetryCount = previous.RetryCount
			}
		}
		failure.RetryCount++
		failure.NextRetryAt = time.Now().UTC().Add(time.Minute * time.Duration(1<<min(failure.RetryCount, 6)))
		e, _ := types.SyncExecutionFromContext(ctx)
		failure.TenantID = source.TenantID
		failure.KnowledgeBaseID, failure.DataSourceID = source.KnowledgeBaseID, source.ID
		failure.SyncLogID, failure.ExecutionGeneration = e.SyncLogID, e.Generation
		payload, err := json.Marshal(failure)
		if err != nil {
			return err
		}
		state := "pending"
		if failure.RetryCount >= 5 {
			state = "attention"
		}
		if op.ID != 0 {
			return tx.Model(&op).Updates(map[string]any{
				"op": state, "payload": types.JSON(payload), "fail_count": gorm.Expr("fail_count + 1"),
			}).Error
		}
		return tx.Create(&types.TaskPendingOp{
			TenantID: source.TenantID, Scope: types.GitLabItemRetryScope,
			ScopeID: source.ID, TaskType: "datasource:gitlab_item", DedupKey: gitLabRetryKey(failure.ExternalID),
			Op: state, Payload: payload, FailCount: 1, EnqueuedAt: time.Now().UTC(),
		}).Error
	})
}

// ListGitLabItemFailures reads bounded unresolved receipts under the current execution fence.
func (r *DataSourceRepository) ListGitLabItemFailures(
	ctx context.Context,
	source *types.DataSource,
) ([]types.GitLabItemFailure, error) {
	var result []types.GitLabItemFailure
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		current, err := ordinarySinkExecution(tx, source.TenantID, source.KnowledgeBaseID, source.ID)
		if err != nil {
			return err
		}
		if current.Type != types.ConnectorTypeGitLab || !legacyConfigEqual(current.Config, source.Config) {
			return types.ErrStaleSyncExecution
		}
		var ops []types.TaskPendingOp
		processingHash, err := gitLabProcessingHash(tx, source)
		if err != nil {
			return err
		}
		if err := tx.Where("tenant_id=? AND scope=? AND scope_id=? AND op IN ?", source.TenantID,
			types.GitLabItemRetryScope, source.ID, []string{"pending", "attention"}).
			Order("id").Limit(1001).Find(&ops).Error; err != nil {
			return err
		}
		if len(ops) > 1000 {
			return errors.New("GitLab pending item range exceeded")
		}
		for _, op := range ops {
			var f types.GitLabItemFailure
			if err := json.Unmarshal(op.Payload, &f); err != nil {
				return err
			}
			if f.TenantID != source.TenantID || f.DataSourceID != source.ID ||
				f.KnowledgeBaseID != source.KnowledgeBaseID {
				return types.ErrStaleSyncExecution
			}
			if f.ConfigurationHash != processingHash {
				f.RetryCount = 0
				f.NextRetryAt = time.Time{}
			}
			result = append(result, f)
		}
		return nil
	})
	return result, err
}

// ResolveGitLabItemFailure retains the receipt and records its accepted or deleted disposition.
func (r *DataSourceRepository) ResolveGitLabItemFailure(
	ctx context.Context,
	source *types.DataSource,
	external, state string,
) error {
	if state != "accepted" && state != "deleted" {
		return errors.New("invalid GitLab item disposition")
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		current, err := ordinarySinkExecution(tx, source.TenantID, source.KnowledgeBaseID, source.ID)
		if err != nil {
			return err
		}
		if current.Type != types.ConnectorTypeGitLab || !legacyConfigEqual(current.Config, source.Config) {
			return types.ErrStaleSyncExecution
		}
		return tx.Model(&types.TaskPendingOp{}).
			Where("tenant_id=? AND scope=? AND scope_id=? AND dedup_key=?", source.TenantID,
				types.GitLabItemRetryScope, source.ID, gitLabRetryKey(external)).
			UpdateColumn("op", state).
			Error
	})
}
