package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func sourceRecoveryTaskID(result *sourcePreview) string {
	id := fmt.Sprintf("wiki-source-recovery-%s-cap-%d", result.Plan.PlanID, result.Plan.MaxModelCalls)
	if len(result.Plan.RebuildKnownResults) > 0 {
		id += "-rebuild-" + digest(result.Plan.RebuildKnownResults)[:16]
	}
	return id
}

func validateMissingSourcePlan(result *sourcePreview, tenant uint64, kb string) error {
	if result == nil || result.PriorPlan == nil || result.PriorPlan.ClaimedAt != nil ||
		result.PriorPlan.TenantID != tenant || result.PriorPlan.Scope != "wiki_source_recovery_plan" ||
		result.PriorPlan.ScopeID != kb || result.PriorPlan.Op != "planned" ||
		result.PriorPlan.TaskType != "wiki:source_recovery" || result.PriorPlan.DedupKey != result.Plan.PlanID ||
		result.Plan.MaxModelCalls < 0 || result.Plan.MaxModelCalls > 16 {
		return errors.New("missing trigger requires an existing unchanged recovery plan")
	}
	var prior repository.WikiSourceRecoveryPlan
	if json.Unmarshal(result.PriorPlan.Payload, &prior) != nil || digest(prior) != digest(result.Plan) {
		return errors.New("missing trigger recovery cannot change the plan identity or budget")
	}
	return nil
}

func inspectMissingSourceTrigger(ctx context.Context, db *gorm.DB, inspector *asynq.Inspector,
	queue string, result *sourcePreview, tenant uint64, kb string,
) error {
	if err := validateMissingSourcePlan(result, tenant, kb); err != nil {
		return err
	}
	_, err := inspector.GetTaskInfo(queue, sourceRecoveryTaskID(result))
	if !errors.Is(err, asynq.ErrTaskNotFound) {
		return errors.New("trigger exists or its absence cannot be verified")
	}
	var calls int64
	if err = db.WithContext(ctx).Table("physical_model_calls").
		Where("tenant_id=? AND metadata->>'recovery_plan_id'=?", tenant, result.Plan.PlanID).
		Count(&calls).Error; err != nil {
		return err
	}
	if calls != 0 {
		return errors.New("missing trigger has physical-call records; automatic replay is refused")
	}
	return nil
}

func rearmMissingSourceTrigger(ctx context.Context, db *gorm.DB, audit *repository.WikiRecoveryAudit,
	inspector *asynq.Inspector, rc *redis.Client, queue string, reviewed *sourcePreview,
) error {
	if reviewed == nil || reviewed.PriorPlan == nil {
		return errors.New("missing reviewed source plan")
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// The same plan lock fences concurrent budget changes and physical admission.
		// Never modify the original operation, claim, attempt or source counters.
		var plan types.TaskPendingOp
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).
			Where("id=? AND tenant_id=? AND scope='wiki_source_recovery_plan' AND op='planned'",
				reviewed.PriorPlan.ID, audit.TenantID).Take(&plan).Error; err != nil {
			return err
		}
		current, err := preview(
			tx, audit, reviewed.Plan.KnowledgeID, reviewed.Plan.Attempt, reviewed.Plan.MaxModelCalls,
		)
		if err != nil || current.Snapshot != reviewed.Snapshot {
			return errors.New("source stage changed before missing trigger recovery")
		}
		if err = inspectMissingSourceTrigger(
			ctx, tx, inspector, queue, current, audit.TenantID, audit.KBID,
		); err != nil {
			return err
		}
		payload, err := json.Marshal(sourceTrigger{
			TenantID: audit.TenantID, KnowledgeBaseID: audit.KBID,
			KnowledgeID: current.Plan.KnowledgeID, RecoveryPlanID: current.Plan.PlanID, Language: "zh-CN",
		})
		if err != nil {
			return err
		}
		client := asynq.NewClientFromRedisClient(rc)
		_, err = client.EnqueueContext(ctx, asynq.NewTask(types.TypeWikiIngest, payload),
			asynq.Queue(queue), asynq.TaskID(sourceRecoveryTaskID(current)),
			asynq.MaxRetry(0), asynq.Timeout(time.Hour))
		if err != nil {
			return errors.New("missing trigger admission acknowledgement unavailable; inspect the stable task ID")
		}
		return nil
	})
}
