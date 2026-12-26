package datasource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/runtime"
	"github.com/Tencent/WeKnora/internal/tracing/langfuse"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"github.com/robfig/cron/v3"
)

const (
	schedulePubSubChannelBase = "weknora:datasource_scheduler:changed"
	schedulePubSubPublishTTL  = 2 * time.Second
	schedulePubSubMaxBackoff  = 30 * time.Second
	scheduleReconcileInterval = 5 * time.Minute
	scheduleReconcileRetries  = 3

	scheduleActionUpsert = "upsert"
	scheduleActionRemove = "remove"
)

type scheduleChangeMessage struct {
	Action       string `json:"action"`
	DataSourceID string `json:"data_source_id"`
	OriginID     string `json:"origin_id"`
}

func schedulePubSubChannel() string {
	if ns := strings.TrimSpace(os.Getenv("WEKNORA_REDIS_NAMESPACE")); ns != "" {
		return schedulePubSubChannelBase + ":" + ns
	}
	return schedulePubSubChannelBase
}

var syncScheduleParser = cron.NewParser(
	cron.Second | cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor,
)

// ValidateSyncSchedule accepts the same syntax as the scheduler. An empty
// schedule disables automatic sync and remains valid for manual-only sources.
func ValidateSyncSchedule(schedule string) error {
	if schedule == "" {
		return nil
	}
	if _, err := syncScheduleParser.Parse(schedule); err != nil {
		return fmt.Errorf("invalid cron expression %q: %w", schedule, err)
	}
	return nil
}

// Scheduler manages cron-based periodic sync for data sources.
//
// robfig/cron fires at absolute wall-clock times (e.g. "0 0 * * * *" always fires
// at the top of every hour regardless of when the process started). So multiple
// instances will fire at the same moment. Dedup is handled by two layers:
//
//  1. HasRunningSync — if a previous sync is still running, skip (prevent overlap).
//  2. asynq.TaskID  — deterministic ID per (dataSourceID, minute). Redis ensures
//     only one task with a given ID is enqueued. Losers get ErrTaskIDConflict.
//
// When Redis is attached via WithRedis, AddOrUpdate and Remove broadcast schedule
// mutations over Redis Pub/Sub so peer replicas converge immediately without
// waiting for a restart. Reconnections trigger a full DB reconciliation so no
// mutation missed during a transient Redis blip leaves a stale cron entry.
type Scheduler struct {
	cron         *cron.Cron
	dsRepo       interfaces.DataSourceRepository
	syncLogRepo  interfaces.SyncLogRepository
	taskEnqueuer interfaces.TaskEnqueuer
	rdb          *redis.Client
	instanceID   string

	mu            sync.Mutex
	entries       map[string]cron.EntryID // dataSourceID → cron entry ID
	schedules     map[string]string       // dataSourceID → active cron spec
	mutationEpoch uint64                  // incremented on every local mutation to fence stale DB reads
	pubCancel     context.CancelFunc
	pubDone       chan struct{}
}

// NewScheduler creates a new Scheduler.
func NewScheduler(
	dsRepo interfaces.DataSourceRepository,
	syncLogRepo interfaces.SyncLogRepository,
	taskEnqueuer interfaces.TaskEnqueuer,
) *Scheduler {
	return &Scheduler{
		cron: cron.New(cron.WithParser(syncScheduleParser), cron.WithChain(
			cron.Recover(cron.DefaultLogger),
		)),
		dsRepo:       dsRepo,
		syncLogRepo:  syncLogRepo,
		taskEnqueuer: taskEnqueuer,
		instanceID:   uuid.NewString(),
		entries:      make(map[string]cron.EntryID),
		schedules:    make(map[string]string),
	}
}

// WithRedis attaches a shared Redis client for cross-replica schedule sync.
// Passing nil leaves the scheduler in single-instance mode (Lite).
func (s *Scheduler) WithRedis(rdb *redis.Client) *Scheduler {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rdb = rdb
	return s
}

// Start loads all active data sources from the database and registers their
// cron schedules. Then starts the cron runner in the background, plus the
// Redis Pub/Sub listener when Redis is configured.
func (s *Scheduler) Start(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	dataSources, err := s.dsRepo.FindActive(ctx)
	if err != nil {
		return fmt.Errorf("load active data sources: %w", err)
	}

	for _, ds := range dataSources {
		if ds.SyncSchedule == "" {
			continue
		}
		if err := s.addEntry(ds); err != nil {
			logger.Warnf(ctx, "[Scheduler] failed to register cron for ds=%s schedule=%q: %v",
				ds.ID, ds.SyncSchedule, err)
		}
	}
	// Retention also runs for paused and manual-only sources. Reuse this
	// runner so StopWithin waits for cleanup along with in-flight sync jobs.
	if _, err := s.cron.AddJob("@daily", cron.NewChain(
		cron.SkipIfStillRunning(cron.DefaultLogger),
	).Then(cron.FuncJob(s.cleanupSyncLogs))); err != nil {
		return fmt.Errorf("register sync log retention: %w", err)
	}

	s.cron.Start()
	s.startSubscriber(ctx)
	logger.Infof(ctx, "[Scheduler] started with %d cron entries", s.EntryCount())
	return nil
}

func (s *Scheduler) startSubscriber(ctx context.Context) {
	s.mu.Lock()
	if s.rdb == nil || s.pubCancel != nil {
		s.mu.Unlock()
		return
	}
	rdb := s.rdb
	subCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	s.pubCancel = cancel
	s.pubDone = done
	s.mu.Unlock()

	go s.runSubscribeLoop(subCtx, rdb, done)
}

func (s *Scheduler) runSubscribeLoop(ctx context.Context, rdb *redis.Client, done chan struct{}) {
	defer close(done)
	channel := schedulePubSubChannel()
	logger.Infof(ctx, "[Scheduler] subscribed to %s (instance=%s)", channel, s.instanceID[:8])

	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		sub := rdb.Subscribe(ctx, channel)
		// ChannelWithSubscriptions surfaces every *redis.Subscription event —
		// both initial subscribe and every internal go-redis reconnect — unlike
		// sub.Channel(), which silently swallows reconnect confirmations.
		ch := sub.ChannelWithSubscriptions()
		closedEarly := s.consumeSubEvents(ctx, sub, ch, &backoff)
		_ = sub.Close()
		if ctx.Err() != nil {
			return
		}
		if closedEarly {
			select {
			case <-time.After(backoff):
			case <-ctx.Done():
				return
			}
			if backoff < schedulePubSubMaxBackoff {
				backoff = min(backoff*2, schedulePubSubMaxBackoff)
			}
		}
	}
}

func (s *Scheduler) consumeSubEvents(
	ctx context.Context,
	sub *redis.PubSub,
	ch <-chan any,
	backoff *time.Duration,
) bool {
	// Close the subscription immediately on ctx cancellation so go-redis's
	// internal reader unblocks promptly even if Redis is stalled mid-handshake.
	stopClose := context.AfterFunc(ctx, func() {
		_ = sub.Close()
	})
	defer stopClose()

	// Low-frequency periodic reconciliation backstops transient Publish or
	// reconnect-time FindActive failures so peers always converge to DB truth.
	reconcileTicker := time.NewTicker(scheduleReconcileInterval)
	defer reconcileTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			return false
		case <-reconcileTicker.C:
			s.reconcileFromDB(ctx)
		case item, ok := <-ch:
			if !ok {
				return true
			}
			switch v := item.(type) {
			case *redis.Subscription:
				if v.Kind == "subscribe" {
					*backoff = time.Second
					// Reconcile against DB on initial readiness and on every
					// reconnect so mutations missed while disconnected converge.
					s.reconcileFromDB(ctx)
				}
			case *redis.Message:
				var m scheduleChangeMessage
				if err := json.Unmarshal([]byte(v.Payload), &m); err != nil {
					logger.Warnf(ctx, "[Scheduler] bad pubsub payload: %v", err)
					continue
				}
				if m.OriginID == s.instanceID || m.DataSourceID == "" {
					continue
				}
				s.applyRemoteChange(ctx, m)
			}
		}
	}
}

func (s *Scheduler) currentEpoch() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mutationEpoch
}

func (s *Scheduler) applyRemoteChange(ctx context.Context, m scheduleChangeMessage) {
	if m.Action != scheduleActionUpsert && m.Action != scheduleActionRemove {
		return
	}
	// Always converge to current DB state (including for "remove" notices) so
	// an out-of-order pause notification from another replica cannot undo a
	// newer resume that already committed to the database.
	if s.dsRepo == nil {
		if m.Action == scheduleActionRemove {
			s.removeLocal(m.DataSourceID)
		}
		return
	}
	for attempt := 0; attempt < scheduleReconcileRetries; attempt++ {
		startEpoch := s.currentEpoch()
		ds, err := s.dsRepo.FindByID(ctx, m.DataSourceID)
		if err != nil {
			if errors.Is(err, ErrDataSourceNotFound) {
				if s.removeLocalIfEpoch(m.DataSourceID, startEpoch) {
					return
				}
				continue
			}
			if ctx.Err() == nil {
				logger.Warnf(ctx, "[Scheduler] reload ds=%s after remote %s failed: %v",
					m.DataSourceID, m.Action, err)
			}
			return
		}
		if ds == nil || ds.Status != types.DataSourceStatusActive || ds.SyncSchedule == "" {
			if s.removeLocalIfEpoch(m.DataSourceID, startEpoch) {
				return
			}
			continue
		}
		applied, err := s.upsertLocalIfEpoch(ds, startEpoch)
		if err != nil {
			logger.Warnf(ctx, "[Scheduler] apply remote schedule for ds=%s failed: %v", ds.ID, err)
			return
		}
		if applied {
			return
		}
	}
}

// reconcileFromDB aligns local cron entries with active rows in the database
// without churning entries whose schedule is unchanged. Uses mutationEpoch to
// avoid overwriting a concurrent local AddOrUpdate/Remove with a stale snapshot.
func (s *Scheduler) reconcileFromDB(ctx context.Context) {
	if s.dsRepo == nil {
		return
	}
	for attempt := 0; attempt < scheduleReconcileRetries; attempt++ {
		startEpoch := s.currentEpoch()
		dataSources, err := s.dsRepo.FindActive(ctx)
		if err != nil {
			if ctx.Err() == nil {
				logger.Warnf(ctx, "[Scheduler] reconcile active data sources failed: %v", err)
			}
			return
		}

		desired := make(map[string]*types.DataSource, len(dataSources))
		for _, ds := range dataSources {
			if ds == nil || ds.ID == "" || ds.Status != types.DataSourceStatusActive || ds.SyncSchedule == "" {
				continue
			}
			desired[ds.ID] = ds
		}

		s.mu.Lock()
		if s.mutationEpoch != startEpoch {
			s.mu.Unlock()
			continue
		}
		for id, entryID := range s.entries {
			if _, ok := desired[id]; !ok {
				s.cron.Remove(entryID)
				delete(s.entries, id)
				delete(s.schedules, id)
			}
		}
		for id, ds := range desired {
			if cur, ok := s.schedules[id]; ok && cur == ds.SyncSchedule {
				continue
			}
			if entryID, ok := s.entries[id]; ok {
				s.cron.Remove(entryID)
				delete(s.entries, id)
				delete(s.schedules, id)
			}
			if err := s.addEntryLocked(ds); err != nil {
				logger.Warnf(ctx, "[Scheduler] reconcile cron for ds=%s schedule=%q failed: %v",
					ds.ID, ds.SyncSchedule, err)
			}
		}
		s.mu.Unlock()
		return
	}
}

func (s *Scheduler) publishChange(action, dataSourceID string) {
	s.mu.Lock()
	rdb := s.rdb
	originID := s.instanceID
	s.mu.Unlock()
	if rdb == nil || dataSourceID == "" {
		return
	}
	payload, err := json.Marshal(scheduleChangeMessage{
		Action:       action,
		DataSourceID: dataSourceID,
		OriginID:     originID,
	})
	if err != nil {
		return
	}
	pubCtx, cancel := context.WithTimeout(context.Background(), schedulePubSubPublishTTL)
	defer cancel()
	if err := rdb.Publish(pubCtx, schedulePubSubChannel(), payload).Err(); err != nil {
		logger.Warnf(pubCtx, "[Scheduler] publish %s for ds=%s failed: %v", action, dataSourceID, err)
	}
}

func (s *Scheduler) cleanupSyncLogs() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := s.syncLogRepo.CleanupOldLogs(ctx, 30); err != nil {
		logger.Warnf(ctx, "[Scheduler] sync log retention failed: %v", err)
	}
}

// Stop gracefully stops the cron runner and subscriber, waiting for running jobs to finish.
func (s *Scheduler) Stop() {
	s.StopWithin(0)
}

// StopWithin is Stop with a bound. timeout <= 0 waits until in-flight jobs and
// the Redis subscriber finish. A positive timeout lets shutdown continue so one
// long sync cannot hold every later cleanup hook, including child-process reaping.
func (s *Scheduler) StopWithin(timeout time.Duration) {
	if s == nil {
		return
	}
	s.mu.Lock()
	pubCancel, pubDone := s.pubCancel, s.pubDone
	s.pubCancel, s.pubDone = nil, nil
	s.mu.Unlock()

	if pubCancel != nil {
		pubCancel()
	}

	var cronDone <-chan struct{}
	if s.cron != nil {
		cronDone = s.cron.Stop().Done()
	}

	allDone := make(chan struct{})
	go func() {
		defer close(allDone)
		if cronDone != nil {
			<-cronDone
		}
		if pubDone != nil {
			<-pubDone
		}
	}()
	if runtime.WaitFor(allDone, timeout) {
		return
	}
	logger.Warnf(context.Background(),
		"[Scheduler] in-flight sync still running after %s; continuing shutdown", timeout)
}

// AddOrUpdate registers (or re-registers) a cron entry for the given data source
// and broadcasts the change to peer replicas when Redis is configured.
func (s *Scheduler) AddOrUpdate(ds *types.DataSource) error {
	if ds == nil {
		return nil
	}
	if err := s.upsertLocal(ds); err != nil {
		return err
	}
	if ds.Status != types.DataSourceStatusActive || ds.SyncSchedule == "" {
		s.publishChange(scheduleActionRemove, ds.ID)
	} else {
		s.publishChange(scheduleActionUpsert, ds.ID)
	}
	return nil
}

func (s *Scheduler) upsertLocal(ds *types.DataSource) error {
	// Reject an invalid replacement before removing the working entry. Inactive
	// sources must still be removable even if their stored schedule is invalid.
	if ds.Status == types.DataSourceStatusActive {
		if err := ValidateSyncSchedule(ds.SyncSchedule); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mutationEpoch++
	return s.applyUpsertLocked(ds)
}

func (s *Scheduler) upsertLocalIfEpoch(ds *types.DataSource, expectedEpoch uint64) (bool, error) {
	if ds.Status == types.DataSourceStatusActive {
		if err := ValidateSyncSchedule(ds.SyncSchedule); err != nil {
			return false, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mutationEpoch != expectedEpoch {
		return false, nil
	}
	return true, s.applyUpsertLocked(ds)
}

func (s *Scheduler) applyUpsertLocked(ds *types.DataSource) error {
	if entryID, ok := s.entries[ds.ID]; ok {
		s.cron.Remove(entryID)
		delete(s.entries, ds.ID)
		delete(s.schedules, ds.ID)
	}

	if ds.Status != types.DataSourceStatusActive || ds.SyncSchedule == "" {
		return nil
	}

	return s.addEntryLocked(ds)
}

// Remove removes the cron entry for a data source and notifies peer replicas.
func (s *Scheduler) Remove(dataSourceID string) {
	s.removeLocal(dataSourceID)
	s.publishChange(scheduleActionRemove, dataSourceID)
}

func (s *Scheduler) removeLocal(dataSourceID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mutationEpoch++
	s.removeEntryLocked(dataSourceID)
}

func (s *Scheduler) removeLocalIfEpoch(dataSourceID string, expectedEpoch uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mutationEpoch != expectedEpoch {
		return false
	}
	s.removeEntryLocked(dataSourceID)
	return true
}

func (s *Scheduler) removeEntryLocked(dataSourceID string) {
	if entryID, ok := s.entries[dataSourceID]; ok {
		s.cron.Remove(entryID)
		delete(s.entries, dataSourceID)
		delete(s.schedules, dataSourceID)
	}
}

func (s *Scheduler) addEntry(ds *types.DataSource) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.addEntryLocked(ds)
}

func (s *Scheduler) addEntryLocked(ds *types.DataSource) error {
	dsID := ds.ID
	tenantID := ds.TenantID

	entryID, err := s.cron.AddFunc(ds.SyncSchedule, func() {
		s.triggerSync(dsID, tenantID)
	})
	if err != nil {
		return fmt.Errorf("invalid cron expression %q: %w", ds.SyncSchedule, err)
	}

	s.entries[dsID] = entryID
	s.schedules[dsID] = ds.SyncSchedule
	return nil
}

// triggerSync is called by the cron runner on each tick.
//
// Layer 1 — DB: if a previous sync is still running, skip. This prevents
// overlap when a sync takes longer than the cron interval.
//
// Layer 2 — Redis: deterministic asynq.TaskID = "dssync:<dsID>:<minute>".
// Since robfig/cron fires at absolute wall-clock times, all instances trigger
// at the same minute. The first Enqueue wins; others get ErrTaskIDConflict.
func (s *Scheduler) triggerSync(dataSourceID string, tenantID uint64) {
	ctx := context.Background()

	startEpoch := s.currentEpoch()
	ds, err := s.dsRepo.FindByID(ctx, dataSourceID)
	if err != nil || ds == nil || ds.Status != types.DataSourceStatusActive || ds.SyncSchedule == "" {
		logger.Infof(ctx, "[Scheduler] skipping sync for ds=%s (not active, manual, or not found)", dataSourceID)
		if errors.Is(err, ErrDataSourceNotFound) ||
			(err == nil && (ds == nil || ds.Status != types.DataSourceStatusActive || ds.SyncSchedule == "")) {
			s.removeLocalIfEpoch(dataSourceID, startEpoch)
		}
		return
	}

	if ds.Type == types.ConnectorTypeSharePoint && !SharePointEnabled(ds.TenantID) {
		return
	}
	// Layer 1: prevent overlap with a still-running sync
	if running, _ := s.syncLogRepo.HasRunningSync(ctx, dataSourceID); running {
		logger.Infof(ctx, "[Scheduler] skipping sync for ds=%s (previous sync still running)", dataSourceID)
		return
	}

	syncLog := &types.SyncLog{
		DataSourceID: dataSourceID,
		TenantID:     tenantID,
		Status:       types.SyncLogStatusRunning,
		StartedAt:    time.Now().UTC(),
	}
	start := s.syncLogRepo.Create
	if ds.Type == types.ConnectorTypeSharePoint {
		start = s.syncLogRepo.TryStartSync
	}
	if err := start(ctx, syncLog); err != nil {
		if errors.Is(err, ErrSyncRunning) {
			return
		}
		logger.Errorf(ctx, "[Scheduler] failed to create sync log for ds=%s: %v", dataSourceID, err)
		return
	}

	payload := &types.DataSourceSyncPayload{
		DataSourceID: dataSourceID,
		TenantID:     tenantID,
		SyncLogID:    syncLog.ID,
		ForceFull:    false,
		Trigger:      "schedule",
	}
	langfuse.InjectTracing(ctx, payload)
	payloadJSON, _ := json.Marshal(payload)
	task := asynq.NewTask(types.TypeDataSourceSync, payloadJSON)

	// Layer 2: deterministic TaskID — all instances in the same minute produce the same ID
	taskID := fmt.Sprintf("dssync:%s:%s", dataSourceID, time.Now().UTC().Truncate(time.Minute).Format("200601021504"))

	_, err = s.taskEnqueuer.Enqueue(task,
		asynq.Queue(types.QueueSync),
		asynq.MaxRetry(5),
		asynq.Timeout(2*time.Hour),
		asynq.TaskID(taskID),
	)
	if err != nil {
		now := time.Now().UTC()
		syncLog.FinishedAt = &now
		if err == asynq.ErrTaskIDConflict {
			syncLog.Status = types.SyncLogStatusCanceled
			syncLog.ErrorMessage = "deduplicated: another instance enqueued first"
		} else {
			logger.Errorf(ctx, "[Scheduler] failed to enqueue sync task for ds=%s: %v", dataSourceID, err)
			syncLog.Status = types.SyncLogStatusFailed
			syncLog.ErrorMessage = fmt.Sprintf("enqueue failed: %v", err)
		}
		if saveErr := s.syncLogRepo.FinishUnqueuedSync(ctx, syncLog, nil); saveErr != nil {
			logger.Errorf(ctx, "[Scheduler] failed to settle sync %s: %v", syncLog.ID, saveErr)
		}
		return
	}

	logger.Infof(ctx, "[Scheduler] sync task enqueued for ds=%s syncLog=%s", dataSourceID, syncLog.ID)
}

// EntryCount returns the number of active cron entries (for testing/monitoring).
func (s *Scheduler) EntryCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.entries)
}
