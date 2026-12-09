package main

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func validateZeroBudgetArchive(info *asynq.TaskInfo, taskID string, result *sourcePreview,
	tenant uint64, kb string,
) error {
	if info == nil || info.ID != taskID || len(taskID) > 512 || info.State != asynq.TaskStateArchived ||
		info.Type != types.TypeWikiIngest || info.MaxRetry != 0 || result.Plan.MaxModelCalls != 0 ||
		result.PriorPlan == nil || result.PriorPlan.ClaimedAt != nil || result.PriorPlan.Op != "planned" ||
		result.PriorPlan.TenantID != tenant ||
		result.PriorPlan.ScopeID != kb || result.PriorPlan.Scope != "wiki_source_recovery_plan" {
		return errors.New("rearm requires an exact archived source trigger and an existing zero-budget plan")
	}
	var prior repository.WikiSourceRecoveryPlan
	var payload sourceTrigger
	if json.Unmarshal(result.PriorPlan.Payload, &prior) != nil || digest(prior) != digest(result.Plan) ||
		json.Unmarshal(info.Payload, &payload) != nil || payload.TenantID != tenant ||
		payload.KnowledgeBaseID != kb || payload.KnowledgeID != result.Plan.KnowledgeID ||
		payload.RecoveryPlanID != result.Plan.PlanID {
		return errors.New("archived trigger or prior plan identity mismatch")
	}
	return nil
}

func inspectZeroBudgetArchive(ctx context.Context, db *gorm.DB, inspector *asynq.Inspector, queue, taskID string,
	result *sourcePreview, tenant uint64, kb string,
) (*asynq.TaskInfo, error) {
	info, err := inspector.GetTaskInfo(queue, taskID)
	if err != nil {
		return nil, errors.New("cannot inspect the exact archived trigger")
	}
	if err = validateZeroBudgetArchive(info, taskID, result, tenant, kb); err != nil {
		return nil, err
	}
	var calls int64
	if err = db.WithContext(ctx).Table("physical_model_calls").
		Where("tenant_id=? AND metadata->>'recovery_plan_id'=?", tenant, result.Plan.PlanID).
		Count(&calls).Error; err != nil {
		return nil, err
	}
	if calls != 0 {
		return nil, errors.New("zero-budget archive has physical-call records; reconcile before rearming")
	}
	return info, nil
}

func rearmZeroBudgetArchive(ctx context.Context, db *gorm.DB, audit *repository.WikiRecoveryAudit,
	inspector *asynq.Inspector, queue string, reviewed *sourcePreview, archived *asynq.TaskInfo,
) error {
	if reviewed == nil || reviewed.PriorPlan == nil || archived == nil {
		return errors.New("missing reviewed zero-budget source archive")
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Fence concurrent plan budget edits without locking the source claim:
		// the ordinary worker must remain able to claim after Redis admission.
		var plan types.TaskPendingOp
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).
			Where("id=? AND tenant_id=? AND scope='wiki_source_recovery_plan' AND op='planned'",
				reviewed.PriorPlan.ID, audit.TenantID).Take(&plan).Error; err != nil {
			return err
		}
		current, err := preview(tx, audit, reviewed.Plan.KnowledgeID, reviewed.Plan.Attempt, 0)
		if err != nil || current.Snapshot != reviewed.Snapshot {
			return errors.New("source stage changed before archived rearm")
		}
		info, err := inspectZeroBudgetArchive(
			ctx, tx, inspector, queue, archived.ID, current, audit.TenantID, audit.KBID)
		if err != nil || digest(info) != digest(archived) {
			return errors.New("archived trigger changed before rearm")
		}
		if err = inspector.RunTask(queue, info.ID); err != nil {
			return errors.New("archive rearm acknowledgement unavailable; inspect the exact task before retrying")
		}
		return nil
	})
}
