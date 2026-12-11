package physicalcall

import (
	"context"
	"encoding/hex"
	"errors"
	"sync"
	"sync/atomic"
)

// ErrRecoveryBudgetExhausted stops dispatch while retaining original work.
var ErrRecoveryBudgetExhausted = errors.New("source recovery model-call budget exhausted; durable work retained")

type (
	recoveryScopeKey struct{}
	recoveryScope    struct {
		plan, source, version                                   string
		denied                                                  atomic.Bool
		unresolved                                              atomic.Bool
		mapResults, mapPlans, summaries, pageResults, committed atomic.Int64
		failureMu                                               sync.Mutex
		failures                                                []SourceRecoveryFailure
	}
)

// NoteSourceRecoveryUnresolved prevents settlement after an uncertain model call.
func NoteSourceRecoveryUnresolved(ctx context.Context) {
	if s, ok := ctx.Value(recoveryScopeKey{}).(*recoveryScope); ok {
		s.unresolved.Store(true)
	}
}

// SourceRecoveryUnresolved reports an uncertain result in this recovery delivery.
func SourceRecoveryUnresolved(ctx context.Context) bool {
	s, ok := ctx.Value(recoveryScopeKey{}).(*recoveryScope)
	return ok && s.unresolved.Load()
}

// SourceRecoveryStats counts verified reuse without granting read or write authority.
type SourceRecoveryStats struct {
	MapResults  int64                   `json:"reused_model_map_results"`
	MapPlans    int64                   `json:"reused_durable_map_plans"`
	Summaries   int64                   `json:"reused_verified_summaries"`
	PageResults int64                   `json:"reused_saved_page_results"`
	Committed   int64                   `json:"acknowledged_committed_pages"`
	Failures    []SourceRecoveryFailure `json:"failure_diagnostics,omitempty"`
}

// SourceRecoveryFailure contains fixed stage/reason codes, never provider bodies.
type SourceRecoveryFailure struct {
	Stage           string `json:"stage"`
	Reason          string `json:"reason"`
	PhysicalCallID  string `json:"physical_call_id,omitempty"`
	PhysicalOutcome string `json:"physical_outcome,omitempty"`
}

// NoteSourceRecoveryFailure preserves bounded diagnostics when content logging is disabled.
func NoteSourceRecoveryFailure(ctx context.Context, stage, reason string, causes ...error) {
	s, ok := ctx.Value(recoveryScopeKey{}).(*recoveryScope)
	if !ok {
		return
	}
	s.failureMu.Lock()
	defer s.failureMu.Unlock()
	if len(s.failures) < 16 {
		failure := SourceRecoveryFailure{Stage: stage, Reason: reason}
		if len(causes) > 0 {
			var blocked *ReplayBlockedError
			if errors.As(causes[0], &blocked) {
				id, err := hex.DecodeString(blocked.PhysicalCallID)
				if err == nil && len(id) == 16 {
					failure.PhysicalCallID = hex.EncodeToString(id)
				}
				switch blocked.Outcome {
				case "http_success", "http_error", "outcome_unknown", "response_headers_received",
					"response_incomplete", "transport_failed", "admission_denied":
					failure.PhysicalOutcome = blocked.Outcome
				}
			}
		}
		s.failures = append(s.failures, failure)
	}
}

// NoteSourceRecoveryReuse records the kind of result reused by this delivery.
func NoteSourceRecoveryReuse(ctx context.Context, kind string) {
	s, ok := ctx.Value(recoveryScopeKey{}).(*recoveryScope)
	if !ok {
		return
	}
	switch kind {
	case "map_result":
		s.mapResults.Add(1)
	case "map_plan":
		s.mapPlans.Add(1)
	case "summary":
		s.summaries.Add(1)
	case "page_result":
		s.pageResults.Add(1)
	case "committed":
		s.committed.Add(1)
	}
}

// SourceRecoveryCounters returns the delivery's current reuse observations.
func SourceRecoveryCounters(ctx context.Context) SourceRecoveryStats {
	s, ok := ctx.Value(recoveryScopeKey{}).(*recoveryScope)
	if !ok {
		return SourceRecoveryStats{}
	}
	s.failureMu.Lock()
	failures := append([]SourceRecoveryFailure(nil), s.failures...)
	s.failureMu.Unlock()
	return SourceRecoveryStats{
		MapResults:  s.mapResults.Load(),
		MapPlans:    s.mapPlans.Load(),
		Summaries:   s.summaries.Load(),
		PageResults: s.pageResults.Load(),
		Committed:   s.committed.Load(),
		Failures:    failures,
	}
}

// WithSourceRecovery is issued after checking a persisted operator plan against
// the worker's current canonical source inputs. It cannot grant source access.
func WithSourceRecovery(ctx context.Context, plan, source, version string) context.Context {
	return context.WithValue(ctx, recoveryScopeKey{}, &recoveryScope{plan: plan, source: source, version: version})
}

// ApplySourceRecovery attaches the verified recovery identity to a physical call.
func ApplySourceRecovery(ctx context.Context, metadata *Metadata) {
	if scope, ok := ctx.Value(recoveryScopeKey{}).(*recoveryScope); ok {
		metadata.RecoveryPlanID = scope.plan
		metadata.RecoveryKnowledgeID = scope.source
		metadata.RecoverySourceVersion = scope.version
	}
}

func markRecoveryBudgetDenied(ctx context.Context) {
	if scope, ok := ctx.Value(recoveryScopeKey{}).(*recoveryScope); ok {
		scope.denied.Store(true)
	}
}

// RecoveryBudgetDenied reports a denied admission in this delivery.
func RecoveryBudgetDenied(ctx context.Context) bool {
	scope, ok := ctx.Value(recoveryScopeKey{}).(*recoveryScope)
	return ok && scope.denied.Load()
}
