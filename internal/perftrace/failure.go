package perftrace

import (
	"context"
	"database/sql/driver"
	"errors"
)

// FailureStage is a fixed operation location, never a caller-supplied label.
type FailureStage uint8

// FailureCause is a fixed error category without input, identity or error text.
type FailureCause uint8

// Fixed operation locations bound the anonymous failure projection.
const (
	FailureStageUnknown FailureStage = iota
	FailureAuthentication
	FailureScopeResolution
	FailureMetadataQuery
	FailureMetadataHydration
	FailureCandidateRetrieval
	FailureCanonicalCandidate
	FailureSourceVerification
	FailureFinalAuthorization
	FailureFinalPublication
	FailureOutputProjection
	FailureDocumentRead
	FailureWikiRetrieval
	FailureToolExecution
	FailureTransport
	failureStageCount
)

// Fixed error categories keep generic execution failures separate from denial.
const (
	CauseUnknown FailureCause = iota
	CausePermissionDenied
	CauseKeyInvalid
	CauseUserInactive
	CauseSourceProof
	CauseMetadataMissing
	CauseDependencyUnavailable
	CauseDatabaseQuery
	CauseConnectionWait
	CauseCanceled
	CauseDeadline
	CauseStreamInterrupted
	CauseBudgetExhausted
	CauseCandidateRejected
	CauseOutputRejected
	CauseInvalidArguments
	CausePanic
	failureCauseCount
)

var failureStages = [...]string{
	"unknown", "authentication", "scope_resolution", "metadata_query", "metadata_hydration",
	"candidate_retrieval", "canonical_candidate", "source_verification", "final_authorization",
	"final_publication", "output_projection", "document_read", "wiki_retrieval", "tool_execution", "transport",
}

var failureCauses = [...]string{
	"unknown_execution_error", "permission_denied", "key_invalid", "user_inactive", "source_proof_failed",
	"metadata_missing", "dependency_unavailable", "database_query_failed", "connection_wait",
	"context_canceled", "request_deadline", "stream_interrupted", "execution_budget_exhausted",
	"candidate_rejected", "output_rejected", "invalid_arguments", "internal_panic",
}

// FailureDetail contains only server-owned labels and an optional SQLSTATE.
type FailureDetail struct {
	Stage    string `json:"stage"`
	Cause    string `json:"cause"`
	SQLState string `json:"sql_state,omitempty"`
}

type operationFailure struct {
	stage FailureStage
	cause FailureCause
	err   error
}

// Error never copies the wrapped error's potentially sensitive text. Unwrap
// preserves the original errors.Is/As behavior and all existing fail-closed
// decisions; this annotation is not an authorization or recovery instruction.
func (e *operationFailure) Error() string {
	return "personal operation failed: " + failureStages[e.stage]
}
func (e *operationFailure) Unwrap() error { return e.err }

// WithFailure annotates an error without changing its sentinel identity.
func WithFailure(stage FailureStage, cause FailureCause, err error) error {
	if err == nil {
		return nil
	}
	if stage >= failureStageCount {
		stage = FailureStageUnknown
	}
	if cause >= failureCauseCount {
		cause = CauseUnknown
	}
	// Keep the deepest annotated cause instead of replacing it at every layer.
	var prior *operationFailure
	if errors.As(err, &prior) {
		if prior.cause == CauseUnknown && cause != CauseUnknown {
			return &operationFailure{stage: prior.stage, cause: cause, err: err}
		}
		return err
	}
	return &operationFailure{stage: stage, cause: cause, err: err}
}

func failureDetail(stage FailureStage, err error) FailureDetail {
	cause := CauseUnknown
	var typed *operationFailure
	if errors.As(err, &typed) {
		stage, cause = typed.stage, typed.cause
	}
	// Cancellation is causal evidence even when a higher layer adds a generic
	// source/query annotation. Never infer connection-pool waiting from it.
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		cause = CauseDeadline
	case errors.Is(err, context.Canceled):
		cause = CauseCanceled
	case errors.Is(err, driver.ErrBadConn) && cause == CauseUnknown:
		cause = CauseDependencyUnavailable
	}
	if stage >= failureStageCount {
		stage = FailureStageUnknown
	}
	detail := FailureDetail{Stage: failureStages[stage], Cause: failureCauses[cause]}
	var coded interface{ SQLState() string }
	if errors.As(err, &coded) {
		state := coded.SQLState()
		valid := len(state) == 5
		for _, c := range state {
			valid = valid && (c >= '0' && c <= '9' || c >= 'A' && c <= 'Z')
		}
		if valid {
			detail.SQLState = state
			if cause == CauseUnknown {
				detail.Cause = failureCauses[CauseDatabaseQuery]
			}
		}
	}
	return detail
}

// RecordFailure records a terminal failure on this request's trace, if present.
// Callers must not record a candidate error they recover or safely exclude.
func RecordFailure(ctx context.Context, stage FailureStage, err error) {
	if err == nil {
		return
	}
	t, _ := ctx.Value(key{}).(*Trace)
	if t == nil {
		return
	}
	detail := failureDetail(stage, err)
	t.mu.Lock()
	defer t.mu.Unlock()
	// A generic outer boundary must not hide a more precise inner diagnosis.
	morePrecise := t.failure != nil && t.failure.Cause == failureCauses[CauseUnknown] &&
		detail.Cause != failureCauses[CauseUnknown]
	if t.failure == nil || morePrecise {
		t.failure = &detail
	}
}

// FailureFromContext returns an owned copy of this request's bounded diagnosis.
func FailureFromContext(ctx context.Context) (FailureDetail, bool) {
	t, _ := ctx.Value(key{}).(*Trace)
	if t == nil {
		return FailureDetail{}, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.failure == nil {
		return FailureDetail{}, false
	}
	return *t.failure, true
}
