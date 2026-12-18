package router

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newAdmissionTestRedis stands up an in-process miniredis and returns a
// connected client. The server and client are cleaned up via t.Cleanup.
func newAdmissionTestRedis(t *testing.T) *redis.Client {
	t.Helper()
	mini := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mini.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// admissionScriptKeys builds the three Redis keys the admission Lua scripts
// share, mirroring the controller's counterKey/holdKey/activeSetKey layout.
func admissionScriptKeys(scopeLabel string) []string {
	return []string{
		admitKeyPrefix + scopeLabel,
		holdKeyPrefix + scopeLabel,
		activeSetKey,
	}
}

const (
	testTaskStateTTL = int64(30 * 60)   // 30 min, matches counterTTL in seconds
	testHoldTTL      = int64(24 * 3600) // 24 h, matches holdTTL in seconds
	testCore         = int64(8)         // matches defaultCore
)

// ---------------------------------------------------------------------------
// admitScript
// ---------------------------------------------------------------------------

// TestAdmitScript_FirstTaskAdmitted: hold empty + active set empty → N=0 →
// M_dyn=core → counter(0) < M → INCR + SADD → return 1 (admitted).
func TestAdmitScript_FirstTaskAdmitted(t *testing.T) {
	rdb := newAdmissionTestRedis(t)
	ctx := context.Background()
	keys := admissionScriptKeys("10001")

	n, err := admitScript.Run(ctx, rdb, keys,
		-1, []byte("payload-1"), testTaskStateTTL, testCore, "10001", testHoldTTL,
	).Int64()
	require.NoError(t, err)
	assert.Equal(t, int64(1), n, "first task with empty hold/active should be admitted")

	// counter was INCR'd and scope registered in active set.
	assert.Equal(t, "1", rdb.Get(ctx, keys[0]).Val())
	assert.True(t, rdb.SIsMember(ctx, activeSetKey, "10001").Val())
}

// TestAdmitScript_HoldNonEmptyAlwaysQueues: when the hold list already has
// items, admit must RPUSH (FIFO tail) regardless of counter — a scope with
// backlog never jumps its own queue.
func TestAdmitScript_HoldNonEmptyAlwaysQueues(t *testing.T) {
	rdb := newAdmissionTestRedis(t)
	ctx := context.Background()
	keys := admissionScriptKeys("10001")

	// Pre-seed the hold list with one payload.
	require.NoError(t, rdb.RPush(ctx, keys[1], "seed").Err())

	n, err := admitScript.Run(ctx, rdb, keys,
		-1, []byte("payload-2"), testTaskStateTTL, testCore, "10001", testHoldTTL,
	).Int64()
	require.NoError(t, err)
	assert.Equal(t, int64(0), n, "hold non-empty → must queue, not admit")

	assert.Equal(t, int64(2), rdb.LLen(ctx, keys[1]).Val(),
		"RPUSH added to tail; hold now has 2")
}

// TestAdmitScript_CounterAtMDynQueues: single active scope → N=1 →
// M_dyn=floor(core/1)=8. With counter already at 8, the 9th task must queue.
func TestAdmitScript_CounterAtMDynQueues(t *testing.T) {
	rdb := newAdmissionTestRedis(t)
	ctx := context.Background()
	keys := admissionScriptKeys("10001")

	// Pre-seed: scope active, counter at core (M_dyn=8 for N=1).
	require.NoError(t, rdb.Set(ctx, keys[0], "8", 0).Err())
	require.NoError(t, rdb.SAdd(ctx, activeSetKey, "10001").Err())

	n, err := admitScript.Run(ctx, rdb, keys,
		-1, []byte("payload-9"), testTaskStateTTL, testCore, "10001", testHoldTTL,
	).Int64()
	require.NoError(t, err)
	assert.Equal(t, int64(0), n, "counter at M_dyn → must queue")
	assert.Equal(t, int64(1), rdb.LLen(ctx, keys[1]).Val(), "payload went to hold")
}

// TestAdmitScript_MultiScopeShrinksMDyn: two scopes active → N=2 →
// M_dyn=floor(8/2)=4. A scope at counter=4 must queue its 5th task.
func TestAdmitScript_MultiScopeShrinksMDyn(t *testing.T) {
	rdb := newAdmissionTestRedis(t)
	ctx := context.Background()
	keys := admissionScriptKeys("10001")

	// Two scopes active → N=2.
	require.NoError(t, rdb.SAdd(ctx, activeSetKey, "10001", "10002").Err())
	// Scope 10001 at counter=4 = M_dyn=floor(8/2).
	require.NoError(t, rdb.Set(ctx, keys[0], "4", 0).Err())

	n, err := admitScript.Run(ctx, rdb, keys,
		-1, []byte("payload-5"), testTaskStateTTL, testCore, "10001", testHoldTTL,
	).Int64()
	require.NoError(t, err)
	assert.Equal(t, int64(0), n, "counter=4 == M_dyn(8/2) → must queue")
}

// TestAdmitScript_CeilingCapsMDyn: ceiling=2 overrides M_dyn even when
// floor(core/N) would allow more. With N=1 → M_dyn=8 but ceiling=2,
// counter=2 must queue.
func TestAdmitScript_CeilingCapsMDyn(t *testing.T) {
	rdb := newAdmissionTestRedis(t)
	ctx := context.Background()
	keys := admissionScriptKeys("10001")

	require.NoError(t, rdb.SAdd(ctx, activeSetKey, "10001").Err())
	require.NoError(t, rdb.Set(ctx, keys[0], "2", 0).Err())

	n, err := admitScript.Run(ctx, rdb, keys,
		2, // ceiling=2: forces min(M_dyn, ceiling)=2
		[]byte("payload-3"), testTaskStateTTL, testCore, "10001", testHoldTTL,
	).Int64()
	require.NoError(t, err)
	assert.Equal(t, int64(0), n, "ceiling=2 caps M_dyn; counter=2 → must queue")
}

// ---------------------------------------------------------------------------
// releaseScript
// ---------------------------------------------------------------------------

// TestReleaseScript_DrainsHold: counter=1, hold has 1 payload → DECR counter
// to 0, LPOP returns the held payload, INCR back to 1 (the drained task takes
// the freed slot). The caller re-enqueues the returned payload.
func TestReleaseScript_DrainsHold(t *testing.T) {
	rdb := newAdmissionTestRedis(t)
	ctx := context.Background()
	keys := admissionScriptKeys("10001")

	require.NoError(t, rdb.Set(ctx, keys[0], "1", 0).Err())
	require.NoError(t, rdb.RPush(ctx, keys[1], "held-payload").Err())

	res, err := releaseScript.Run(ctx, rdb, keys, "10001", testTaskStateTTL).Result()
	require.NoError(t, err)
	payload, ok := res.(string)
	require.True(t, ok, "release should return the LPOP'd payload string")
	assert.Equal(t, "held-payload", payload)

	assert.Equal(t, "1", rdb.Get(ctx, keys[0]).Val(),
		"DECR(0) then INCR(1) → counter back to 1")
	assert.Equal(t, int64(0), rdb.LLen(ctx, keys[1]).Val(), "hold drained")
}

// TestReleaseScript_EmptiesScopeSREMs: counter=1, hold empty → DECR to 0,
// no LPOP (hold empty), cv=0 && LLEN=0 → SREM active set. The scope is
// fully drained and no longer counts toward N_active.
func TestReleaseScript_EmptiesScopeSREMs(t *testing.T) {
	rdb := newAdmissionTestRedis(t)
	ctx := context.Background()
	keys := admissionScriptKeys("10001")

	require.NoError(t, rdb.Set(ctx, keys[0], "1", 0).Err())
	require.NoError(t, rdb.SAdd(ctx, activeSetKey, "10001").Err())

	res, err := releaseScript.Run(ctx, rdb, keys, "10001", testTaskStateTTL).Result()
	require.NoError(t, err)
	assert.Nil(t, res, "hold empty → LPOP returns nil → script returns false")

	assert.False(t, rdb.SIsMember(ctx, activeSetKey, "10001").Val(),
		"scope fully drained → SREM'd from active set")
}

// ---------------------------------------------------------------------------
// decrOnlyScript
// ---------------------------------------------------------------------------

// TestDecrOnlyScript_ClampsNegative: DECR on a non-existent counter yields -1;
// the script must clamp it back to 0 (never leave a negative drift that would
// let the scope admit extra tasks beyond M_dyn).
func TestDecrOnlyScript_ClampsNegative(t *testing.T) {
	rdb := newAdmissionTestRedis(t)
	ctx := context.Background()
	keys := admissionScriptKeys("10001")

	cv, err := decrOnlyScript.Run(ctx, rdb, keys, "10001", testTaskStateTTL).Int64()
	require.NoError(t, err)
	assert.Equal(t, int64(0), cv, "DECR(-1) clamped to 0")
	assert.Equal(t, "0", rdb.Get(ctx, keys[0]).Val(), "counter stored as 0, not -1")
}

// TestDecrOnlyScript_SREMsWhenDrained: counter=1, hold empty → DECR to 0,
// cv=0 && LLEN=0 → SREM. Same SREM behavior as releaseScript but without
// the LPOP drain (used on the nil-client / rollback path).
func TestDecrOnlyScript_SREMsWhenDrained(t *testing.T) {
	rdb := newAdmissionTestRedis(t)
	ctx := context.Background()
	keys := admissionScriptKeys("10001")

	require.NoError(t, rdb.Set(ctx, keys[0], "1", 0).Err())
	require.NoError(t, rdb.SAdd(ctx, activeSetKey, "10001").Err())

	_, err := decrOnlyScript.Run(ctx, rdb, keys, "10001", testTaskStateTTL).Result()
	require.NoError(t, err)
	assert.False(t, rdb.SIsMember(ctx, activeSetKey, "10001").Val(),
		"decrOnly also SREMs when scope fully drained")
}

// ---------------------------------------------------------------------------
// requeueRollbackScript
// ---------------------------------------------------------------------------

// TestRequeueRollbackScript_PreservesPayload: after releaseScript LPOP'd a
// payload but the Go-side Enqueue failed, requeueRollback must RPUSH the
// payload back to the hold tail and DECR the counter (undoing releaseScript's
// compensating INCR). Neither payload is lost nor counter left inflated.
func TestRequeueRollbackScript_PreservesPayload(t *testing.T) {
	rdb := newAdmissionTestRedis(t)
	ctx := context.Background()
	// requeueRollback only uses 2 KEYS (counter + hold), not the active set.
	keys := []string{admitKeyPrefix + "10001", holdKeyPrefix + "10001"}

	// Simulate post-LPOP state: counter was INCR'd by releaseScript to 1,
	// hold is empty (payload was LPOP'd out).
	require.NoError(t, rdb.Set(ctx, keys[0], "1", 0).Err())

	_, err := requeueRollbackScript.Run(ctx, rdb, keys,
		[]byte("lost-payload"), testHoldTTL,
	).Result()
	require.NoError(t, err)

	assert.Equal(t, int64(1), rdb.LLen(ctx, keys[1]).Val(),
		"payload RPUSH'd back to hold")
	assert.Equal(t, "0", rdb.Get(ctx, keys[0]).Val(),
		"counter DECR'd back to 0 (undid releaseScript's INCR)")
}

// ---------------------------------------------------------------------------
// renewScript
// ---------------------------------------------------------------------------

// TestRenewScript_ExtendsTTL: on a non-terminal attempt (task will retry),
// the release middleware calls renew instead of release. It must refresh the
// counter and active-set TTL so a long multi-attempt chain doesn't see its
// in-flight state evaporate mid-way.
func TestRenewScript_ExtendsTTL(t *testing.T) {
	rdb := newAdmissionTestRedis(t)
	ctx := context.Background()
	keys := []string{admitKeyPrefix + "10001", activeSetKey}

	// Give the counter a short TTL so we can prove renew extends it.
	require.NoError(t, rdb.Set(ctx, keys[0], "3", 5*time.Second).Err())

	_, err := renewScript.Run(ctx, rdb, keys, "10001", testTaskStateTTL).Result()
	require.NoError(t, err)

	assert.True(t, rdb.SIsMember(ctx, activeSetKey, "10001").Val(),
		"SADD ensures scope stays active")
	ttl := rdb.TTL(ctx, keys[0]).Val()
	assert.Greater(t, ttl, 5*time.Second,
		"renew must have extended the counter TTL beyond the original 5s")
}

// TestRenewScript_NoopOnMissingCounter: EXPIRE on a non-existent key is a
// no-op in Redis — renew must not revive a counter that has already expired
// (which would create a ghost slot).
func TestRenewScript_NoopOnMissingCounter(t *testing.T) {
	rdb := newAdmissionTestRedis(t)
	ctx := context.Background()
	keys := []string{admitKeyPrefix + "10001", activeSetKey}

	// Counter key does NOT exist. Only the active set has the scope.
	require.NoError(t, rdb.SAdd(ctx, activeSetKey, "10001").Err())

	_, err := renewScript.Run(ctx, rdb, keys, "10001", testTaskStateTTL).Result()
	require.NoError(t, err)

	assert.Equal(t, int64(0), rdb.Exists(ctx, keys[0]).Val(),
		"renew must not create/revive a missing counter key")
}
