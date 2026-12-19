// Package retrieval executes a previously authorized KB search plan. It owns
// neither user permissions nor entrance-specific ranking and answer policy.
package retrieval

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/retrieval/trace"
	"github.com/Tencent/WeKnora/internal/types"
)

// Entrypoint profiles and supported search modes.
const (
	Quick     = "quick"
	SearchAPI = "search_api"
	AgentTool = "agent_tool"
	MCPTool   = "mcp_tool"
	Hybrid    = "hybrid"
	Keyword   = "keyword"
	Semantic  = "semantic"
)

type profileKey struct{}

// WithProfile tags a request with its entrypoint for gradual rollout.
func WithProfile(ctx context.Context, profile string) context.Context {
	return context.WithValue(ctx, profileKey{}, profile)
}

// Profile resolves the selected entrypoint or the supplied fallback.
func Profile(ctx context.Context, fallback string) string {
	if p, ok := ctx.Value(profileKey{}).(string); ok {
		return p
	}
	return fallback
}

// Enabled checks the entrypoint and optional tenant restriction.
// Each ingress can be migrated or rolled back independently, e.g.
// quick@12,agent_tool. A request only ever dispatches one executor.
func Enabled(ctx context.Context, profile string) bool {
	setting := os.Getenv("WEKNORA_RETRIEVAL_ENGINE_PROFILES")
	if setting == "" {
		return false
	}
	tenant := strconv.FormatUint(types.CallerFromContext(ctx).TenantID, 10)
	for v := range strings.SplitSeq(setting, ",") {
		name, id, scoped := strings.Cut(strings.TrimSpace(v), "@")
		if (name == profile || name == "*") && (!scoped || id == tenant) {
			return true
		}
	}
	return false
}

// Backend performs model resolution, embedding and scoped hybrid search.
type Backend interface {
	ResolveEmbeddingModelKeys(context.Context, []*types.KnowledgeBase) map[string]string
	GetQueryEmbedding(context.Context, string, string) ([]float32, error)
	HybridSearch(context.Context, string, types.SearchParams) ([]*types.SearchResult, error)
}

type imageEmbedder interface {
	GetQueryImageEmbedding(context.Context, string, []byte) ([]float32, error)
}

// Request describes authorized targets and the caller's retrieval semantics.
type Request struct {
	Query   string
	Image   []byte
	Targets types.SearchTargets
	Bases   []*types.KnowledgeBase
	// Modes are resolved by the tool's capability filter. Missing known
	// bases have no chunk index. Quick search uses the flags in Params.
	Modes  map[string]string
	Mode   string
	Params types.SearchParams
}

// Hit associates each search result with its executed mode.
type Hit struct {
	Row  *types.SearchResult
	Mode string
}

// Batch distinguishes successful hits, partial failures and keyword fallbacks.
type Batch struct {
	Hits      []Hit
	Calls     int
	Failures  []string
	Fallbacks map[string]string
	Err       error
}

// Engine shares grouped recall scheduling while leaving ranking to the caller.
type Engine struct{ Backend Backend }

type target struct {
	*types.SearchTarget
	kb   *types.KnowledgeBase
	mode string
}

type execution struct {
	sync.Mutex
	result  Batch
	backend Backend
	request Request
}

// Retrieve executes the authorized target groups and joins their results.
func (e Engine) Retrieve(ctx context.Context, r Request) Batch {
	x := execution{backend: e.Backend, request: r}
	bases := make(map[string]*types.KnowledgeBase, len(r.Bases))
	for _, kb := range r.Bases {
		if kb != nil {
			bases[kb.ID] = kb
		}
	}
	keys := e.Backend.ResolveEmbeddingModelKeys(ctx, r.Bases)
	groups := make(map[string][]target)
	for _, st := range r.Targets {
		if st == nil || st.KnowledgeBaseID == "" {
			continue
		}
		id := st.KnowledgeBaseID
		if st.Type == types.SearchTargetTypeKnowledge && len(st.KnowledgeIDs) == 0 {
			trace.Mark(ctx, "empty_scope", "skipped", 1, 0)
			continue
		}
		mode := r.Mode
		if r.Mode != "" {
			if m, ok := r.Modes[id]; ok {
				mode = m
			} else if bases[id] != nil {
				continue
			}
		}
		key := keys[id]
		groups[key] = append(groups[key], target{st, bases[id], mode})
	}
	var wg sync.WaitGroup
	for key, g := range groups {
		if ctx.Err() != nil {
			x.failed([]string{g[0].KnowledgeBaseID}, ctx.Err())
			break
		}
		if key == "" && len(r.Image) > 0 && !r.Params.DisableVectorMatch {
			// Never bind an unresolved image to an arbitrary group's vector space.
			for _, t := range g {
				wg.Go(func() { x.group(ctx, []target{t}, true) })
			}
			continue
		}
		wg.Go(func() { x.group(ctx, g, key != "") })
	}
	wg.Wait()
	if x.result.Err != nil {
		status := "partial"
		if len(x.result.Failures) == x.result.Calls {
			status = "failed"
		}
		trace.Mark(ctx, "targets", status, len(r.Targets), len(x.result.Hits))
	}
	return x.result
}

func (x *execution) failed(ids []string, err error) {
	x.Lock()
	defer x.Unlock()
	x.result.Calls++
	x.result.Failures = append(x.result.Failures, fmt.Sprintf("%v: %v", ids, err))
	if x.result.Err == nil {
		x.result.Err = err
	}
}

func (x *execution) guard(ctx context.Context, ids []string) {
	if recover() != nil {
		logger.Errorf(ctx, "[Retrieval] adapter panic: %s", debug.Stack())
		x.failed(ids, errors.New("knowledge base search failed with an internal error"))
	}
}

func (x *execution) embed(ctx context.Context, kb string) ([]float32, error) {
	if len(x.request.Image) == 0 {
		return x.backend.GetQueryEmbedding(ctx, kb, x.request.Query)
	}
	if m, ok := x.backend.(imageEmbedder); ok {
		return m.GetQueryImageEmbedding(ctx, kb, x.request.Image)
	}
	return nil, errors.New("this deployment cannot embed a query image")
}

func (x *execution) group(ctx context.Context, g []target, resolved bool) {
	ids := make([]string, 0, len(g))
	needsVector := false
	for _, t := range g {
		ids = append(ids, t.KnowledgeBaseID)
		needsVector = needsVector || t.mode != Keyword
	}
	defer x.guard(ctx, ids)
	p := x.request.Params
	p.SkipContextEnrichment = true
	p.QueryText = x.request.Query
	if resolved && needsVector && !p.DisableVectorMatch {
		start := time.Now()
		v, err := x.embed(ctx, ids[0])
		if err != nil {
			if len(x.request.Image) > 0 {
				x.failed(ids, fmt.Errorf("knowledge base %s cannot embed the query image: %w", ids[0], err))
				trace.Mark(ctx, "embedding", "failed", len(g), 0)
				return
			}
			g = x.keywordFallback(g, err)
			trace.Mark(ctx, "embedding", "degraded", len(ids), len(g))
			p.DisableVectorMatch = true
		} else {
			p.QueryEmbedding = v
			trace.Record(ctx, trace.Stage{
				Kind: "embedding", Input: len(g), Output: 1,
				Elapsed: time.Since(start).Microseconds(),
			}, 0, nil, nil)
		}
	}
	var calls sync.WaitGroup
	combined := make(map[string][]string)
	for _, t := range g {
		if t.Type == types.SearchTargetTypeKnowledgeBase && len(t.TagIDs) == 0 &&
			len(t.ScopeTagIDs) == 0 && !t.DisableRecallThresholds && len(t.KnowledgeIDs) == 0 {
			combined[t.mode] = append(combined[t.mode], t.KnowledgeBaseID)
			continue
		}
		if t.Type != types.SearchTargetTypeKnowledge && t.Type != types.SearchTargetTypeKnowledgeBase {
			x.failed([]string{t.KnowledgeBaseID}, errors.New("invalid retrieval target"))
			continue
		}
		scoped := p
		scoped.VectorThreshold, scoped.KeywordThreshold = t.RecallThresholds(p.VectorThreshold, p.KeywordThreshold)
		scoped.KnowledgeIDs = slices.Clone(t.KnowledgeIDs)
		scoped.TagIDs = slices.Clone(t.TagIDs)
		scoped.ScopeTagIDs = slices.Clone(t.ScopeTagIDs)
		calls.Go(func() { x.search(ctx, []string{t.KnowledgeBaseID}, t.mode, scoped) })
	}
	for mode, kbs := range combined {
		all := p
		all.KnowledgeBaseIDs = kbs
		calls.Go(func() { x.search(ctx, kbs, mode, all) })
	}
	calls.Wait()
}

// Keep per-entrypoint fallback semantics. Semantic-only tools must fail
// without a vector. Quick search can still ask a keyword-capable base.
func (x *execution) keywordFallback(g []target, cause error) []target {
	runnable := make([]target, 0, len(g))
	for _, t := range g {
		id := t.KnowledgeBaseID
		switch t.mode {
		case Semantic:
			x.failed([]string{id}, fmt.Errorf("query embedding failed: %w", cause))
			continue
		case Hybrid:
			x.Lock()
			if x.result.Fallbacks == nil {
				x.result.Fallbacks = make(map[string]string)
			}
			x.result.Fallbacks[id] = fmt.Sprintf("query embedding failed, semantic search skipped: %v", cause)
			x.Unlock()
			t.mode = Keyword
		case "":
			if t.kb != nil &&
				(t.kb.Type == types.KnowledgeBaseTypeFAQ || (!t.kb.IsKeywordEnabled() && t.kb.IsVectorEnabled())) {
				x.failed([]string{id}, fmt.Errorf("knowledge base %s has no keyword fallback: %w", id, cause))
				continue
			}
		}
		runnable = append(runnable, t)
	}
	return runnable
}

func (x *execution) search(ctx context.Context, ids []string, mode string, p types.SearchParams) {
	defer x.guard(ctx, ids)
	if err := ctx.Err(); err != nil {
		x.failed(ids, err)
		return
	}
	if mode != "" {
		p.DisableVectorMatch = mode == Keyword
		p.DisableKeywordsMatch = mode == Semantic
	}
	var start time.Time
	if trace.Enabled(ctx) {
		start = time.Now()
	}
	rows, err := x.backend.HybridSearch(ctx, ids[0], p)
	if !start.IsZero() {
		status := "ok"
		if err != nil {
			status = "failed"
		}
		trace.Record(ctx, trace.Stage{
			Kind: "hybrid_search", Input: len(ids), Output: len(rows),
			Status: status, Elapsed: time.Since(start).Microseconds(),
		}, 0, nil, nil)
	}
	if err != nil {
		x.failed(ids, err)
		return
	}
	x.Lock()
	defer x.Unlock()
	x.result.Calls++
	for _, row := range rows {
		if row != nil {
			x.result.Hits = append(x.result.Hits, Hit{row, mode})
		}
	}
}
