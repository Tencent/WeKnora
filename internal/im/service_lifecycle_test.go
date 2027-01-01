package im

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type lifecycleTestAdapter struct{}

func (*lifecycleTestAdapter) Platform() Platform                { return Platform("test") }
func (*lifecycleTestAdapter) VerifyCallback(*gin.Context) error { return nil }
func (*lifecycleTestAdapter) ParseCallback(*gin.Context) (*IncomingMessage, error) {
	return nil, nil
}
func (*lifecycleTestAdapter) SendReply(context.Context, *IncomingMessage, *ReplyMessage) error {
	return nil
}
func (*lifecycleTestAdapter) HandleURLVerification(*gin.Context) bool { return false }

type lifecycleFactoryCounters struct {
	starts atomic.Int32
	stops  atomic.Int32
}

func (c *lifecycleFactoryCounters) factory() AdapterFactory {
	return func(context.Context, *IMChannel, func(context.Context, *IncomingMessage) error) (Adapter, context.CancelFunc, error) {
		c.starts.Add(1)
		var once sync.Once
		return &lifecycleTestAdapter{}, func() {
			once.Do(func() { c.stops.Add(1) })
		}, nil
	}
}

// lifecycleDBSeq makes each database name unique within the process, so a name
// can never be reused: t.Name() alone repeats under -count>1, and the wall
// clock collides between tests started in the same tick.
var lifecycleDBSeq atomic.Int64

func newLifecycleTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	name := fmt.Sprintf("file:im-lifecycle-%s-%d?mode=memory&cache=shared", t.Name(), lifecycleDBSeq.Add(1))
	db, err := gorm.Open(sqlite.Open(name), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	// A shared-cache in-memory database lives as long as one connection to it
	// remains open, so without this the schema outlives the test that created
	// it. Registered before the caller's own cleanups, which therefore run
	// first and can still use the database while shutting a service down.
	t.Cleanup(func() {
		sqlDB, err := db.DB()
		if err != nil {
			t.Errorf("resolve sql.DB for cleanup: %v", err)
			return
		}
		if err := sqlDB.Close(); err != nil {
			t.Errorf("close sqlite: %v", err)
		}
	})
	// IMChannel's production schema uses PostgreSQL's uuid_generate_v4()
	// default, which SQLite cannot parse. Keep an equivalent minimal table for
	// lifecycle tests; IDs are assigned explicitly below.
	if err := db.Exec(`CREATE TABLE im_channels (
		id TEXT PRIMARY KEY,
		tenant_id INTEGER NOT NULL,
		agent_id TEXT NOT NULL,
		platform TEXT NOT NULL,
		name TEXT NOT NULL DEFAULT '',
		enabled NUMERIC NOT NULL DEFAULT 1,
		mode TEXT NOT NULL DEFAULT 'websocket',
		output_mode TEXT NOT NULL DEFAULT 'stream',
		locale TEXT NOT NULL DEFAULT '',
		knowledge_base_id TEXT DEFAULT '',
		bot_identity TEXT NOT NULL DEFAULT '',
		session_mode TEXT NOT NULL DEFAULT 'user',
		credentials TEXT NOT NULL DEFAULT '{}',
		created_at DATETIME,
		updated_at DATETIME,
		deleted_at DATETIME
	)`).Error; err != nil {
		t.Fatalf("create im_channels: %v", err)
	}
	return db
}

// Regression test for a shared in-memory database between two lifecycle
// tests: run the subtests in parallel, the closest a test can get to the
// original wall-clock collision, and confirm the second's table is empty
// rather than seeing the first's row or a "table already exists" error.
func TestNewLifecycleTestDBIsolatesConcurrentTests(t *testing.T) {
	t.Run("seeds a channel", func(t *testing.T) {
		t.Parallel()
		createLifecycleChannel(t, newLifecycleTestDB(t), "marker", "agent-1")
	})
	t.Run("starts from an empty table", func(t *testing.T) {
		t.Parallel()
		db := newLifecycleTestDB(t)
		var count int64
		if err := db.Table("im_channels").Count(&count).Error; err != nil {
			t.Fatalf("count im_channels: %v", err)
		}
		if count != 0 {
			t.Fatalf("im_channels has %d rows, want a fresh database isolated from other tests", count)
		}
	})
}

// Repeated -count runs reuse one process, so a database name derived only from
// t.Name() is handed out twice. Calling the helper twice here is what a second
// -count iteration does, and it caught the regression that closing the
// connection and adding a per-call sequence number fixes (review on #3415).
func TestNewLifecycleTestDBIsUsableTwiceInOneProcess(t *testing.T) {
	first := newLifecycleTestDB(t)
	createLifecycleChannel(t, first, "marker", "agent-1")

	second := newLifecycleTestDB(t)
	var count int64
	if err := second.Table("im_channels").Count(&count).Error; err != nil {
		t.Fatalf("count im_channels on the second database: %v", err)
	}
	if count != 0 {
		t.Fatalf("second database has %d rows, want a fresh one rather than the first's", count)
	}
}

// The cleanup has to release the connection, or the shared-cache database
// outlives the test and the next call to the helper reconnects to it.
func TestNewLifecycleTestDBClosesItsConnection(t *testing.T) {
	var leaked *gorm.DB
	t.Run("inner", func(t *testing.T) {
		leaked = newLifecycleTestDB(t)
	})

	sqlDB, err := leaked.DB()
	if err != nil {
		t.Fatalf("resolve sql.DB: %v", err)
	}
	if err := sqlDB.Ping(); err == nil {
		t.Fatal("connection still open after the subtest finished, want it closed by t.Cleanup")
	}
}

func newLifecycleTestService(db *gorm.DB, redisClient *redis.Client, instanceID string) *Service {
	return &Service{
		db:               db,
		channels:         make(map[string]*channelState),
		leaderRetries:    make(map[string]*leaderRetryState),
		adapterFactories: make(map[string]AdapterFactory),
		redis:            redisClient,
		instanceID:       instanceID,
		stopCh:           make(chan struct{}),
	}
}

func createLifecycleChannel(t *testing.T, db *gorm.DB, id, agentID string) *IMChannel {
	t.Helper()
	channel := &IMChannel{
		ID:          id,
		TenantID:    1,
		AgentID:     agentID,
		Platform:    "test",
		Enabled:     true,
		Mode:        "webhook",
		OutputMode:  "full",
		Locale:      "en-US",
		SessionMode: string(SessionModeUser),
		Credentials: Credentials(`{"token":"v1"}`),
	}
	if err := db.Create(channel).Error; err != nil {
		t.Fatalf("create channel: %v", err)
	}
	return channel
}

// Regression test for #7429: creating a channel with Enabled=false must
// persist it disabled. The `default:true` GORM tag makes GORM omit the
// zero-valued false from the INSERT, so without the fix the database
// default flips the staged channel on and CreateChannel starts it.
func TestCreateChannelPersistsExplicitDisabled(t *testing.T) {
	db := newLifecycleTestDB(t)
	svc := newLifecycleTestService(db, nil, "instance-disabled")
	counters := &lifecycleFactoryCounters{}
	svc.adapterFactories["test"] = counters.factory()

	channel := &IMChannel{
		ID:          "channel-staged-disabled",
		TenantID:    1,
		AgentID:     "agent-1",
		Platform:    "test",
		Enabled:     false,
		Mode:        "webhook",
		OutputMode:  "full",
		SessionMode: string(SessionModeUser),
		Credentials: Credentials(`{}`),
	}
	if err := svc.CreateChannel(channel); err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}
	if channel.Enabled {
		t.Fatal("channel.Enabled = true after create, want false")
	}
	var stored IMChannel
	if err := db.First(&stored, "id = ?", channel.ID).Error; err != nil {
		t.Fatalf("reload channel: %v", err)
	}
	if stored.Enabled {
		t.Fatal("stored channel is enabled, want disabled")
	}
	if got := counters.starts.Load(); got != 0 {
		t.Fatalf("adapter factory started %d times for a disabled channel, want 0", got)
	}
}

func TestEnsureChannelAdapterRefreshesStaleConfig(t *testing.T) {
	db := newLifecycleTestDB(t)
	channel := createLifecycleChannel(t, db, "channel-refresh", "agent-old")
	counters := &lifecycleFactoryCounters{}
	svc := newLifecycleTestService(db, nil, "instance-one")
	svc.RegisterAdapterFactory("test", counters.factory())
	t.Cleanup(svc.Stop)

	if err := svc.StartChannel(channel); err != nil {
		t.Fatalf("start initial channel: %v", err)
	}
	if err := db.Model(&IMChannel{}).Where("id = ?", channel.ID).
		Updates(map[string]any{"agent_id": "agent-new", "credentials": types.JSON(`{"token":"v2"}`)}).Error; err != nil {
		t.Fatalf("update durable channel: %v", err)
	}

	_, fresh, err := svc.EnsureChannelAdapter(channel.ID)
	if err != nil {
		t.Fatalf("ensure channel adapter: %v", err)
	}
	if fresh.AgentID != "agent-new" || string(fresh.Credentials) != `{"token":"v2"}` {
		t.Fatalf("stale runtime config returned: agent=%q credentials=%s", fresh.AgentID, fresh.Credentials)
	}
	if counters.starts.Load() != 2 || counters.stops.Load() != 1 {
		t.Fatalf("runtime was not rebuilt exactly once: starts=%d stops=%d", counters.starts.Load(), counters.stops.Load())
	}
}

func TestEnsureChannelAdapterStopsDisabledCachedChannel(t *testing.T) {
	db := newLifecycleTestDB(t)
	channel := createLifecycleChannel(t, db, "channel-disabled", "agent")
	counters := &lifecycleFactoryCounters{}
	svc := newLifecycleTestService(db, nil, "instance-one")
	svc.RegisterAdapterFactory("test", counters.factory())
	t.Cleanup(svc.Stop)

	if err := svc.StartChannel(channel); err != nil {
		t.Fatalf("start channel: %v", err)
	}
	if err := db.Model(&IMChannel{}).Where("id = ?", channel.ID).Update("enabled", false).Error; err != nil {
		t.Fatalf("disable channel: %v", err)
	}
	if _, _, err := svc.EnsureChannelAdapter(channel.ID); err == nil {
		t.Fatal("EnsureChannelAdapter() expected disabled error")
	}
	if _, _, ok := svc.GetChannelAdapter(channel.ID); ok {
		t.Fatal("disabled channel remained in runtime map")
	}
	if counters.stops.Load() != 1 {
		t.Fatalf("cleanup calls = %d, want 1", counters.stops.Load())
	}
}

func TestEnsureChannelAdapterKeepsRuntimeOnDatabaseFailure(t *testing.T) {
	db := newLifecycleTestDB(t)
	channel := createLifecycleChannel(t, db, "channel-db-failure", "agent")
	counters := &lifecycleFactoryCounters{}
	svc := newLifecycleTestService(db, nil, "instance-one")
	svc.RegisterAdapterFactory("test", counters.factory())
	t.Cleanup(svc.Stop)

	if err := svc.StartChannel(channel); err != nil {
		t.Fatalf("start channel: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("resolve sql DB: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close test DB: %v", err)
	}
	if _, _, err := svc.EnsureChannelAdapter(channel.ID); err == nil {
		t.Fatal("EnsureChannelAdapter() expected database error")
	}
	if _, _, ok := svc.GetChannelAdapter(channel.ID); !ok {
		t.Fatal("transient database failure tore down the cached runtime")
	}
	if counters.stops.Load() != 0 {
		t.Fatalf("cleanup calls = %d, want 0 before service shutdown", counters.stops.Load())
	}
}

func TestChannelConfigEventReloadsOtherReplica(t *testing.T) {
	db := newLifecycleTestDB(t)
	channel := createLifecycleChannel(t, db, "channel-pubsub", "agent-old")
	redisServer := miniredis.RunT(t)
	redisOne := redis.NewClient(&redis.Options{Addr: redisServer.Addr()})
	redisTwo := redis.NewClient(&redis.Options{Addr: redisServer.Addr()})
	t.Cleanup(func() { _ = redisOne.Close(); _ = redisTwo.Close() })

	countersOne := &lifecycleFactoryCounters{}
	countersTwo := &lifecycleFactoryCounters{}
	svcOne := newLifecycleTestService(db, redisOne, "instance-one")
	svcTwo := newLifecycleTestService(db, redisTwo, "instance-two")
	svcOne.RegisterAdapterFactory("test", countersOne.factory())
	svcTwo.RegisterAdapterFactory("test", countersTwo.factory())
	svcOne.startChannelConfigSubscriber()
	svcTwo.startChannelConfigSubscriber()
	t.Cleanup(svcOne.Stop)
	t.Cleanup(svcTwo.Stop)

	if err := svcOne.StartChannel(channel); err != nil {
		t.Fatalf("start channel on instance one: %v", err)
	}
	copyForTwo := *channel
	if err := svcTwo.StartChannel(&copyForTwo); err != nil {
		t.Fatalf("start channel on instance two: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		counts, err := redisOne.PubSubNumSub(context.Background(), RedisChannelConfig).Result()
		if err == nil && counts[RedisChannelConfig] == 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	updated := *channel
	updated.AgentID = "agent-new"
	updated.Credentials = Credentials(`{"token":"v2"}`)
	if err := svcOne.UpdateChannel(&updated); err != nil {
		t.Fatalf("update channel: %v", err)
	}

	deadline = time.Now().Add(2 * time.Second)
	reloaded := false
	for time.Now().Before(deadline) {
		_, runtimeChannel, ok := svcTwo.GetChannelAdapter(channel.ID)
		if ok && runtimeChannel.AgentID == "agent-new" && string(runtimeChannel.Credentials) == `{"token":"v2"}` {
			if countersTwo.starts.Load() < 2 || countersTwo.stops.Load() < 1 {
				t.Fatalf("replica config changed without rebuilding runtime: starts=%d stops=%d", countersTwo.starts.Load(), countersTwo.stops.Load())
			}
			reloaded = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !reloaded {
		t.Fatal("second replica did not reload the published channel change")
	}

	if _, err := svcOne.ToggleChannel(channel.ID, channel.TenantID); err != nil {
		t.Fatalf("disable channel: %v", err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, _, ok := svcTwo.GetChannelAdapter(channel.ID); !ok {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("second replica did not stop the disabled channel")
}

func TestServiceStopIsIdempotent(t *testing.T) {
	db := newLifecycleTestDB(t)
	channel := createLifecycleChannel(t, db, "channel-stop", "agent")
	counters := &lifecycleFactoryCounters{}
	svc := newLifecycleTestService(db, nil, "instance-one")
	svc.RegisterAdapterFactory("test", counters.factory())
	if err := svc.StartChannel(channel); err != nil {
		t.Fatalf("start channel: %v", err)
	}

	svc.Stop()
	svc.Stop()

	if counters.stops.Load() != 1 {
		t.Fatalf("cleanup calls = %d, want exactly 1", counters.stops.Load())
	}
	if err := svc.StartChannel(channel); err == nil {
		t.Fatal("StartChannel() succeeded after service shutdown")
	}
}

// A factory can block for seconds while dialing, so Stop() may drain the
// channel map after StartChannel's pre-flight check but before registration.
// The adapter created in that window must be torn down instead of outliving
// shutdown with an open connection.
func TestStartChannelDoesNotLeakAdapterWhenStoppedDuringFactory(t *testing.T) {
	db := newLifecycleTestDB(t)
	channel := createLifecycleChannel(t, db, "channel-stop-race", "agent")
	counters := &lifecycleFactoryCounters{}
	svc := newLifecycleTestService(db, nil, "instance-one")

	factoryEntered := make(chan struct{})
	releaseFactory := make(chan struct{})
	inner := counters.factory()
	svc.RegisterAdapterFactory("test", func(
		ctx context.Context,
		ch *IMChannel,
		handler func(context.Context, *IncomingMessage) error,
	) (Adapter, context.CancelFunc, error) {
		close(factoryEntered)
		<-releaseFactory
		return inner(ctx, ch, handler)
	})

	startErr := make(chan error, 1)
	go func() { startErr <- svc.StartChannel(channel) }()

	<-factoryEntered
	svc.Stop()
	close(releaseFactory)

	if err := <-startErr; err == nil {
		t.Fatal("StartChannel() succeeded even though the service was stopped")
	}
	if _, _, ok := svc.GetChannelAdapter(channel.ID); ok {
		t.Fatal("adapter was registered after shutdown")
	}
	if counters.starts.Load() != 1 {
		t.Fatalf("factory starts = %d, want 1", counters.starts.Load())
	}
	if counters.stops.Load() != 1 {
		t.Fatalf("cleanup calls = %d, want 1 so the connection is not leaked", counters.stops.Load())
	}
}

func TestSameChannelRuntimeConfigUsesSemanticCredentials(t *testing.T) {
	now := time.Now()
	cached := &IMChannel{
		ID:          "channel",
		TenantID:    1,
		AgentID:     "agent",
		Platform:    "test",
		Enabled:     true,
		Mode:        "webhook",
		OutputMode:  "full",
		Locale:      "en-US",
		SessionMode: string(SessionModeUser),
		Credentials: Credentials(`{"token":"secret","timeout":10}`),
		UpdatedAt:   now,
	}
	fresh := *cached
	fresh.Credentials = Credentials(`{"timeout":10,"token":"secret"}`)
	fresh.UpdatedAt = now.Truncate(time.Microsecond)

	if !sameChannelRuntimeConfig(cached, &fresh) {
		t.Fatal("semantic-equivalent credentials or timestamp precision triggered a rebuild")
	}
	fresh.Credentials = Credentials(`{"timeout":10,"token":"changed"}`)
	if sameChannelRuntimeConfig(cached, &fresh) {
		t.Fatal("changed credentials did not trigger a rebuild")
	}
	fresh = *cached
	fresh.Locale = "ja-JP"
	if sameChannelRuntimeConfig(cached, &fresh) {
		t.Fatal("changed locale did not trigger a rebuild")
	}
}

func TestLeaderElectionFailsClosedWhenRedisUnavailable(t *testing.T) {
	db := newLifecycleTestDB(t)
	channel := createLifecycleChannel(t, db, "channel-redis-down", "agent")
	channel.Mode = "websocket"
	counters := &lifecycleFactoryCounters{}
	redisClient := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1"})
	_ = redisClient.Close()
	svc := newLifecycleTestService(db, redisClient, "instance-one")
	svc.RegisterAdapterFactory("test", counters.factory())
	t.Cleanup(svc.Stop)

	if err := svc.StartChannel(channel); err != nil {
		t.Fatalf("StartChannel() should schedule a retry, got %v", err)
	}
	if err := svc.StartChannel(channel); err != nil {
		t.Fatalf("second StartChannel() should replace the retry, got %v", err)
	}
	if counters.starts.Load() != 0 {
		t.Fatalf("factory starts = %d, want 0 while leader election is unavailable", counters.starts.Load())
	}
	svc.mu.RLock()
	retryCount := len(svc.leaderRetries)
	svc.mu.RUnlock()
	if retryCount != 1 {
		t.Fatalf("leader retry goroutines = %d, want one per channel", retryCount)
	}
}

func TestLeadershipLossStopsAdapterAndSchedulesRecovery(t *testing.T) {
	db := newLifecycleTestDB(t)
	channel := createLifecycleChannel(t, db, "channel-leader-loss", "agent")
	channel.Mode = "websocket"
	if err := db.Model(&IMChannel{}).Where("id = ?", channel.ID).
		Update("mode", channel.Mode).Error; err != nil {
		t.Fatalf("persist websocket mode: %v", err)
	}

	redisServer := miniredis.RunT(t)
	redisClient := redis.NewClient(&redis.Options{Addr: redisServer.Addr()})
	t.Cleanup(func() { _ = redisClient.Close() })

	counters := &lifecycleFactoryCounters{}
	svc := newLifecycleTestService(db, redisClient, "instance-one")
	svc.RegisterAdapterFactory("test", counters.factory())
	t.Cleanup(svc.Stop)

	if err := svc.StartChannel(channel); err != nil {
		t.Fatalf("start websocket channel: %v", err)
	}
	if counters.starts.Load() != 1 {
		t.Fatalf("factory starts = %d, want 1", counters.starts.Load())
	}

	// Simulate another owner replacing the lease before the next renewal.
	key := RedisKeyLeader + channel.ID
	redisServer.Set(key, "instance-two")
	svc.handleWSLeadershipLoss(channel.ID)

	if _, _, ok := svc.GetChannelAdapter(channel.ID); ok {
		t.Fatal("adapter remained active after leadership loss")
	}
	if counters.stops.Load() != 1 {
		t.Fatalf("adapter stops = %d, want 1", counters.stops.Load())
	}
	svc.mu.RLock()
	retryCount := len(svc.leaderRetries)
	svc.mu.RUnlock()
	if retryCount != 1 {
		t.Fatalf("leader retry goroutines = %d, want one recovery path", retryCount)
	}

	// Repeated loss handling after teardown must not create duplicate retries.
	svc.handleWSLeadershipLoss(channel.ID)
	svc.mu.RLock()
	retryCount = len(svc.leaderRetries)
	svc.mu.RUnlock()
	if retryCount != 1 {
		t.Fatalf("leader retry goroutines after duplicate loss = %d, want one", retryCount)
	}
}
