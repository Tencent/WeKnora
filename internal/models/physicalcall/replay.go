package physicalcall

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
)

// ErrOutcomeUnknown must survive provider error formatting and every retry layer.
var ErrOutcomeUnknown = errors.New("physical model result unresolved; automatic replay denied")

// ReplayBlockedError identifies retained evidence without exposing model content.
type ReplayBlockedError struct {
	PhysicalCallID    string
	ProviderRequestID string
	Outcome           string
}

func (e *ReplayBlockedError) Error() string {
	return fmt.Sprintf("%v (physical_call_id=%s provider_request_id=%s outcome=%s)",
		ErrOutcomeUnknown, e.PhysicalCallID, e.ProviderRequestID, e.Outcome)
}

func (e *ReplayBlockedError) Unwrap() error { return ErrOutcomeUnknown }

// ReplayKey excludes process/task/attempt identities, retaining actual inputs.
// A real source, prompt, page context or model change gets a different identity.
func ReplayKey(m Metadata) string {
	m.TaskID, m.GenerationID, m.GenerationOwner, m.ReplayKey = "", "", "", ""
	// Operator bookkeeping must never create a different paid-request identity.
	m.RecoveryPlanID, m.RecoveryKnowledgeID, m.RecoverySourceVersion = "", "", ""
	m.MapStageReceiptKey = ""
	// New-page IDs and logical event IDs can change on document re-delivery.
	// Actual source, page context, slug and prompt still bind the paid request.
	m.LogicalOperationID, m.WikiPageID = "", ""
	m.AttemptNo = 0
	raw, _ := json.Marshal(m)
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}

// UncertainReplayKey identifies identical actual model inputs across changes
// to unrelated admission epochs. It is used only to deny uncertain repeats;
// it never restores output or replaces a live authority/publication fence.
func UncertainReplayKey(m Metadata) string {
	m.SourceRevision, m.SourceSetFingerprint = "", ""
	return ReplayKey(m)
}

type observationKey struct{}

// Observation is request-local. It also survives providers that stringify errors.
type Observation struct {
	mu        sync.Mutex
	blocked   *ReplayBlockedError
	admission error
}

// Observe tracks the safety of one client call independently of error wrapping.
func Observe(ctx context.Context) (context.Context, *Observation) {
	o := &Observation{}
	return context.WithValue(ctx, observationKey{}, o), o
}

// Err returns retained physical evidence when replay is unsafe after client failure.
func (o *Observation) Err() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.admission != nil {
		return o.admission
	}
	if o.blocked == nil {
		return nil
	}
	evidence := *o.blocked
	return &evidence
}

func observeAdmission(ctx context.Context, err error) {
	if o, ok := ctx.Value(observationKey{}).(*Observation); ok {
		o.mu.Lock()
		o.admission = err
		o.mu.Unlock()
	}
}

func observe(ctx context.Context, result Finished, safe bool) {
	if o, ok := ctx.Value(observationKey{}).(*Observation); ok {
		o.mu.Lock()
		defer o.mu.Unlock()
		if safe {
			o.blocked = nil
		} else {
			o.blocked = &ReplayBlockedError{result.PhysicalCallID, result.ProviderRequestID, result.Outcome}
		}
	}
}

// RetrySafeHTTPError permits only explicit, complete rejection with no reported
// generation usage. Gateway 408/5xx may follow successful paid processing.
func RetrySafeHTTPError(result Finished) bool {
	if result.Outcome != "http_error" || !result.BodyComplete || result.HTTPStatus == nil {
		return false
	}
	for _, n := range []*int64{result.Usage.InputTokens, result.Usage.OutputTokens, result.Usage.CachedInputTokens} {
		if n != nil && *n > 0 {
			return false
		}
	}
	switch *result.HTTPStatus {
	case 400, 401, 403, 404, 422, 429:
		return true
	default:
		return false
	}
}
