package datasource

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func waitForCondition(t *testing.T, timeout time.Duration, check func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestSchedulerCrossReplicaPubSubSyncAndOutOfOrderDelete(t *testing.T) {
	mini := miniredis.RunT(t)
	rdbA := redis.NewClient(&redis.Options{Addr: mini.Addr()})
	rdbB := redis.NewClient(&redis.Options{Addr: mini.Addr()})
	t.Cleanup(func() {
		_ = rdbA.Close()
		_ = rdbB.Close()
	})

	sharedRepo := newFakeDataSourceRepo()
	enqueuer := &fakeTaskEnqueuer{}

	schedA := NewScheduler(sharedRepo, newFakeSyncLogRepo(), enqueuer).WithRedis(rdbA)
	schedB := NewScheduler(sharedRepo, newFakeSyncLogRepo(), enqueuer).WithRedis(rdbB)

	ctx := context.Background()
	if err := schedA.Start(ctx); err != nil {
		t.Fatalf("schedA.Start: %v", err)
	}
	t.Cleanup(func() { schedA.StopWithin(2 * time.Second) })

	if err := schedB.Start(ctx); err != nil {
		t.Fatalf("schedB.Start: %v", err)
	}
	t.Cleanup(func() { schedB.StopWithin(2 * time.Second) })

	waitForCondition(t, 2*time.Second, func() bool {
		subs, err := rdbA.PubSubNumSub(ctx, schedulePubSubChannel()).Result()
		return err == nil && subs[schedulePubSubChannel()] >= 2
	}, "both scheduler replicas to subscribe")

	// 1. Pod A creates an active scheduled data source -> Pod B picks it up.
	ds := &types.DataSource{
		ID:           "ds-replica-sync",
		TenantID:     1,
		Status:       types.DataSourceStatusActive,
		SyncSchedule: "0 */15 * * * *",
	}
	_ = sharedRepo.Create(ctx, ds)
	if err := schedA.AddOrUpdate(ds); err != nil {
		t.Fatalf("schedA.AddOrUpdate create: %v", err)
	}
	waitForCondition(t, 2*time.Second, func() bool {
		return schedB.EntryCount() == 1
	}, "Pod B to register new cron entry")

	// 2. Pod A updates the cron expression -> Pod B updates to the new spec.
	updated := &types.DataSource{
		ID:           ds.ID,
		TenantID:     1,
		Status:       types.DataSourceStatusActive,
		SyncSchedule: "0 */30 * * * *",
	}
	_ = sharedRepo.Update(ctx, updated)
	if err := schedA.AddOrUpdate(updated); err != nil {
		t.Fatalf("schedA.AddOrUpdate update: %v", err)
	}
	waitForCondition(t, 2*time.Second, func() bool {
		schedB.mu.Lock()
		defer schedB.mu.Unlock()
		return schedB.schedules[ds.ID] == "0 */30 * * * *"
	}, "Pod B to update cron schedule")

	// 3. Out-of-order upsert after DB delete (FindByID returns ErrDataSourceNotFound):
	// Pod B must remove its stale local cron entry instead of leaving it scheduled.
	_ = sharedRepo.Delete(ctx, ds.ID)
	staleUpsert, _ := json.Marshal(scheduleChangeMessage{
		Action:       scheduleActionUpsert,
		DataSourceID: ds.ID,
		OriginID:     "other-replica",
	})
	if err := rdbA.Publish(ctx, schedulePubSubChannel(), staleUpsert).Err(); err != nil {
		t.Fatalf("publish stale upsert: %v", err)
	}
	waitForCondition(t, 2*time.Second, func() bool {
		return schedB.EntryCount() == 0
	}, "Pod B to drop deleted data source on ErrDataSourceNotFound")

	// 4. Re-create, then verify a late/out-of-order "remove" notice cannot undo
	// a data source that is active in DB (must converge to DB truth).
	_ = sharedRepo.Create(ctx, updated)
	if err := schedA.AddOrUpdate(updated); err != nil {
		t.Fatalf("schedA.AddOrUpdate recreate: %v", err)
	}
	waitForCondition(t, 2*time.Second, func() bool {
		return schedB.EntryCount() == 1
	}, "Pod B to re-add recreated data source")

	staleRemove, _ := json.Marshal(scheduleChangeMessage{
		Action:       scheduleActionRemove,
		DataSourceID: ds.ID,
		OriginID:     "other-replica",
	})
	if err := rdbA.Publish(ctx, schedulePubSubChannel(), staleRemove).Err(); err != nil {
		t.Fatalf("publish stale remove: %v", err)
	}
	// Give subscriber time to process staleRemove, then confirm entry survived.
	time.Sleep(80 * time.Millisecond)
	if schedB.EntryCount() != 1 {
		t.Fatalf("late remove notice clobbered active DB data source: EntryCount=%d, want 1", schedB.EntryCount())
	}

	// 5. Pause via AddOrUpdate -> Pod B removes it.
	paused := &types.DataSource{
		ID:           ds.ID,
		TenantID:     1,
		Status:       types.DataSourceStatusPaused,
		SyncSchedule: "0 */30 * * * *",
	}
	_ = sharedRepo.Update(ctx, paused)
	if err := schedA.AddOrUpdate(paused); err != nil {
		t.Fatalf("schedA.AddOrUpdate pause: %v", err)
	}
	waitForCondition(t, 2*time.Second, func() bool {
		return schedB.EntryCount() == 0
	}, "Pod B to remove paused data source")

	// 6. Re-activate, then Remove -> Pod B converges to 0.
	_ = sharedRepo.Update(ctx, updated)
	if err := schedA.AddOrUpdate(updated); err != nil {
		t.Fatalf("schedA.AddOrUpdate reactivate: %v", err)
	}
	waitForCondition(t, 2*time.Second, func() bool {
		return schedB.EntryCount() == 1
	}, "Pod B to re-add reactivated data source")

	_ = sharedRepo.Delete(ctx, ds.ID)
	schedA.Remove(ds.ID)
	waitForCondition(t, 2*time.Second, func() bool {
		return schedB.EntryCount() == 0
	}, "Pod B to remove deleted data source")
}

func TestSchedulerTriggerSyncSkipsAndRemovesManualSource(t *testing.T) {
	repo := newFakeDataSourceRepo()
	enqueuer := &fakeTaskEnqueuer{}
	ctx := context.Background()

	ds := &types.DataSource{
		ID:           "ds-manual-now",
		TenantID:     1,
		Status:       types.DataSourceStatusActive,
		SyncSchedule: "0 */15 * * * *",
	}
	_ = repo.Create(ctx, ds)

	sched := NewScheduler(repo, newFakeSyncLogRepo(), enqueuer)
	if err := sched.AddOrUpdate(ds); err != nil {
		t.Fatalf("AddOrUpdate: %v", err)
	}
	if sched.EntryCount() != 1 {
		t.Fatalf("EntryCount = %d, want 1", sched.EntryCount())
	}

	// Simulate switching to manual mode in DB while a peer missed the broadcast.
	_ = repo.Update(ctx, &types.DataSource{
		ID:           ds.ID,
		TenantID:     1,
		Status:       types.DataSourceStatusActive,
		SyncSchedule: "",
	})

	sched.triggerSync(ds.ID, ds.TenantID)
	if n := enqueuer.count.Load(); n != 0 {
		t.Fatalf("manual data source must not enqueue sync, got %d tasks", n)
	}
	if sched.EntryCount() != 0 {
		t.Fatalf("stale manual cron entry should be self-removed, EntryCount = %d", sched.EntryCount())
	}
}

func TestSchedulerReconnectReconcilesMissedMutationsEndToEnd(t *testing.T) {
	mini := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mini.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	repo := newFakeDataSourceRepo()
	ctx := context.Background()

	dsKeep := &types.DataSource{
		ID:           "ds-keep",
		TenantID:     1,
		Status:       types.DataSourceStatusActive,
		SyncSchedule: "0 */10 * * * *",
	}
	dsUpdate := &types.DataSource{
		ID:           "ds-update",
		TenantID:     1,
		Status:       types.DataSourceStatusActive,
		SyncSchedule: "0 */20 * * * *",
	}
	dsStale := &types.DataSource{
		ID:           "ds-stale",
		TenantID:     1,
		Status:       types.DataSourceStatusActive,
		SyncSchedule: "0 */25 * * * *",
	}
	_ = repo.Create(ctx, dsKeep)
	_ = repo.Create(ctx, dsUpdate)
	_ = repo.Create(ctx, dsStale)

	sched := NewScheduler(repo, newFakeSyncLogRepo(), &fakeTaskEnqueuer{}).WithRedis(rdb)
	if err := sched.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { sched.StopWithin(2 * time.Second) })

	waitForCondition(t, 2*time.Second, func() bool {
		subs, err := rdb.PubSubNumSub(ctx, schedulePubSubChannel()).Result()
		return err == nil && subs[schedulePubSubChannel()] >= 1
	}, "initial subscription")

	sched.mu.Lock()
	keepEntryBefore := sched.entries[dsKeep.ID]
	sched.mu.Unlock()

	// Drop all Redis connections (simulating a transient Redis restart/failover)
	// while mutations occur in DB with zero Pub/Sub delivery.
	mini.Close()
	_ = repo.Delete(ctx, dsStale.ID)
	_ = repo.Update(ctx, &types.DataSource{
		ID:           dsUpdate.ID,
		TenantID:     1,
		Status:       types.DataSourceStatusActive,
		SyncSchedule: "0 */45 * * * *",
	})
	_ = repo.Create(ctx, &types.DataSource{
		ID:           "ds-new",
		TenantID:     1,
		Status:       types.DataSourceStatusActive,
		SyncSchedule: "0 */5 * * * *",
	})

	// Bring Redis back up on the same address; go-redis auto-reconnects and emits
	// a *redis.Subscription event that must trigger reconcileFromDB automatically.
	if err := mini.Restart(); err != nil {
		t.Fatalf("mini.Restart: %v", err)
	}

	waitForCondition(t, 5*time.Second, func() bool {
		sched.mu.Lock()
		defer sched.mu.Unlock()
		_, hasStale := sched.entries[dsStale.ID]
		return !hasStale &&
			sched.schedules["ds-new"] == "0 */5 * * * *" &&
			sched.schedules[dsUpdate.ID] == "0 */45 * * * *"
	}, "reconnect subscription to reconcile DB mutations")

	sched.mu.Lock()
	defer sched.mu.Unlock()
	if sched.entries[dsKeep.ID] != keepEntryBefore {
		t.Fatal("unchanged ds-keep cron entry should not be churned during reconnect reconcile")
	}
}
