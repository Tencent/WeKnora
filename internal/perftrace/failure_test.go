package perftrace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
)

func TestFailureKeepsWrappedSemanticsWithoutRawText(t *testing.T) {
	private := errors.New("credential-token private-document-title SELECT sensitive_body")
	err := WithFailure(FailureSourceVerification, CauseSourceProof, private)
	if !errors.Is(err, private) || strings.Contains(err.Error(), private.Error()) {
		t.Fatal("annotation lost error identity or disclosed private text")
	}
	ctx, trace := New(context.Background())
	RecordFailure(ctx, FailureToolExecution, fmt.Errorf("outer private value: %w", err))
	RecordFailure(ctx, FailureTransport, errors.New("generic outer error"))
	detail, ok := FailureFromContext(ctx)
	if !ok || detail.Stage != "source_verification" || detail.Cause != "source_proof_failed" {
		t.Fatal("outer boundary replaced the typed inner failure")
	}
	encoded, _ := json.Marshal(trace.Summary())
	privateMarkers := []string{
		"credential-token", "private-document-title", "sensitive_body", "outer private value",
	}
	for _, word := range privateMarkers {
		if strings.Contains(string(encoded), word) {
			t.Fatal("trace copied private error material")
		}
	}
}

func TestFailureUnknownAndCancellationAreNotPermissionDenials(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{errors.New("resource denied or unavailable"), "unknown_execution_error"},
		{fmt.Errorf("opaque: %w", context.Canceled), "context_canceled"},
		{fmt.Errorf("opaque: %w", context.DeadlineExceeded), "request_deadline"},
	} {
		ctx, _ := New(context.Background())
		RecordFailure(ctx, FailureMetadataQuery, tc.err)
		got, ok := FailureFromContext(ctx)
		if !ok || got.Cause != tc.want {
			t.Fatal("failure was masked as a permission denial")
		}
	}
}

func TestFailureConcurrentBoundedAndRequestLocal(t *testing.T) {
	ctx, trace := New(context.Background())
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			wrapped := WithFailure(FailureMetadataQuery, CauseDatabaseQuery, errors.New("private"))
			RecordFailure(ctx, FailureCandidateRetrieval, wrapped)
		}()
	}
	wg.Wait()
	encoded, _ := json.Marshal(trace.Summary())
	if len(encoded) > 2300 || strings.Contains(string(encoded), "private") {
		t.Fatal("failure projection grew with the number of errors")
	}
	other, _ := New(ctx)
	if _, ok := FailureFromContext(other); ok {
		t.Fatal("failure crossed request boundaries")
	}
	RecordFailure(context.Background(), FailureTransport, errors.New("private"))
	if _, ok := FailureFromContext(context.Background()); ok {
		t.Fatal("untraced requests acquired global failure state")
	}
}

func TestFailureInvalidLabelsAndNilRemainBounded(t *testing.T) {
	if WithFailure(FailureToolExecution, CauseUnknown, nil) != nil {
		t.Fatal("nil error became a failure")
	}
	ctx, _ := New(context.Background())
	RecordFailure(ctx, FailureToolExecution, WithFailure(255, 255, errors.New("private")))
	detail, ok := FailureFromContext(ctx)
	if !ok || detail.Stage != "unknown" || detail.Cause != "unknown_execution_error" {
		t.Fatal("invalid numeric labels escaped the fixed vocabulary")
	}
}
