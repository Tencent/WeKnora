package router

// recover_admission_hold.go — proactively recover orphaned held tasks from
// admission hold lists at startup.
//
// Background: hold lists live in Redis (persistent across restarts). Normally,
// when an in-flight task completes, the release middleware (registered in
// task.go via mux.Use) LPOPs one item from the hold list to backfill the slot.
// But if the process exits abnormally and the in-flight asynq task is
// permanently lost (asynq state lost / MaxRetry exhausted and housekept as
// failed / task explicitly deleted), nobody triggers release — the hold list
// retains payloads that silently wait out holdTTL (24h) before being discarded,
// and the corresponding knowledge rows are marked failed by housekeeping at
// staleThreshold (2h10m), requiring the user to re-upload. This is one root
// cause of the "possibly stuck → recovered by housekeeping" symptom.
//
// Recovery: at startup, scan every scope. For scopes whose counter==0 (no
// in-flight task will come to release), Enqueue all payloads from the hold list
// directly to the asynq default queue. Scopes with counter>0 are left alone —
// their in-flight task's release defer will drain normally, and enqueuing now
// would duplicate processing (doc:process has no TaskID, asynq does not dedup).
//
// Self-healing: after Enqueue these tasks go through the normal doc:process →
// release middleware → completion DECR (counter 0 → -1 → releaseScript clamps
// to SET 0) + LPOP hold (already empty → SREM active set). No side effects;
// counter/active-set auto-clean to zero.
//
// Failure handling: drain one item at a time (LPOP → Enqueue). On Enqueue
// failure, requeueRollbackScript RPUSHes the payload back to the hold tail
// (preserving FIFO tail order) + DECR (counter already 0 → clamped to 0). The
// payload is not lost; it waits for the next startup retry or holdTTL backstop.
//
// Idempotency: runs once at startup; the counter==0 check guarantees no overlap
// with in-flight tasks. Multiple startups on the same orphan scope: the first
// run LPOPs and enqueues everything; if all succeed, counter remains 0 (held
// tasks never increment counter) and hold is empty — subsequent runs are no-ops.

import (
	"context"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
)

// RecoverOrphanedHeldTasks is called once at startup to Enqueue payloads from
// counter==0 orphan scopes' hold lists directly into asynq. See the file header
// for full details.
//
// Idempotent and fail-open: returns silently when the controller is disabled,
// rdb is nil, or the client is unbound. When the client is unbound, LPOPing
// would extract a payload with nowhere to Enqueue — so hold is left untouched,
// waiting for the next startup once the client is ready, or for holdTTL.
func (c *TenantAdmissionController) RecoverOrphanedHeldTasks() {
	if c == nil || !c.enabled || c.rdb == nil || c.client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	labels, err := c.rdb.SMembers(ctx, activeSetKey).Result()
	if err != nil {
		logger.Warnf(ctx, "[TenantAdmission][Recover] SMEMBERS %s failed: %v", activeSetKey, err)
		return
	}

	recovered := 0
	for _, label := range labels {
		ck := admitKeyPrefix + label
		hk := holdKeyPrefix + label

		// counter>0 → an in-flight task will come to release and drain; do not
		// interfere (would cause duplicate processing). Missing key (redis.Nil)
		// is treated as 0.
		cnt, err := c.rdb.Get(ctx, ck).Int()
		if err != nil && !errors.Is(err, redis.Nil) {
			logger.Warnf(ctx, "[TenantAdmission][Recover] GET counter %s failed: %v", ck, err)
			continue
		}
		if cnt > 0 {
			continue
		}

		// counter==0: orphan scope. Drain one at a time: LPOP → Enqueue; on
		// failure, roll back to the hold tail.
		for {
			item, err := c.rdb.LPop(ctx, hk).Result()
			if err != nil {
				break // hold empty (redis: nil) or read error — done with this scope
			}
			payload := []byte(item)
			info, enqErr := c.client.Enqueue(asynq.NewTask(types.TypeDocumentProcess, payload, c.docProcessOpts()...))
			if enqErr != nil {
				// Roll back: RPUSH payload to hold tail + DECR (0→-1→clamped to 0).
				// Payload is not lost.
				if _, rbErr := requeueRollbackScript.Run(ctx, c.rdb,
					[]string{ck, hk},
					payload, int64(holdTTL.Seconds()),
				).Result(); rbErr != nil {
					logger.Errorf(ctx, "[TenantAdmission][Recover] requeueRollback ALSO failed for scope %s: %v (payload LOST in hold, will housekeep failed)", label, rbErr)
				} else {
					logger.Warnf(ctx, "[TenantAdmission][Recover] enqueue failed for orphan scope %s: %v — payload rolled back to hold tail", label, enqErr)
				}
				break // remaining payloads for this scope stay in hold; stop to avoid reordering
			}
			recovered++
			logger.Infof(ctx, "[TenantAdmission][Recover] re-enqueued orphaned held payload for scope %s (asynq id=%s)", label, info.ID)
		}
	}
	if recovered > 0 {
		logger.Infof(ctx, "[TenantAdmission][Recover] recovered %d orphaned held task(s) from counter==0 scopes", recovered)
	}
}
