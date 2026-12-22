package repository

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

func wikiResult(tx *gorm.DB, c types.WikiProgressClaim) *gorm.DB {
	return tx.Model(&types.WikiIngestResult{}).
		Where("tenant_id=? AND knowledge_base_id=? AND knowledge_id=? AND pending_op_id=?",
			c.TenantID, c.KnowledgeBaseID, c.KnowledgeID, c.PendingOpID)
}

// Charge the durable operation before Map, including attempts that never save a
// plan, lose their worker or fail during publication. Queue delivery is free.
func (r *taskPendingOpsRepository) ReserveWikiAttempt(
	ctx context.Context,
	c types.WikiProgressClaim,
	limit int,
) (count int, allowed bool, err error) {
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := lockWikiProgressClaims(tx, []types.WikiProgressClaim{c}, true); err != nil {
			return err
		}
		if _, err := wikiSourceAttemptSnapshot(tx, c, false); err != nil {
			return err
		}
		row, err := lockWikiClaim(tx, c)
		if err != nil {
			return err
		}
		count = row.FailCount
		if c.Op == wikiProgressIngestOp {
			var stopping int64
			if err := wikiResult(tx, c).Where("status=?", "stopping").Count(&stopping).Error; err != nil {
				return err
			}
			if stopping > 0 {
				return nil
			}
		}
		if count < limit {
			count++
			if err = tx.Model(row).Update("fail_count", count).Error; err != nil {
				return err
			}
			allowed = true
		}
		if c.Op != wikiProgressIngestOp {
			return nil
		}
		updated := wikiResult(tx, c).Updates(map[string]any{"attempts": count, "status": "running"})
		if updated.Error != nil || updated.RowsAffected > 0 {
			return updated.Error
		}
		// A fresh source supersedes the previous result. A manual resume has
		// already rebound the result to this op and retains cumulative usage.
		return tx.Save(
			&types.WikiIngestResult{
				KnowledgeID:     c.KnowledgeID,
				TenantID:        c.TenantID,
				KnowledgeBaseID: c.KnowledgeBaseID,
				SourceAttempt:   c.SourceAttempt,
				PendingOpID:     c.PendingOpID,
				Status:          "running",
				Attempts:        count,
			},
		).Error
	})
	return
}

// Every contributor must have budget. Contention before the slug lock never
// enters this transaction. A corrective rewrite spends the same page budget.
func (r *taskPendingOpsRepository) ReserveWikiPage(
	ctx context.Context,
	commit types.WikiPageProgressCommit,
	limit int,
	correction bool,
) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		_, pages, err := lockWikiPageProgress(tx, commit)
		if err != nil {
			return err
		}
		for _, p := range pages {
			if p.Applied {
				return types.ErrWikiProgressAlreadyApplied
			}
			if p.Attempts >= limit || (correction && p.Correction) {
				return types.ErrWikiPageBudget
			}
			fields := map[string]any{"attempts": p.Attempts + 1, "correction": p.Correction || correction}
			if err := tx.Model(&p).Updates(fields).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// Only actual provider requests reach here (cache hits do not). A shared
// request is visible on each participating document. Never sum across docs.
func (r *taskPendingOpsRepository) RecordWikiUsage(
	ctx context.Context,
	claims []types.WikiProgressClaim,
	calls, tokens int,
) error {
	if len(claims) == 0 {
		return nil
	}
	ordered, err := orderedWikiClaims(claims)
	if err != nil {
		return err
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, c := range ordered {
			if c.Op != wikiProgressIngestOp {
				continue
			}
			if _, err := lockWikiClaim(tx, c); err != nil {
				return err
			}
			fields := map[string]any{"model_calls": gorm.Expr("model_calls + ?", calls)}
			if tokens > 0 {
				fields["reported_calls"] = gorm.Expr("reported_calls + 1")
				fields["tokens"] = gorm.Expr("tokens + ?", tokens)
			}
			update := wikiResult(tx, c).Updates(fields)
			if update.Error != nil {
				return update.Error
			}
			if update.RowsAffected != 1 {
				return types.ErrWikiProgressClaimLost
			}
		}
		return nil
	})
}

// Archive and release the source subtask in the same transaction. Only the
// original queue payload goes to the general task inspector.
func saveWikiOutcome(
	tx *gorm.DB,
	c types.WikiProgressClaim,
	row *types.TaskPendingOp,
	state *types.WikiIngestPlanState,
	reason string,
) error {
	done, retries := 0, 0
	for _, p := range state.Pages {
		retries += max(0, p.Attempts-1)
		if p.Applied && p.EffectsDone {
			done++
		}
	}
	fields := map[string]any{
		"status":         "completed",
		"page_retries":   retries,
		"pages_done":     done,
		"pages_total":    len(state.Pages),
		"last_error":     reason,
		"checkpoint":     nil,
		"dead_letter_id": nil,
	}
	if len(state.Pages) == 0 {
		fields["status"] = "skipped"
	}
	if reason != "" {
		dl := types.TaskDeadLetter{
			TenantID:  c.TenantID,
			TaskType:  row.TaskType,
			Scope:     row.Scope,
			ScopeID:   row.ScopeID,
			RelatedID: c.KnowledgeID,
			Payload:   row.Payload,
			LastError: reason,
			FailCount: row.FailCount,
			FailedAt:  time.Now().UTC(),
		}
		if err := tx.Create(&dl).Error; err != nil {
			return err
		}
		fields["dead_letter_id"] = dl.ID
		fields["status"] = "failed"
		if done > 0 {
			fields["status"] = "partial"
		}
		if state.Plan != nil {
			raw, err := json.Marshal(state)
			if err != nil {
				return err
			}
			fields["checkpoint"] = json.RawMessage(raw)
		}
	}
	if c.Op != wikiProgressIngestOp {
		return nil
	}
	return wikiResult(tx, c).Updates(fields).Error
}

func (r *taskPendingOpsRepository) DrainWikiIngest(
	ctx context.Context, kbID string, staleBefore time.Time,
) ([]string, error) {
	return r.drainUnclaimed(ctx, types.TypeWikiIngest, types.TaskScopeKnowledgeBase,
		kbID, wikiProgressIngestOp, staleBefore, archiveDisabledWiki)
}

// Untouched automatic work has no result or checkpoint. Only load payloads
// for tracked documents, including manual retries awaiting their first run.
func archiveDisabledWiki(tx *gorm.DB, ids []int64) error {
	var rows []types.TaskPendingOp
	if err := tx.Joins(`JOIN wiki_ingest_results w ON w.pending_op_id = task_pending_ops.id
		AND w.tenant_id = task_pending_ops.tenant_id AND w.knowledge_base_id = task_pending_ops.scope_id
		AND w.knowledge_id = task_pending_ops.dedup_key`).
		Where("task_pending_ops.id IN ?", ids).Find(&rows).Error; err != nil {
		return err
	}
	for i := range rows {
		if err := archiveDisabledDocument(tx, &rows[i]); err != nil {
			return err
		}
	}
	return nil
}

// Deleting the queue row cascades to the plan and receipts. Archive them in
// the same transaction, including any fallback saved while archival was down.
func archiveDisabledDocument(tx *gorm.DB, row *types.TaskPendingOp) error {
	c := types.WikiProgressClaim{
		PendingOpID: row.ID, TenantID: row.TenantID, KnowledgeBaseID: row.ScopeID,
		KnowledgeID: row.DedupKey, Op: row.Op,
	}
	var result types.WikiIngestResult
	if err := wikiResult(tx, c).Take(&result).Error; err != nil {
		return err
	}
	var op struct {
		Attempt int `json:"attempt"`
	}
	if err := json.Unmarshal(row.Payload, &op); err != nil {
		return err
	}
	c.Attempt = op.Attempt
	state, err := readWikiPlanTx(tx, c)
	if err != nil {
		return err
	}
	if state.Plan == nil && len(result.Checkpoint) > 0 {
		if err := json.Unmarshal(result.Checkpoint, state); err != nil {
			return err
		}
	}
	reason := "Automatic Wiki generation was disabled. Enable it and retry to resume"
	if result.Status == "stopping" && result.LastError != "" {
		reason = result.LastError
	}
	return saveWikiOutcome(tx, c, row, state, reason)
}

func resumeWikiCheckpoint(tx *gorm.DB, row *types.TaskPendingOp, dlID int64, attempt int) error {
	var result types.WikiIngestResult
	err := tx.Where("tenant_id=? AND knowledge_base_id=? AND knowledge_id=? AND dead_letter_id=?",
		row.TenantID, row.ScopeID, row.DedupKey, dlID).
		Take(&result).
		Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		// Legacy archives have no plan. Track the restored operation so disabling
		// generation before its first delivery can still put it back.
		return tx.Save(&types.WikiIngestResult{
			KnowledgeID: row.DedupKey, TenantID: row.TenantID,
			KnowledgeBaseID: row.ScopeID, PendingOpID: row.ID, SourceAttempt: attempt, Status: "pending",
		}).Error
	}
	if err != nil {
		return err
	}
	if len(result.Checkpoint) > 0 {
		var state types.WikiIngestPlanState
		if err := json.Unmarshal(result.Checkpoint, &state); err != nil {
			return err
		}
		p := state.Plan
		if p == nil || p.KnowledgeID != row.DedupKey || p.KnowledgeBaseID != row.ScopeID ||
			p.TenantID != row.TenantID ||
			p.SourceAttempt != result.SourceAttempt ||
			p.PendingOpID != result.PendingOpID {
			return types.ErrWikiProgressOwnerGone
		}
		p.LockWaits = 0
		p.PendingOpID = row.ID
		if err := tx.Create(p).Error; err != nil {
			return err
		}
		for i := range state.Pages {
			page := &state.Pages[i]
			page.PendingOpID = row.ID
			page.Attempts = 0
			page.Correction = false
		}
		if len(state.Pages) > 0 {
			if err := tx.CreateInBatches(state.Pages, 100).Error; err != nil {
				return err
			}
		}
	}
	return tx.Model(&result).
		Updates(map[string]any{
			"pending_op_id": row.ID, "status": "pending", "attempts": 0, "page_retries": 0,
			"checkpoint": nil, "dead_letter_id": nil, "last_error": "",
		}).
		Error
}

// Refund only a lock-only delivery, atomically with releasing the claim.
// The independent wait counter survives worker restarts and limits starvation.
func (r *taskPendingOpsRepository) DeferWikiLock(
	ctx context.Context,
	c types.WikiProgressClaim,
	limit int,
) (bool, error) {
	deferred := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		row, err := lockWikiClaim(tx, c)
		if err != nil {
			return err
		}
		wait := tx.Model(&types.WikiIngestPlan{}).
			Where("pending_op_id=? AND lock_waits < ?", c.PendingOpID, limit).
			Update("lock_waits", gorm.Expr("lock_waits + 1"))
		if wait.Error != nil || wait.RowsAffected == 0 {
			return wait.Error
		}
		attempts := max(0, row.FailCount-1)
		fields := map[string]any{"attempts": attempts, "status": "pending"}
		if err := wikiResult(tx, c).Updates(fields).Error; err != nil {
			return err
		}
		deferred = true
		return tx.Model(row).Updates(map[string]any{"claimed_at": nil, "fail_count": attempts}).Error
	})
	return deferred, err
}
