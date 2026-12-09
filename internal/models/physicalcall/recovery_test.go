package physicalcall

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
)

func TestPhysicalRecoveryFailureDiagnosticsAreBoundedIsolatedAndCopied(t *testing.T) {
	ctx := WithSourceRecovery(context.Background(), "plan", "source", "version")
	var workers sync.WaitGroup
	for i := 0; i < 32; i++ {
		workers.Go(func() { NoteSourceRecoveryFailure(ctx, "map_key", "checkpoint_unavailable") })
	}
	workers.Wait()
	first := SourceRecoveryCounters(ctx)
	if len(first.Failures) != 16 {
		t.Fatal("failure evidence must be bounded across concurrent workers")
	}
	first.Failures[0].Reason = "changed by reader"
	if SourceRecoveryCounters(ctx).Failures[0].Reason != "checkpoint_unavailable" {
		t.Fatal("reader mutated shared recovery diagnostics")
	}
	if len(SourceRecoveryCounters(context.Background()).Failures) != 0 {
		t.Fatal("diagnostics leaked outside the source recovery delivery")
	}
}

type budgetDeniedRecorder struct{ Recorder }

func (r budgetDeniedRecorder) Start(context.Context, Started) error {
	return ErrRecoveryBudgetExhausted
}

func TestPhysicalRecoveryBudgetStopsBeforeHTTPAndSurvivesClientFormatting(t *testing.T) {
	var calls atomic.Int64
	server := httptest.NewServer(
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { calls.Add(1); w.WriteHeader(200) }),
	)
	defer server.Close()
	ctx := WithSourceRecovery(context.Background(), "plan", "source", "version")
	ctx = WithScope(ctx, budgetDeniedRecorder{}, Metadata{TenantID: 1, LogicalOperationID: "logical", ModelID: "model"})
	ctx, observation := Observe(ctx)
	client := clientFor(server)
	_, err := send(ctx, t, client, server.URL)
	if !errors.Is(err, ErrRecoveryBudgetExhausted) {
		t.Fatalf("budget identity lost: %v", err)
	}
	if calls.Load() != 0 || !RecoveryBudgetDenied(ctx) {
		t.Fatal("exhausted budget must retain work before any HTTP request")
	}
	if !errors.Is(observation.Err(), ErrRecoveryBudgetExhausted) || errors.Is(observation.Err(), ErrOutcomeUnknown) {
		t.Fatal("known unsent budget refusal must not be classified as an unknown paid call")
	}
}

func TestPhysicalRecoveryPlanCannotBypassReplayIdentity(t *testing.T) {
	metadata := Metadata{
		TenantID:           1,
		LogicalOperationID: "logical",
		KnowledgeBaseID:    "kb",
		ModelID:            "model",
		SourceContentHash:  "actual-source-inputs",
		PromptHash:         "actual-prompt",
	}
	before := ReplayKey(metadata)
	ApplySourceRecovery(WithSourceRecovery(context.Background(), "new-plan", "same-source", "same-version"), &metadata)
	if ReplayKey(metadata) != before {
		t.Fatal("changing the operator plan must not authorize a duplicate paid call")
	}
	stable := UncertainReplayKey(metadata)
	metadata.SourceRevision = "new-admission-epoch"
	metadata.SourceSetFingerprint = "unrelated-KB-fence-change"
	if UncertainReplayKey(metadata) != stable {
		t.Fatal("unrelated epochs must not admit an identical uncertain request")
	}
	metadata.PromptHash = "actual-new-page-context"
	if UncertainReplayKey(metadata) == stable {
		t.Fatal("a changed actual request must retain a distinct identity")
	}
}

func TestPhysicalRecoveryTracksUnresolvedAndReuseWithoutGrantingAuthority(t *testing.T) {
	ctx := WithSourceRecovery(context.Background(), "plan", "source", "version")
	NoteSourceRecoveryReuse(ctx, "map_plan")
	NoteSourceRecoveryReuse(ctx, "committed")
	if SourceRecoveryCounters(ctx).MapPlans != 1 || SourceRecoveryCounters(ctx).Committed != 1 {
		t.Fatal("lost source reuse counters")
	}
	if SourceRecoveryUnresolved(ctx) {
		t.Fatal("known reused results are not unknown paid calls")
	}
	NoteSourceRecoveryUnresolved(ctx)
	if !SourceRecoveryUnresolved(ctx) {
		t.Fatal("suppressed provider failures must remain visible to the source worker")
	}
	if SourceRecoveryUnresolved(context.Background()) {
		t.Fatal("source recovery facts must not leak to another request")
	}
}
