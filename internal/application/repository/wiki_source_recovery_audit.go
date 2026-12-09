package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/models/physicalcall"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type wikiSourceRecoveryPhysicalStats struct {
	Admitted          int64  `json:"admitted_physical_calls"`
	ConfirmedSent     int64  `json:"confirmed_sent_calls"`
	UnknownDispatch   int64  `json:"unknown_dispatch_calls"`
	Unresolved        int64  `json:"unresolved_calls"`
	KnownInputTokens  *int64 `json:"known_input_tokens"`
	KnownOutputTokens *int64 `json:"known_output_tokens"`
	UnknownUsage      int64  `json:"calls_with_unknown_usage"`
}

// RecordWikiSourceRecoveryAttempt records observed business/SQL/physical-call
// postconditions, not a fabricated completion. Original source/task states are
// read only. Only the operator plan's own audit state may become ingest_applied.
func RecordWikiSourceRecoveryAttempt(ctx context.Context, repo interfaces.WikiPageRepository, planID, taskID string,
	reused physicalcall.SourceRecoveryStats, cause error, budgetDenied bool,
) error {
	r, ok := repo.(*wikiPageRepository)
	p, _ := ctx.Value(wikiGenerationProofKey{}).(*wikiGenerationProof)
	if !ok || p == nil {
		return ErrWikiCheckpointUnavailable
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		plan, err := readWikiSourceRecoveryPlan(tx, p.Tenant, p.KB, planID, true)
		if err != nil {
			return err
		}
		var physical wikiSourceRecoveryPhysicalStats
		query := `SELECT count(*) AS admitted,
 count(*) FILTER(WHERE request_written_at IS NOT NULL
 OR response_headers_received_at IS NOT NULL OR http_status IS NOT NULL) AS confirmed_sent,
 count(*) FILTER(WHERE request_written_at IS NULL AND response_headers_received_at IS NULL
 AND http_status IS NULL AND outcome<>'request_not_sent') AS unknown_dispatch,
 count(*) FILTER(WHERE outcome<>'http_success' AND NOT (` + physicalRetrySafeSQL + `)) AS unresolved,
 sum(input_tokens) AS known_input_tokens,sum(output_tokens) AS known_output_tokens,
 count(*) FILTER(WHERE input_tokens IS NULL OR output_tokens IS NULL) AS unknown_usage
 FROM physical_model_calls WHERE tenant_id=? AND metadata->>'recovery_plan_id'=?
 AND COALESCE(metadata->>'task_id','')=?`
		if err = tx.Raw(query, p.Tenant, planID, taskID).Scan(&physical).Error; err != nil {
			return err
		}
		var operations int64
		if err = tx.Table("task_pending_ops").Where("id=? AND tenant_id=?",
			plan.OperationID, p.Tenant).Count(&operations).Error; err != nil {
			return err
		}
		var source struct {
			ParseStatus, EnableStatus string
			PendingSubtasksCount      int
			DeletedAt                 *time.Time
		}
		err = tx.WithContext(types.WithLegacyKBAdminMetadata(ctx, p.KB)).Table("knowledges").
			Select("parse_status,enable_status,pending_subtasks_count,deleted_at").
			Where("id=? AND tenant_id=? AND knowledge_base_id=?", plan.KnowledgeID, p.Tenant, p.KB).Take(&source).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		done := err == nil && cause == nil && operations == 0 && source.ParseStatus == "completed" &&
			source.EnableStatus == "enabled" && source.DeletedAt == nil &&
			source.PendingSubtasksCount == 0 && physical.Unresolved == 0
		status := "unfinished"
		switch {
		case done:
			status = "ingest_applied"
		case budgetDenied:
			status = "budget_deferred"
		case errors.Is(cause, physicalcall.ErrOutcomeUnknown):
			status = "model_result_unresolved"
		}
		payload, err := json.Marshal(map[string]any{
			"plan_id": planID, "task_id": taskID, "knowledge_id": plan.KnowledgeID,
			"attempt": plan.Attempt, "original_operation_id": plan.OperationID, "source_version": plan.SourceVersion,
			"status": status, "input_count": 1, "ingest_success_count": boolInt(done),
			"unfinished_count": boolInt(!done), "operation_still_present": operations != 0,
			"document_state": source.ParseStatus, "pending_subtasks": source.PendingSubtasksCount,
			"reused": reused, "physical": physical, "mcp_coverage_verified": false, "observed_at": time.Now().UTC(),
		})
		if err != nil {
			return err
		}
		if err = tx.Create(&types.TaskPendingOp{
			TenantID: p.Tenant, Scope: "wiki_source_recovery_audit", ScopeID: p.KB,
			TaskType: "wiki:source_recovery", Op: "observed", DedupKey: uuid.NewString(),
			Payload: payload, EnqueuedAt: time.Now().UTC(),
		}).Error; err != nil {
			return err
		}
		if done {
			return tx.Model(&types.TaskPendingOp{}).
				Where("tenant_id=? AND scope='wiki_source_recovery_plan' AND scope_id=? AND "+
					"dedup_key=? AND op='planned'", p.Tenant, p.KB, planID).
				Update("op", "ingest_applied").
				Error
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
