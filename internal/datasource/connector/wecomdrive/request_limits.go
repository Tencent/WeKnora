package wecomdrive

import (
	"context"
	"crypto/sha256"
	"errors"
	"maps"
	"sync"
	"time"
)

const (
	requestInterval = 1500 * time.Millisecond
	rateLimitWait   = 30 * time.Second
	maxRateRetries  = 2
)

// Browsing, sync jobs and task retries create separate clients. Pace their
// CLI requests together per bot in this process, without retaining credentials.
var driveRequests = &requestGate{interval: requestInterval}

type requestGate struct {
	mu       sync.Mutex
	interval time.Duration
	next     map[[32]byte]time.Time
	sweep    time.Time
}

func (g *requestGate) wait(ctx context.Context, key [32]byte, auth bool) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		g.mu.Lock()
		now := time.Now()
		if !now.Before(g.sweep) {
			maps.DeleteFunc(g.next, func(_ [32]byte, until time.Time) bool { return !until.After(now) })
			g.sweep = now.Add(time.Minute)
		}
		delay := g.next[key].Sub(now)
		if delay <= 0 {
			if g.next == nil {
				g.next = make(map[[32]byte]time.Time)
			}
			// A fresh client needs to authenticate before its first CLI call.
			if !auth {
				g.next[key] = now.Add(g.interval)
			}
			g.mu.Unlock()
			return nil
		}
		g.mu.Unlock()

		// Recheck after waking: another client may have extended the cooldown.
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
}

// Retry a single exchange, including its nested API status. In particular,
// throttling while polling must not resubmit the original export task.
func (c *client) withRateLimit(ctx context.Context, auth bool, send func() error) error {
	key := sha256.Sum256([]byte(c.botID))
	for attempt := 0; ; attempt++ {
		if err := c.gate.wait(ctx, key, auth); err != nil {
			// An export's own polling deadline can expire during cooldown
			// while the parent sync is still active. Stop the throttled bot.
			if attempt > 0 && errors.Is(err, context.DeadlineExceeded) {
				return errors.Join(rateLimited, err)
			}
			return err
		}
		err := send()
		if !errors.Is(err, rateLimited) {
			return err
		}
		// Even after exhaustion, protect the next sync or picker request.
		c.gate.mu.Lock()
		c.gate.next[key] = time.Now().Add(rateLimitWait)
		c.gate.mu.Unlock()
		if attempt == maxRateRetries {
			return err
		}
		if c.onRetry != nil {
			c.onRetry(attempt+1, rateLimitWait)
		}
	}
}
