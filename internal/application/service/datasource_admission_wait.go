package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Tencent/WeKnora/internal/feishusynccontrol"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
)

func (s *DataSourceService) waitAutomaticSourceAdmission(
	ctx context.Context, payload types.DataSourceSyncPayload, cause error,
) error {
	log, err := s.syncLogRepo.FindByID(ctx, payload.SyncLogID)
	if err != nil {
		return err
	}
	if log == nil || log.DataSourceID != payload.DataSourceID || log.TenantID != payload.TenantID {
		return errors.Join(asynq.SkipRetry, feishusynccontrol.ErrRecoveryRejected)
	}
	if log.Status != types.SyncLogStatusRunning || log.ExecutionClaimed {
		return nil // A terminal intent or another execution owns this delivery.
	}
	age := time.Since(log.StartedAt)
	wait := feishusynccontrol.AutomaticSourceWaitFor(cause, age, payload.DataSourceID)
	message := fmt.Sprintf("Feishu admission waiting; business retry budget preserved: %v", cause)
	if wait == nil {
		if age >= feishusynccontrol.AutomaticSourceWaitLimit {
			message = fmt.Sprintf("Feishu admission blocked after bounded 24h wait; checkpoint retained: %v", cause)
		} else {
			message = fmt.Sprintf("Feishu source admission refused; checkpoint retained: %v", cause)
		}
	}
	if recorder, ok := s.syncLogRepo.(interface {
		RecordAutomaticAdmissionWait(context.Context, *types.SyncLog, string, bool) (bool, error)
	}); ok {
		written, err := recorder.RecordAutomaticAdmissionWait(ctx, log, message, wait == nil)
		if err != nil || !written {
			return err
		}
	}
	if wait == nil {
		logger.Errorf(ctx, "feishu admission blocked source=%s run=%s reason=%v",
			payload.DataSourceID, payload.SyncLogID, cause)
		return errors.Join(asynq.SkipRetry, errors.New(message))
	}
	if age >= 15*time.Minute {
		logger.Warnf(ctx, "feishu admission delayed source=%s run=%s age=%s reason=%v",
			payload.DataSourceID, payload.SyncLogID, age.Round(time.Second), cause)
	}
	return wait
}
