package limiter

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/redis/go-redis/v9"
)

type requestPacer interface {
	reserveRequest(ctx context.Context, key string, interval time.Duration) (wait time.Duration, err error)
}

// WaitForRequest spaces background request starts for a model. The Redis
// governor shares the pacing state across workers and the Lite governor
// shares it across clients within the process.
func WaitForRequest(ctx context.Context, key string, requestsPerMinute int) error {
	if requestsPerMinute <= 0 || key == "" || !types.IsBackgroundTask(ctx) {
		return nil
	}
	governorMu.RLock()
	pacer, ok := governor.(requestPacer)
	governorMu.RUnlock()
	if !ok {
		return nil
	}

	// Round up to match Redis' millisecond precision without exceeding the
	// configured rate. A single slot allows no accumulated burst after idle.
	ms := int(time.Minute / time.Millisecond)
	interval := time.Duration(1+(ms-1)/requestsPerMinute) * time.Millisecond
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		wait, err := pacer.reserveRequest(ctx, key, interval)
		if err != nil {
			// Match the concurrency governor's behavior on backend outages.
			logger.Warnf(ctx, "[ModelLimiter] request pacing failed for key=%s, failing open: %v", key, err)
			return ctx.Err()
		}
		if wait == 0 {
			return ctx.Err()
		}

		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// The key expires when another request may start. Reading the TTL in the
// same operation as the reservation prevents a race with another worker.
var reserveRequestScript = redis.NewScript(`
if redis.call('SET', KEYS[1], '1', 'NX', 'PX', ARGV[1]) then
    return 0
end
return math.max(1, redis.call('PTTL', KEYS[1]))
`)

func (l *redisLimiter) reserveRequest(ctx context.Context, key string, interval time.Duration) (time.Duration, error) {
	if l.rdb == nil {
		return 0, nil
	}
	ms, err := reserveRequestScript.Run(ctx, l.rdb, []string{"weknora:modelpace:" + key}, interval.Milliseconds()).Int64()
	return time.Duration(ms) * time.Millisecond, err
}

func (l *localLimiter) reserveRequest(_ context.Context, key string, interval time.Duration) (time.Duration, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if wait := l.nextRequest[key].Sub(now); wait > 0 {
		return wait, nil
	}
	l.nextRequest[key] = now.Add(interval)
	return 0, nil
}
