package service

import (
	"context"
	"os"
	"strings"
	"time"
)

// WikiIngestTimeout is shared by automatic, manual and recovery triggers.
// Asynq serializes timeouts in whole seconds. Reject durations that would
// disable its deadline or outlive the housekeeping hold on a stalled queue.
func WikiIngestTimeout() time.Duration {
	d, err := time.ParseDuration(strings.TrimSpace(os.Getenv("WEKNORA_WIKI_INGEST_TIMEOUT")))
	if err != nil || d < time.Second || d > 24*time.Hour {
		return time.Hour
	}
	return d.Truncate(time.Second)
}

func wikiClaimLifetime() time.Duration {
	return max(wikiClaimStaleAfter, WikiIngestTimeout()+30*time.Minute)
}

// Reserve time inside the actual delivery deadline. A worker may be processing
// an old trigger with a different timeout. A shorter child deadline must never
// cancel its parent or be used for the durable handoff.
func wikiWorkContext(ctx context.Context, reserve time.Duration, divisor int) (context.Context, context.CancelFunc) {
	if end, ok := ctx.Deadline(); ok {
		left := time.Until(end)
		return context.WithDeadline(ctx, end.Add(-min(reserve, max(0, left/time.Duration(divisor)))))
	}
	return context.WithCancel(ctx)
}

func wikiPhaseContext(ctx context.Context, limit time.Duration, divisor int) (context.Context, context.CancelFunc) {
	if end, ok := ctx.Deadline(); ok {
		limit = min(limit, time.Until(end)/time.Duration(divisor))
	}
	return context.WithTimeout(ctx, limit)
}

// Only the publication of durable receipts and the final counter transaction
// may use the cleanup grace. All documents share a single absolute deadline,
// so a backlog cannot extend it per page. Preserve explicit worker shutdown.
func wikiSettlementContext(ctx context.Context) (context.Context, context.CancelFunc) {
	end, ok := ctx.Deadline()
	if !ok || ctx.Err() == context.Canceled {
		return context.WithCancel(ctx)
	}
	grace, cancel := context.WithDeadline(context.WithoutCancel(ctx), end.Add(wikiIngestCleanupTimeout))
	stop := context.AfterFunc(ctx, func() {
		if ctx.Err() == context.Canceled {
			cancel()
		}
	})
	return grace, func() {
		stop()
		cancel()
	}
}
