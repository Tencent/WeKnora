package feishusynccontrol

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// insertDeadMember registers a worker exactly like a predecessor container did
// and then lets its lease expire, leaving the membership hash behind. This is
// the production shape: the container is gone, no live Asynq registration
// exists, yet `HLEN(workers)` stays above one forever.
func insertDeadMember(t *testing.T, s *automaticService, id, value string) {
	t.Helper()
	ctx := context.Background()
	r := s.c.Client
	p := s.c.prefix
	require.NoError(t, r.HSet(ctx, p+"workers", id, value).Err())
	require.NoError(t, r.ZAdd(ctx, p+"leases", redis.Z{Member: id, Score: float64(time.Now().UnixMilli() - 600000)}).Err())
	require.NoError(t, r.ZAdd(ctx, p+"joining", redis.Z{Member: id, Score: float64(time.Now().UnixMilli() - 600000)}).Err())
	require.NoError(t, r.HSet(ctx, p+"admitted", id, value).Err())
}

func TestAutomaticServiceNativeRetiresExpiredMembersAndRecoversIdentity(t *testing.T) {
	s, r, opt := nativeAutomaticService(t)
	startNativeAutomaticConsumer(t, opt)
	current := s.c.Config.WorkerID
	currentValue := s.c.fingerprint + ":" + s.c.incarnation
	insertDeadMember(t, s, "deadbeef0001:1", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa:"+uuid.NewString())
	insertDeadMember(t, s, "deadbeef0002:1", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb:"+uuid.NewString())
	ctx := context.Background()
	require.NoError(t, register.Run(ctx, r, []string{
		s.c.prefix + "workers", s.c.prefix + "leases", s.c.prefix + "joining",
		s.c.prefix + "admitted", s.c.prefix + "membership_revision",
	}, current, currentValue).Err())
	require.Eventually(t, func() bool {
		n, err := r.HLen(ctx, s.c.prefix+"workers").Result()
		return err == nil && n == 3
	}, 3*time.Second, 30*time.Millisecond)

	// The authoritative health proof is blocked exactly by the retained roster.
	_, err := s.health(ctx)
	require.Error(t, err)
	require.True(t, isSystemIdentityBlocked(err), "expected SYSTEM_IDENTITY_CHANGED, got %v", err)

	// Step must converge the two dead members and then serve a real proof.
	proof, err := s.healthWithReadBoundaryReprobe(ctx, boolPtr(true))
	require.Error(t, err)
	require.True(t, isSystemIdentityBlocked(err))
	retired, retireErr := s.retireExpiredMembersIfIdentityBlocked(ctx)
	require.NoError(t, retireErr)
	require.Equal(t, 2, retired)
	require.Equal(t, int64(1), r.HLen(ctx, s.c.prefix+"workers").Val())
	require.Equal(t, int64(1), r.ZCard(ctx, s.c.prefix+"leases").Val())
	require.Zero(t, r.HLen(ctx, s.c.prefix+"admitted").Val())

	proof, err = s.healthWithReadBoundaryReprobe(ctx, boolPtr(true))
	require.NoError(t, err, "single retained member must now attest health")
	require.Equal(t, current, proof.WorkerID)
	require.Len(t, proof.ConsumerServerIDs, 1)

	// Retirement is audited, not silent, and never claims a gate was opened.
	audit, err := r.XRange(ctx, s.c.prefix+"control_audit", "-", "+").Result()
	require.NoError(t, err)
	require.NotEmpty(t, audit)
	var found bool
	for _, entry := range audit {
		if entry.Values["event"] == "expired_worker_retired" &&
			entry.Values["reason"] == "expired_member_lease" {
			found = true
		}
	}
	require.True(t, found, "retirement must be durable audit evidence")
	require.Zero(t, r.Exists(ctx, s.c.Guard.PermitKey()).Val(), "retirement never issues a permit")
}

func TestAutomaticServiceNativeKeepsLiveOrAmbiguousMembers(t *testing.T) {
	s, r, opt := nativeAutomaticService(t)
	startNativeAutomaticConsumer(t, opt)
	ctx := context.Background()
	require.NoError(t, register.Run(ctx, r, []string{
		s.c.prefix + "workers", s.c.prefix + "leases", s.c.prefix + "joining",
		s.c.prefix + "admitted", s.c.prefix + "membership_revision",
	}, s.c.Config.WorkerID, s.c.fingerprint+":"+s.c.incarnation).Err())

	// A member whose lease keeps renewing is a live peer, not a dead predecessor.
	live := "livebeef0001:1"
	require.NoError(t, r.HSet(ctx, s.c.prefix+"workers", live, "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc:"+uuid.NewString()).Err())
	require.NoError(t, r.ZAdd(ctx, s.c.prefix+"leases", redis.Z{Member: live, Score: float64(time.Now().UnixMilli() + 20000)}).Err())
	retired, err := s.retireExpiredMembersIfIdentityBlocked(ctx)
	require.NoError(t, err)
	require.Zero(t, retired)
	require.Equal(t, int64(2), r.HLen(ctx, s.c.prefix+"workers").Val())

	// An expired member with no lease row at all is ambiguous and stays.
	ambiguous := "unknowndefault0001:1"
	require.NoError(t, r.HSet(ctx, s.c.prefix+"workers", ambiguous, "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd:"+uuid.NewString()).Err())
	retired, err = s.retireExpiredMembersIfIdentityBlocked(ctx)
	require.NoError(t, err)
	require.Zero(t, retired)
	require.Equal(t, int64(3), r.HLen(ctx, s.c.prefix+"workers").Val())

	// A member whose admitted incarnation disagrees with the registry stays,
	// and so does every other candidate in the same pass: the mismatch is
	// ambiguity about a peer, so no member is retired until it is reconciled.
	conflict := "conflictbeef0001:1"
	require.NoError(t, r.HSet(ctx, s.c.prefix+"workers", conflict, "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee:"+uuid.NewString()).Err())
	require.NoError(t, r.ZAdd(ctx, s.c.prefix+"leases", redis.Z{Member: conflict, Score: float64(time.Now().UnixMilli() - 600000)}).Err())
	require.NoError(t, r.HSet(ctx, s.c.prefix+"admitted", conflict, "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff:"+uuid.NewString()).Err())
	expired := "expiredbeef0001:1"
	require.NoError(t, r.HSet(ctx, s.c.prefix+"workers", expired, "guardeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee:"+uuid.NewString()).Err())
	require.NoError(t, r.ZAdd(ctx, s.c.prefix+"leases", redis.Z{Member: expired, Score: float64(time.Now().UnixMilli() - 600000)}).Err())
	retired, err = s.retireExpiredMembersIfIdentityBlocked(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, retired)
	require.Equal(t, int64(4), r.HLen(ctx, s.c.prefix+"workers").Val())
	require.True(t, r.HExists(ctx, s.c.prefix+"workers", conflict).Val())
	require.False(t, r.HExists(ctx, s.c.prefix+"workers", expired).Val())

	// A present permit means live authority: never converge under it, even when
	// the roster now holds a provably dead member.
	permitExpired := "permitbeef0001:1"
	require.NoError(t, r.HSet(ctx, s.c.prefix+"workers", permitExpired, "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff00:"+uuid.NewString()).Err())
	require.NoError(t, r.ZAdd(ctx, s.c.prefix+"leases", redis.Z{Member: permitExpired, Score: float64(time.Now().UnixMilli() - 600000)}).Err())
	require.NoError(t, r.Set(ctx, s.c.Guard.PermitKey(), "live", 750*time.Millisecond).Err())
	retired, err = s.retireExpiredMembersIfIdentityBlocked(ctx)
	require.Error(t, err)
	require.Zero(t, retired)
	require.True(t, r.HExists(ctx, s.c.prefix+"workers", permitExpired).Val())
}

func boolPtr(v bool) *bool { return &v }
