// Package trace records retrieval decisions without storing queries, passages,
// model payloads, free-form errors, or backend credentials. All names and
// reason codes must be server constants. Nil recorders are the disabled path.
package trace

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"sync"
	"time"
)

// Persisted schema version and encoded record size limits.
const (
	SchemaVersion = 1
	OnlineBytes   = 128 << 10
	ProbeBytes    = 512 << 10
	maxStages     = 128
)

// Evidence identifies a passage without carrying its text.
type Evidence struct {
	KB       string `json:"kb_id,omitempty"`
	Document string `json:"knowledge_id,omitempty"`
	Chunk    string `json:"chunk_id,omitempty"`
	Revision *int   `json:"revision,omitempty"`
	Kind     string `json:"kind,omitempty"`
}

// Node links a candidate decision to earlier stages of the invocation.
type Node struct {
	Evidence
	ID      int      `json:"id"`
	Parents []int    `json:"parent_ids,omitempty"`
	In      int      `json:"rank_in,omitempty"`
	Out     int      `json:"rank_out,omitempty"`
	Score   *float64 `json:"score,omitempty"`
	Model   *float64 `json:"model_score,omitempty"`
	Reason  string   `json:"reason,omitempty"`
}

// Score omits non-finite values that cannot be represented in JSON.
func Score(v float64) *float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	return &v
}

// Stage records counts and optional bounded candidate decisions.
type Stage struct {
	Kind      string         `json:"kind"`
	Branch    int            `json:"branch_id"`
	Status    string         `json:"status"`
	Input     int            `json:"input_count"`
	Output    int            `json:"output_count"`
	Limit     int            `json:"limit,omitempty"`
	Threshold *float64       `json:"threshold,omitempty"`
	Elapsed   int64          `json:"elapsed_us,omitempty"`
	Reasons   map[string]int `json:"reason_counts,omitempty"`
	Nodes     []Node         `json:"nodes,omitempty"`
	Truncated bool           `json:"truncated,omitempty"`
}

// Invocation separates independent retrieval calls within one turn.
type Invocation struct {
	ID         int     `json:"id"`
	Profile    string  `json:"profile"`
	QueryHash  string  `json:"query_fingerprint,omitempty"`
	ScopeHash  string  `json:"scope_hash,omitempty"`
	PolicyHash string  `json:"config_hash,omitempty"`
	Stages     []Stage `json:"stages"`
}

// Snapshot captures the recorded coverage and its completeness limits.
type Snapshot struct {
	Schema       int          `json:"schema_version"`
	Coverage     string       `json:"coverage"`
	Calls        []Invocation `json:"invocations,omitempty"`
	Truncated    bool         `json:"truncated,omitempty"`
	Partial      bool         `json:"partial,omitempty"`
	Personalized bool         `json:"personalized,omitempty"`
	Duration     int64        `json:"elapsed_us"`
	// SingleKB is never accepted from the client. Mixed scope cannot be shared.
	SingleKB string `json:"single_owned_kb_id,omitempty"`
}

// Recorder serializes branch updates until the first terminal callback.
type Recorder struct {
	mu                                                    sync.Mutex
	data                                                  Snapshot
	key                                                   []byte
	start                                                 time.Time
	crossScope, sealed                                    bool
	maxCalls, maxRows, budget, nextID, branch, stageCount int
}
type handle struct {
	root   *Recorder
	call   int
	branch int
}
type contextKey struct{}

// Start attaches a request-local recorder. The caller supplies a tenant-derived key.
func Start(ctx context.Context, key []byte, detail, probe bool) (context.Context, *Recorder) {
	r := &Recorder{key: key, start: time.Now(), maxCalls: 8, maxRows: 200, budget: OnlineBytes}
	r.data.Schema = SchemaVersion
	r.data.Coverage = "summary"
	if detail {
		r.data.Coverage = "detail"
	}
	if probe {
		r.maxRows = 500
		r.budget = ProbeBytes
	}
	return context.WithValue(ctx, contextKey{}, handle{root: r}), r
}

func get(ctx context.Context) handle {
	h, _ := ctx.Value(contextKey{}).(handle)
	return h
}

// Enabled reports whether this request has a recorder.
func Enabled(ctx context.Context) bool { return get(ctx).root != nil }

// Detail reports whether per-candidate decisions are requested for this call.
func Detail(ctx context.Context) bool {
	h := get(ctx)
	return h.root != nil && h.call > 0 && h.root.data.Coverage == "detail"
}

// Begin allocates a distinct invocation even when two tools use the same arguments.
func Begin(ctx context.Context, profile, query string) context.Context {
	h := get(ctx)
	r := h.root
	if r == nil {
		return ctx
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sealed || len(r.data.Calls) >= r.maxCalls {
		if !r.sealed {
			r.data.Truncated = true
			r.data.SingleKB = ""
			r.crossScope = true
		}
		return context.WithValue(ctx, contextKey{}, handle{})
	}
	h.call = len(r.data.Calls) + 1
	r.branch++
	h.branch = r.branch
	r.data.Calls = append(r.data.Calls, Invocation{ID: h.call, Profile: profile, QueryHash: r.hash([]byte(query))})
	return context.WithValue(ctx, contextKey{}, h)
}

// Branch assigns a fresh identity to a parallel search path.
func Branch(ctx context.Context) context.Context {
	h := get(ctx)
	if h.root == nil {
		return ctx
	}
	h.root.mu.Lock()
	h.root.branch++
	h.branch = h.root.branch
	h.root.mu.Unlock()
	return context.WithValue(ctx, contextKey{}, h)
}

func (r *Recorder) hash(raw []byte) string {
	if len(r.key) == 0 {
		return ""
	}
	mac := hmac.New(sha256.New, r.key)
	mac.Write(raw)
	return hex.EncodeToString(mac.Sum(nil))
}

// Scope may only be called with the resolved targets, not the requested IDs.
// A missing, mixed or foreign scope permanently disqualifies the whole trace.
func Scope(ctx context.Context, ownedKB string, targets, policy any) {
	h := get(ctx)
	if h.call == 0 {
		return
	}
	scope, err := json.Marshal(targets)
	params, perr := json.Marshal(policy)
	r := h.root
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sealed {
		return
	}
	if err != nil || perr != nil || ownedKB == "" || (r.data.SingleKB != "" && r.data.SingleKB != ownedKB) {
		r.crossScope = true
	}
	if r.crossScope {
		r.data.SingleKB = ""
	} else {
		r.data.SingleKB = ownedKB
	}
	call := &r.data.Calls[h.call-1]
	call.ScopeHash = r.hash(scope)
	call.PolicyHash = r.hash(params)
}

// Personal prevents a turn with personalized context from being shared as diagnostics.
func Personal(ctx context.Context) {
	if r := get(ctx).root; r != nil {
		r.mu.Lock()
		defer r.mu.Unlock()
		if !r.sealed {
			r.data.Personalized = true
		}
	}
}

// Record copies only the first bounded set of numeric decisions. makeNode is
// not called for summaries. link lets the caller pass an ID to the next stage.
func Record(ctx context.Context, s Stage, n int, makeNode func(int) Node, link func(int, int)) {
	h := get(ctx)
	if h.call == 0 {
		return
	}
	r := h.root
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sealed {
		return
	}
	if s.Status == "" {
		s.Status = "ok"
	}
	if s.Status == "failed" || s.Status == "degraded" || s.Status == "partial" {
		r.data.Partial = true
	}
	if r.stageCount >= maxStages {
		r.data.Truncated = true
		return
	}
	r.stageCount++
	s.Branch = h.branch
	if r.data.Coverage == "detail" && makeNode != nil {
		if capacity := min(n, r.maxRows, r.budget/96); capacity > 0 {
			s.Nodes = make([]Node, 0, capacity)
		}
		for i := 0; i < n; i++ {
			if i >= r.maxRows || r.budget <= 0 {
				s.Truncated = true
				r.data.Truncated = true
				break
			}
			node := makeNode(i)
			r.nextID++
			node.ID = r.nextID
			if len(node.Parents) > 32 {
				node.Parents = node.Parents[:32]
				s.Truncated = true
				r.data.Truncated = true
			}
			// Estimate transient memory here. Seal enforces the exact encoded limit.
			r.budget -= 96 + len(node.Chunk) + len(node.KB) + len(node.Document) + len(node.Parents)*8
			s.Nodes = append(s.Nodes, node)
			if node.Reason != "" {
				if s.Reasons == nil {
					s.Reasons = make(map[string]int)
				}
				s.Reasons[node.Reason]++
			}
			if link != nil {
				link(i, node.ID)
			}
		}
	}
	c := &r.data.Calls[h.call-1]
	c.Stages = append(c.Stages, s)
}

// Mark records a stage outcome without individual candidates.
func Mark(ctx context.Context, kind, status string, in, out int) {
	Record(ctx, Stage{Kind: kind, Status: status, Input: in, Output: out}, 0, nil, nil)
}

// Summary retains stage counts and drops candidate identities.
func (s Snapshot) Summary() Snapshot {
	s.Coverage = "summary"
	calls := make([]Invocation, len(s.Calls))
	for i, c := range s.Calls {
		calls[i] = c
		calls[i].Stages = make([]Stage, 0, len(c.Stages))
		for _, stage := range c.Stages {
			stage.Nodes = nil
			calls[i].Stages = append(calls[i].Stages, stage)
		}
	}
	s.Calls = calls
	return s
}

// Seal transfers the snapshot exactly once. Late stream callbacks cannot mutate it.
func (r *Recorder) Seal() (Snapshot, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sealed {
		return Snapshot{}, false
	}
	r.sealed = true
	s := r.data
	s.Duration = time.Since(r.start).Microseconds()
	if s.Coverage == "detail" {
		raw, err := json.Marshal(s)
		limit := OnlineBytes
		if r.maxRows == 500 {
			limit = ProbeBytes
		}
		if err != nil || len(raw) > limit {
			s = s.Summary()
			s.Truncated = true
		}
	}
	return s, true
}
