// Package perftrace records bounded, anonymous MCP stage durations, never inputs.
package perftrace

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"
)

type key struct{}

// Stage is a fixed label; callers cannot put knowledge or credential data in it.
type Stage uint8

// Fixed stages describe work within a personal MCP request.
const (
	Auth Stage = iota
	Resolve
	Snapshot
	DimensionSQL
	BM25SQL
	VectorSQL
	Embedding
	Merge
	Serialize
	UsageAnalytics
	WikiSourceProof
	WikiCandidates
	WikiOutputProof
	SearchWorkQueue
	CandidateCompute
	CandidateJoin
	WikiCandidateSQL
	WikiSeal
	WikiLinkedPages
	GitLabAuthorization
	stageCount
)

// AdmissionLoad is the numeric global and current-user scheduler snapshot.
type AdmissionLoad struct {
	Active     int    `json:"active"`
	Queued     int    `json:"queued"`
	UserActive int    `json:"user_active"`
	UserQueued int    `json:"user_queued"`
	Rejected   uint64 `json:"rejected_total"`
}

var names = [stageCount]string{
	"auth", "resolve", "snapshot", "dimension_sql", "bm25_sql", "vector_sql", "embedding", "merge", "serialize",
	"usage_analytics", "wiki_source_proof", "wiki_candidates", "wiki_output_proof",
	"search_work_queue",
	"candidate_compute", "candidate_join",
	"wiki_candidate_sql", "wiki_seal", "wiki_linked_pages", "gitlab_authorization",
}

// Trace belongs to one HTTP request; no user ID, query, result, or Key is stored.
type Trace struct {
	mu        sync.Mutex
	id        string
	start     time.Time
	authDone  bool
	duration  [stageCount]time.Duration
	count     [stageCount]uint64
	admission map[string]any
	failure   *FailureDetail
}

// ID is an immutable, server-generated correlation ID, never a principal ID.
func (t *Trace) ID() string {
	if t == nil {
		return ""
	}
	return t.id
}

// IDFromContext allows the existing usage ledger to correlate anonymous load
// records to its authenticated attribution without copying user IDs into logs.
func IDFromContext(ctx context.Context) string {
	t, _ := ctx.Value(key{}).(*Trace)
	return t.ID()
}

// New creates a server-generated identifier, independent of caller headers.
func New(ctx context.Context) (context.Context, *Trace) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return ctx, nil
	}
	t := &Trace{id: hex.EncodeToString(id[:]), start: time.Now()}
	return context.WithValue(ctx, key{}, t), t
}

// Measure returns a no-op outside traced personal MCP requests.
func Measure(ctx context.Context, stage Stage) func() {
	t, _ := ctx.Value(key{}).(*Trace)
	if t == nil || stage >= stageCount {
		return func() {}
	}
	start := time.Now()
	return func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.duration[stage] += time.Since(start)
		t.count[stage]++
	}
}

// Authenticated marks entry into the authenticated handler, before scope resolve.
func Authenticated(ctx context.Context) {
	t, _ := ctx.Value(key{}).(*Trace)
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.authDone {
		t.duration[Auth] = time.Since(t.start)
		t.count[Auth] = 1
		t.authDone = true
	}
}

// Admission accepts only server-owned class/outcome labels and numeric load.
// User identities, credentials and RPC inputs never enter this projection.
func Admission(ctx context.Context, class, outcome string, wait time.Duration, load AdmissionLoad) {
	t, _ := ctx.Value(key{}).(*Trace)
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.admission = map[string]any{
		"class": class, "outcome": outcome, "wait_ms": float64(wait.Microseconds()) / 1000, "load": load,
	}
}

// AdmissionReleased records the gauge after this request gives its permit back.
func AdmissionReleased(ctx context.Context, load AdmissionLoad) {
	t, _ := ctx.Value(key{}).(*Trace)
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.admission != nil {
		t.admission["after_release"] = load
	}
}

// Summary contains overlapping inclusive stages; durations must not be summed.
func (t *Trace) Summary() map[string]any {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	stages := make(map[string]any, stageCount)
	for stage, name := range names {
		stages[name] = map[string]any{"ms": float64(t.duration[stage].Microseconds()) / 1000, "calls": t.count[stage]}
	}
	out := map[string]any{
		"request": t.id, "total_ms": float64(time.Since(t.start).Microseconds()) / 1000,
		"authenticated": t.authDone, "inclusive_stages": stages,
		"admission": t.admission,
	}
	if t.failure != nil {
		out["failure"] = *t.failure
	}
	return out
}
