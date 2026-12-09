package repository

import (
	"context"
	"errors"
	"sort"
	"sync"
)

// WikiReadDiagnostics keeps reason codes for the personal endpoint. Counts and unavailable source
// identifiers belong in an administrator's audit, never in retrieval output.
type WikiReadDiagnostics struct {
	mu      sync.Mutex
	reasons map[string]bool
}
type wikiReadDiagnosticsKey struct{}

// WithWikiReadDiagnostics shares diagnostics throughout one retrieval request.
func WithWikiReadDiagnostics(ctx context.Context) (context.Context, *WikiReadDiagnostics) {
	if d, ok := ctx.Value(wikiReadDiagnosticsKey{}).(*WikiReadDiagnostics); ok {
		return ctx, d
	}
	d := &WikiReadDiagnostics{reasons: map[string]bool{}}
	return context.WithValue(ctx, wikiReadDiagnosticsKey{}, d), d
}

// RecordWikiReadReason records an omission without source identifiers or counts.
func RecordWikiReadReason(ctx context.Context, reason string) {
	if d, ok := ctx.Value(wikiReadDiagnosticsKey{}).(*WikiReadDiagnostics); ok {
		d.mu.Lock()
		d.reasons[reason] = true
		d.mu.Unlock()
	}
}

// Reasons returns a sorted copy of the observed reason codes.
func (d *WikiReadDiagnostics) Reasons() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	result := make([]string, 0, len(d.reasons))
	for reason := range d.reasons {
		result = append(result, reason)
	}
	sort.Strings(result)
	return result
}

type wikiVerificationFailure struct {
	reason string
	cause  error
}

func (e *wikiVerificationFailure) Error() string { return "wiki verification incomplete: " + e.reason }
func (e *wikiVerificationFailure) Unwrap() error { return e.cause }
func wikiVerificationError(reason string) error {
	return &wikiVerificationFailure{reason: reason, cause: ErrWikiMCPUnverified}
}

func wikiReadFailureReason(err error) string {
	var failure *wikiVerificationFailure
	if errors.As(err, &failure) {
		return failure.reason
	}
	return "verification_required"
}
