package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Tencent/WeKnora/internal/feishusafety"
	"github.com/Tencent/WeKnora/internal/feishusynccontrol"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
)

func (s *DataSourceService) executionRepo() (interfaces.SyncExecutionRepository, error) {
	r, ok := s.syncLogRepo.(interfaces.SyncExecutionRepository)
	if !ok {
		return nil, errors.New("sync repository does not support execution fencing")
	}
	return r, nil
}

// ProcessSync claims a DB-issued generation before touching a connector. Queue
// IDs and retry counters are never ownership. Duplicate deliveries do no work.
func (s *DataSourceService) ProcessSync(ctx context.Context, task *asynq.Task) (runErr error) {
	var payload types.DataSourceSyncPayload
	if err := json.Unmarshal(task.Payload(), &payload); err != nil {
		return fmt.Errorf("%w: invalid sync payload", asynq.SkipRetry)
	}
	_, nativeBudget := asynq.GetRetryCount(ctx)
	maxRetry, _ := asynq.GetMaxRetry(ctx)
	if _, limit, ok := types.TaskRetryMetadataFromContext(ctx); ok {
		maxRetry, nativeBudget = limit, true
	}
	if types.IsGeneralSyncWorker(ctx) || nativeBudget {
		source, err := s.dsRepo.FindByID(ctx, payload.DataSourceID)
		if err != nil {
			return err
		}
		if source == nil || source.TenantID != payload.TenantID {
			return fmt.Errorf("%w: invalid source binding", asynq.SkipRetry)
		}
		if types.FeishuConnectorType(source.Type) {
			if types.IsGeneralSyncWorker(ctx) {
				return errors.Join(asynq.SkipRetry, types.ErrGeneralSyncCapacityReserved)
			}
		} else {
			ctx = types.WithGeneralSyncRetryBudget(ctx, maxRetry)
		}
	}
	repo, err := s.executionRepo()
	if err != nil {
		return err
	}
	work, automatic, prepareErr := feishusynccontrol.PrepareAutomaticSourceExecution(
		ctx, payload.DataSourceID, payload.SyncLogID, payload.TenantID)
	if automatic {
		if errors.Is(prepareErr, types.ErrStaleSyncExecution) {
			return nil // Duplicate/terminal delivery is never a new execution.
		}
		if prepareErr != nil {
			if errors.Is(prepareErr, feishusynccontrol.ErrNotReady) {
				return s.waitAutomaticSourceAdmission(ctx, payload, prepareErr)
			}
			if !syncTaskCanRetry(ctx, prepareErr) {
				if finalizer, ok := repo.(interface {
					FinalizeReleasedExecution(context.Context, *types.SyncLog) (bool, error)
				}); ok {
					snapshot, readErr := s.syncLogRepo.FindByID(ctx, payload.SyncLogID)
					if readErr != nil {
						return readErr
					}
					if snapshot != nil && snapshot.DataSourceID == payload.DataSourceID &&
						snapshot.TenantID == payload.TenantID {
						if _, finishErr := finalizer.FinalizeReleasedExecution(ctx, snapshot); finishErr != nil {
							return finishErr
						}
					}
				}
			}
			return prepareErr // Finite ordinary retry; no implicit SkipRetry/archive.
		}
		ctx = work
	}
	e, claimed, err := repo.ClaimExecution(ctx, payload.DataSourceID, payload.SyncLogID, payload.TenantID)
	if err != nil {
		if automatic && errors.Is(err, feishusynccontrol.ErrNotReady) {
			return s.waitAutomaticSourceAdmission(ctx, payload, err)
		}
		return err
	}
	if !claimed {
		logger.Infof(ctx, "sync ds=%s run=%s phase=claim category=duplicate_or_terminal",
			payload.DataSourceID, payload.SyncLogID)
		return nil
	}
	ctx = types.WithLegacyReceiptSet(types.WithSyncExecution(ctx, e))
	var reconciliationErr error
	if payload.ReconciliationPolicyID != "" {
		if !payload.ForceFull || payload.Trigger != "source_reconciliation" {
			reconciliationErr = feishusynccontrol.ErrRecoveryRejected
		} else {
			ctx, reconciliationErr = feishusynccontrol.RestoreSourceReconciliation(
				ctx, payload.DataSourceID, payload.ReconciliationPolicyID)
		}
	}
	workerCtx, cancel := context.WithCancel(ctx)
	if feishusafety.Enabled() {
		if source, readErr := s.dsRepo.FindByID(ctx, payload.DataSourceID); readErr == nil {
			workerCtx = feishusafety.LegacyContext(workerCtx, source.Type, source.ID)
			if feishusafety.Scoped(workerCtx) {
				untrack := feishusynccontrol.Track(cancel)
				defer untrack()
			}
		}
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-workerCtx.Done():
				return
			case <-ticker.C:
				beatCtx, beatCancel := context.WithTimeout(workerCtx, 10*time.Second)
				valid, beatErr := repo.HeartbeatExecution(beatCtx, e)
				beatCancel()
				if beatErr != nil || !valid {
					cancel()
					return
				}
			}
		}
	}()
	defer func() {
		panicked := recover() != nil
		if panicked {
			runErr = errors.New("sync worker panicked")
		}
		if panicked && feishusafety.Scoped(workerCtx) && feishusafety.Default() != nil {
			// An unclassified process panic is a global unknown-state incident.
			// Ordinary source/business errors retain their own retry and do not
			// stop unrelated sources. Transport/controller own other global trips.
			tripCtx, tripCancel := context.WithTimeout(context.Background(), time.Second)
			_ = feishusafety.Default().Trip(tripCtx, "sync_execution_panicked")
			tripCancel()
		}
		close(stop)
		cancel()
		<-done
		// Timeout/panic/storage failure must release only THIS generation using
		// a fresh bounded DB context, not the canceled network context.
		finishCtx, finishCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer finishCancel()
		log, readErr := s.syncLogRepo.FindByID(finishCtx, e.SyncLogID)
		if readErr != nil {
			if runErr == nil {
				runErr = readErr
			}
			return
		}
		// Admission failures may already have released the execution while
		// retaining running for a retry. On a terminal delivery finalize only
		// this observed, released generation; never reacquire it to write.
		if log.Status == types.SyncLogStatusRunning && !log.ExecutionClaimed &&
			log.ExecutionGeneration == e.Generation && !syncTaskCanRetry(ctx, runErr) {
			if finalizer, ok := repo.(interface {
				FinalizeReleasedExecution(context.Context, *types.SyncLog) (bool, error)
			}); ok {
				if _, err := finalizer.FinalizeReleasedExecution(finishCtx, log); err != nil {
					runErr = err
				}
			}
			return
		}
		if log.Status != types.SyncLogStatusRunning || !log.ExecutionClaimed ||
			log.ExecutionGeneration != e.Generation {
			if log.ExecutionGeneration != e.Generation || errors.Is(runErr, types.ErrStaleSyncExecution) {
				runErr = nil
			}
			return
		}
		if runErr == nil {
			runErr = errors.New("sync attempt ended without finalization")
		}
		ds, readErr := s.dsRepo.FindByID(finishCtx, e.DataSourceID)
		if readErr != nil {
			if runErr == nil {
				runErr = readErr
			}
			return
		}
		log.Status = types.SyncLogStatusFailed
		log.FinishedAt = timePtr(time.Now().UTC())
		log.ErrorMessage = "Sync execution interrupted"
		ds.ErrorMessage = log.ErrorMessage
		ds.Status = types.DataSourceStatusError
		if syncTaskCanRetry(ctx, runErr) {
			log.Status = types.SyncLogStatusRunning
			log.FinishedAt = nil
		}
		valid, writeErr := repo.WriteExecution(finishCtx, e, ds, log, true)
		if writeErr != nil {
			runErr = writeErr
			return
		}
		if !valid {
			runErr = nil
		}
	}()
	if reconciliationErr != nil {
		return errors.Join(asynq.SkipRetry, reconciliationErr)
	}
	return s.processSyncAttempt(workerCtx, task)
}

func (s *DataSourceService) checkSyncExecution(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// Pure item-classification unit callers do not carry execution context;
	// production ProcessSync always supplies it before any connector call.
	e, ok := types.SyncExecutionFromContext(ctx)
	if !ok {
		return nil
	}
	repo, err := s.executionRepo()
	if err != nil {
		return err
	}
	valid, err := repo.HeartbeatExecution(ctx, e)
	if err != nil {
		return err
	}
	if !valid {
		return types.ErrStaleSyncExecution
	}
	return nil
}

func syncTaskCanRetry(ctx context.Context, err error) bool {
	if err == nil || errors.Is(err, asynq.SkipRetry) || errors.Is(err, types.ErrStaleSyncExecution) ||
		errors.Is(err, ErrFeishuSharingApproval) {
		return false
	}
	if limit, bounded := types.GeneralSyncRetryBudget(ctx); bounded {
		if owner, ok := types.SyncExecutionFromContext(ctx); ok && owner.Generation > limit {
			return false
		}
	}
	attempt, maxRetry, ok := types.TaskRetryMetadataFromContext(ctx)
	if !ok {
		attempt, ok = asynq.GetRetryCount(ctx)
		maxRetry, _ = asynq.GetMaxRetry(ctx)
	}
	return ok && attempt < maxRetry
}

func (s *DataSourceService) writeSyncExecution(
	ctx context.Context, ds *types.DataSource, log *types.SyncLog, release bool,
) error {
	e, ok := types.SyncExecutionFromContext(ctx)
	if !ok {
		return errors.New("missing sync execution ownership")
	}
	repo, err := s.executionRepo()
	if err != nil {
		return err
	}
	valid, err := repo.WriteExecution(ctx, e, ds, log, release)
	if err != nil {
		return err
	}
	if !valid {
		logger.Infof(ctx, "sync ds=%s run=%s phase=write category=stale_result_discarded", e.DataSourceID, e.SyncLogID)
		return types.ErrStaleSyncExecution
	}
	return nil
}

// Connector/application failures already consumed request-layer retries. They
// terminate the logical run, rather than replaying the sync on another queue retry.
func (s *DataSourceService) failSyncAttempt(
	ctx context.Context, ds *types.DataSource, log *types.SyncLog, cause error, message string,
) error {
	if errors.Is(cause, errSourceConsentPending) {
		// Discard the obsolete execution; the next existing scheduled run binds
		// the recorded new consent. Never publish its candidate or quarantine a
		// known same-account authorization transition as document revocation.
		return s.updateSyncRunResult(ctx, ds, log, &types.SyncResult{}, nil,
			types.SyncLogStatusDeferred, "Feishu authorization update pending",
			ds.Status == types.DataSourceStatusPaused)
	}
	terminalErr := errors.Join(asynq.SkipRetry, cause)
	if errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded) ||
		(safeLegacyIncrementalEnabled() && legacyWikiDrive(ds.Type) && !legacyFetchNeedsHold(cause)) {
		// The batch connector may return a resumable cursor with its error.
		// Persist that snapshot through the same fence, even after network cancel.
		dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if err := s.writeSyncExecution(dbCtx, ds, log, false); err != nil {
			return err
		}
		return cause // infrastructure timeout: wrapper releases/retries the attempt
	}
	if err := s.updateSyncRunResult(ctx, ds, log, &types.SyncResult{}, nil,
		types.SyncLogStatusFailed, message, ds.Status == types.DataSourceStatusPaused); err != nil {
		return err
	}
	return terminalErr
}
