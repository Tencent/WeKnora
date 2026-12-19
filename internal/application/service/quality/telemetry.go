package quality

import (
	"context"
	"encoding/json"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/retrieval/trace"
)

// Only the collector loop touches these counters. Never pass an incoming
// request context, a query, any ID, or a database/provider error to this sink.
type traceWindow struct {
	bytes, stored, flushes, failed, capped, excluded, previousDrops uint64
	duration                                                        time.Duration
	stages                                                          map[stageLabel]stageTotal
}
type (
	stageLabel struct{ profile, stage, outcome string }
	stageTotal struct{ calls, timed, micros int64 }
)

func emitQualityMetric(fields logger.Fields) {
	logger.Info(logger.WithFields(context.Background(), fields), "retrieval_quality")
}

func (w *traceWindow) observe(v batch) {
	w.bytes += uint64(v.bytes)
	w.stored++
	var snap trace.Snapshot
	if json.Unmarshal(v.row.Summary, &snap) != nil {
		return
	}
	if w.stages == nil {
		w.stages = make(map[stageLabel]stageTotal)
	}
	for _, call := range snap.Calls {
		for _, s := range call.Stages {
			key := stageLabel{call.Profile, s.Kind, s.Status}
			a := w.stages[key]
			a.calls++
			if s.Elapsed > 0 {
				a.timed++
				a.micros += s.Elapsed
			}
			w.stages[key] = a
		}
	}
}

// Values are deltas over a flush interval. A full tenant quota is a lost
// capture. Deliberate exclusions (withdrawn, no longer authorized) aren't.
func (c *Collector) emit() {
	w := c.window
	total := c.Dropped()
	c.window = traceWindow{previousDrops: total}
	dropped := total - w.previousDrops
	if w.flushes == 0 && dropped == 0 {
		return
	}
	emitQualityMetric(logger.Fields{
		"trace_bytes": w.bytes, "trace_stored": w.stored, "trace_flush_seconds": w.duration.Seconds(),
		"trace_flush_count": w.flushes, "trace_excluded": w.excluded,
	})
	for reason, n := range map[string]uint64{
		"queue":    dropped - w.failed - w.capped,
		"database": w.failed, "quota": w.capped,
	} {
		if n > 0 {
			emitQualityMetric(logger.Fields{"trace_dropped_total": n, "reason": reason})
		}
	}
	for key, x := range w.stages {
		emitQualityMetric(logger.Fields{
			"profile": key.profile, "stage": key.stage, "outcome": key.outcome,
			"retrieval_outcome_total": x.calls, "retrieval_stage_seconds": float64(x.micros) / 1e6, "timed": x.timed,
		})
	}
}
