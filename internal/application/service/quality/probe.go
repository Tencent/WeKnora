package quality

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/retrieval"
	"github.com/Tencent/WeKnora/internal/retrieval/trace"
	"github.com/Tencent/WeKnora/internal/types"
)

// Scope limits a probe to an owned base and optional document and tag filters.
type Scope struct {
	KBs       []string         `json:"knowledge_base_ids"`
	Documents []string         `json:"knowledge_ids,omitempty"`
	Tags      []types.TagScope `json:"tag_scopes,omitempty"`
}

// Anchor identifies expected evidence across document or passage revisions.
type Anchor struct {
	Document  string   `json:"knowledge_id"`
	Chunk     string   `json:"chunk_id,omitempty"`
	Revision  *int     `json:"revision,omitempty"`
	QuoteHash string   `json:"quote_hash,omitempty"`
	Locator   *Locator `json:"locator,omitempty"`
}

// Locator describes a source span used to rebind evidence after splitting.
type Locator struct {
	Section string `json:"section,omitempty"`
	Start   int    `json:"start,omitempty"`
	End     int    `json:"end,omitempty"`
}

// Probe requests one isolated retrieval with optional expected evidence.
type Probe struct {
	Profile   string    `json:"profile"`
	Query     string    `json:"query"`
	Mode      string    `json:"mode,omitempty"`
	Limit     int       `json:"limit,omitempty"`
	Scope     Scope     `json:"scope"`
	Expected  []Anchor  `json:"expected,omitempty"`
	Overrides Overrides `json:"overrides"`
}

// Plan carries the authorized targets and resolved settings into the runner.
type Plan struct {
	Tool      *ToolExecution
	Query     string
	Profile   string
	Targets   types.SearchTargets
	Effective Policy
}

// ToolExecution carries only bounded, server-defined tool metadata.
type ToolExecution struct {
	Requested string `json:"requested_mode"`
	Mode      string `json:"mode"`
	Limit     int    `json:"limit"`
	Fallback  string `json:"fallback,omitempty"`
}

// Runner adapts production retrieval to a read-only experiment.
type Runner interface {
	Defaults(context.Context, string, *types.RetrievalConfig) (Policy, error)
	Retrieve(context.Context, Plan) ([]*types.SearchResult, error)
}

// Diagnosis identifies where confirmed evidence was retained or lost.
type Diagnosis struct {
	Expected Anchor `json:"expected"`
	Status   string `json:"status"`
	Path     []int  `json:"path,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// Preview exposes a bounded excerpt of an authorized result.
type Preview struct {
	trace.Evidence
	Excerpt string `json:"excerpt"`
}

// ProbeResult reports the effective settings, ranked evidence and decision trace.
type ProbeResult struct {
	Tool      *ToolExecution `json:"tool,omitempty"`
	Profile   string         `json:"executed_profile"`
	Policy    Policy         `json:"effective"`
	Hash      string         `json:"config_hash"`
	Ignored   []string       `json:"ignored,omitempty"`
	Trace     trace.Snapshot `json:"trace"`
	Results   []Preview      `json:"results,omitempty"`
	Diagnosis []Diagnosis    `json:"diagnoses,omitempty"`
}

func validIDs(ids []string, maxCount int) bool {
	if len(ids) > maxCount {
		return false
	}
	for i, id := range ids {
		if id == "" || id != strings.TrimSpace(id) || len(id) > 36 || slices.Contains(ids[:i], id) {
			return false
		}
	}
	return true
}

// ResolveScope is deliberately strict: a missing file is never treated as
// "select all", and a tag-only match cannot restore a failed file lookup.
func (s *Service) ResolveScope(ctx context.Context, tenant uint64, scope Scope) (types.SearchTargets, error) {
	if len(scope.KBs) != 1 || !validIDs(scope.KBs, 1) || !validIDs(scope.Documents, 50) || len(scope.Tags) > 1 {
		return nil, ErrInvalid
	}
	kb, err := s.OwnKB(ctx, tenant, scope.KBs[0])
	if err != nil {
		return nil, err
	}
	target := &types.SearchTarget{TenantID: tenant, KnowledgeBaseID: kb.ID, Type: types.SearchTargetTypeKnowledgeBase}
	ids := slices.Clone(scope.Documents)
	if len(ids) > 0 {
		docs, err := s.deps.Documents.GetKnowledgeBatch(ctx, tenant, ids)
		if err != nil || len(docs) != len(ids) {
			return nil, ErrMissing
		}
		for _, doc := range docs {
			if doc == nil || doc.KnowledgeBaseID != kb.ID || doc.TenantID != tenant {
				return nil, ErrMissing
			}
		}
	}
	if len(scope.Tags) > 0 {
		tags := scope.Tags[0].TagIDs
		if scope.Tags[0].KnowledgeBaseID != kb.ID || len(tags) == 0 || !validIDs(tags, 20) {
			return nil, ErrInvalid
		}
		authorized, err := s.deps.Tags.GetByIDs(ctx, tenant, tags)
		if err != nil || len(authorized) != len(tags) {
			return nil, ErrMissing
		}
		for _, tag := range authorized {
			if tag == nil || tag.KnowledgeBaseID != kb.ID || tag.TenantID != tenant {
				return nil, ErrMissing
			}
		}
		target.ScopeTagIDs = slices.Clone(tags)
		target.DisableRecallThresholds = true
		if kb.Type == types.KnowledgeBaseTypeFAQ {
			target.TagIDs = tags
		} else {
			selected, err := s.deps.Documents.ListKnowledgeIDsByTagIDs(ctx, tenant, kb.ID, tags)
			if err != nil {
				return nil, ErrUnavailable
			}
			if len(ids) > 0 {
				ids = slices.DeleteFunc(ids, func(id string) bool { return !slices.Contains(selected, id) })
			} else {
				ids = selected
			}
			if len(ids) == 0 {
				return nil, ErrMissing
			}
			if len(ids) > 500 {
				return nil, ErrInvalid
			}
		}
	}
	if len(ids) > 0 {
		slices.Sort(ids)
		target.KnowledgeIDs = ids
		target.Type = types.SearchTargetTypeKnowledge
		target.DisableRecallThresholds = true
	}
	return types.SearchTargets{target}, nil
}

// ResolvePolicy computes request-local settings without modifying tenant defaults.
func (s *Service) ResolvePolicy(ctx context.Context, tenant uint64, p Probe, explicit bool) (Policy, []string, error) {
	t, err := s.deps.Tenants.GetTenantByID(ctx, tenant)
	if err != nil || t == nil {
		return Policy{}, nil, ErrMissing
	}
	cfg, err := s.deps.Runner.Defaults(ctx, p.Profile, t.RetrievalConfig)
	if err != nil {
		return Policy{}, nil, ErrUnavailable
	}
	if p.Mode != "" {
		cfg.Mode = p.Mode
	}
	if p.Limit != 0 {
		cfg.Limit = p.Limit
	}
	ignored, err := cfg.Apply(p.Overrides, p.Profile, explicit)
	if err != nil {
		return Policy{}, nil, err
	}
	if p.Profile == retrieval.AgentTool && len(p.Scope.KBs) == 1 {
		kb, err := s.OwnKB(ctx, tenant, p.Scope.KBs[0])
		if err != nil {
			return Policy{}, nil, err
		}
		vector, keyword := kb.IsVectorEnabled(), kb.IsKeywordEnabled() && kb.Type != types.KnowledgeBaseTypeFAQ
		switch {
		case vector && !keyword:
			cfg.ResolvedMode = retrieval.Semantic
		case keyword && !vector:
			cfg.ResolvedMode = retrieval.Keyword
		default:
			cfg.ResolvedMode = cfg.Mode
		}
		if cfg.ResolvedMode != cfg.Mode {
			ignored = append(ignored, "single_index_"+cfg.ResolvedMode)
		}
		if cfg.ResolvedMode != retrieval.Hybrid {
			if p.Overrides.RRFK != nil || p.Overrides.VectorWeight != nil || p.Overrides.KeywordWeight != nil {
				ignored = append(ignored, "single_mode_no_fusion")
			}
			if cfg.ResolvedMode == retrieval.Semantic && p.Overrides.KeywordThreshold != nil {
				ignored = append(ignored, "no_keyword_recall")
			}
			if cfg.ResolvedMode == retrieval.Keyword && !cfg.RerankEnabled && p.Overrides.VectorThreshold != nil {
				ignored = append(ignored, "no_vector_recall")
			}
		}
	}
	if cfg.RerankEnabled {
		model, err := s.deps.Models.GetModelByID(ctx, cfg.RerankModelID)
		if err != nil || model == nil || model.Type != types.ModelTypeRerank {
			return Policy{}, nil, ErrMissing
		}
	}
	return cfg, ignored, nil
}

// RunProbe validates the scope before admitting a time-limited experiment.
func (s *Service) RunProbe(ctx context.Context, a Actor, p Probe) (ProbeResult, error) {
	if !FeaturesFor(a.Tenant).Studio {
		return ProbeResult{}, ErrMissing
	}
	if !a.Role.HasPermission(types.TenantRoleAdmin) {
		return ProbeResult{}, ErrDenied
	}
	s.mu.Lock()
	if s.probes[a.Tenant] >= 2 {
		s.mu.Unlock()
		return ProbeResult{}, ErrBusy
	}
	s.probes[a.Tenant]++
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.probes[a.Tenant]--
		if s.probes[a.Tenant] == 0 {
			delete(s.probes, a.Tenant)
		}
		s.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(isolated(ctx), 45*time.Second)
	defer cancel()
	p.Query = strings.TrimSpace(p.Query)
	if p.Profile == "" {
		p.Profile = retrieval.SearchAPI
	}
	if p.Query == "" || utf8.RuneCountInString(p.Query) > 2048 || len(p.Expected) > 20 ||
		(p.Profile != retrieval.SearchAPI && p.Profile != retrieval.AgentTool && p.Profile != retrieval.Quick) {
		return ProbeResult{}, ErrInvalid
	}
	targets, err := s.ResolveScope(ctx, a.Tenant, p.Scope)
	if err != nil {
		return ProbeResult{}, err
	}
	for _, e := range p.Expected {
		if _, err := s.resolveAnchor(ctx, a.Tenant, p.Scope.KBs[0], &e, false); err != nil {
			return ProbeResult{}, err
		}
	}
	cfg, ignored, err := s.ResolvePolicy(ctx, a.Tenant, p, targets.HasRecallThresholdOverride())
	if err != nil {
		return ProbeResult{}, err
	}
	result, err := s.run(ctx, a, Plan{Query: p.Query, Profile: p.Profile, Targets: targets, Effective: cfg})
	if err != nil {
		return ProbeResult{}, err
	}
	result.Ignored = ignored
	for _, e := range p.Expected {
		result.Diagnosis = append(result.Diagnosis, Diagnose(result.Trace, targets[0], e))
	}
	return result, nil
}

// Resolve evidence using the authoritative document and chunk. Never trust a
// client-supplied quote fingerprint or locator. Probes can inspect disabled
// evidence, while stored expectations must refer to an enabled revision.
func (s *Service) resolveAnchor(
	ctx context.Context,
	tenant uint64,
	kb string,
	e *Anchor,
	pin bool,
) (*types.Chunk, error) {
	if e.Document == "" || len(e.Document) > 36 || len(e.Chunk) > 36 {
		return nil, ErrInvalid
	}
	docs, err := s.deps.Documents.GetKnowledgeBatch(ctx, tenant, []string{e.Document})
	if err != nil || len(docs) != 1 || docs[0] == nil || docs[0].ID != e.Document ||
		docs[0].TenantID != tenant || docs[0].KnowledgeBaseID != kb {
		return nil, ErrMissing
	}
	if e.Chunk == "" {
		if e.Revision != nil || e.Locator != nil || e.QuoteHash != "" {
			return nil, ErrInvalid
		}
		return nil, nil
	}
	c, err := s.deps.Chunks.GetChunkByID(ctx, e.Chunk)
	if err != nil || c == nil || c.ID != e.Chunk || c.KnowledgeBaseID != kb ||
		c.TenantID != tenant || c.KnowledgeID != e.Document || pin && !c.IsEnabled {
		return nil, ErrMissing
	}
	hash := quoteHash(c.Content)
	if e.Revision != nil && c.ContentRevision != *e.Revision || e.QuoteHash != "" && e.QuoteHash != hash {
		return nil, ErrStale
	}
	if pin {
		rev := c.ContentRevision
		e.Revision = &rev
		e.QuoteHash = hash
		e.Locator = &Locator{Start: c.StartAt, End: c.EndAt}
	}
	return c, nil
}

func (s *Service) run(ctx context.Context, a Actor, p Plan) (ProbeResult, error) {
	ctx, r := trace.Start(isolated(ctx), TraceKey(a.Tenant), true, true)
	ctx = retrieval.WithFusion(retrieval.WithProfile(ctx, p.Profile), p.Effective.RetrievalConfig)
	if p.Profile != retrieval.AgentTool {
		ctx = trace.Begin(ctx, p.Profile, p.Query)
	}
	if p.Profile == retrieval.AgentTool {
		p.Tool = &ToolExecution{Requested: p.Effective.Mode, Mode: p.Effective.Mode, Limit: p.Effective.Limit}
	}
	rows, err := s.deps.Runner.Retrieve(ctx, p)
	snapshot, _ := r.Seal()
	if err != nil || ctx.Err() != nil {
		return ProbeResult{}, ErrUnavailable
	}
	if p.Tool != nil {
		if p.Tool.Mode == retrieval.Hybrid && p.Effective.ResolvedMode != "" &&
			p.Effective.ResolvedMode != retrieval.Hybrid {
			p.Tool.Mode = p.Effective.ResolvedMode
			p.Tool.Fallback = "single_index"
		}
		p.Effective.ResolvedMode = p.Tool.Mode
	}
	result := ProbeResult{
		Profile: p.Profile, Policy: p.Effective, Hash: Fingerprint(p.Effective.comparable()),
		Trace: snapshot, Tool: p.Tool,
	}
	if len(p.Targets) != 1 || snapshot.SingleKB != p.Targets[0].KnowledgeBaseID {
		return ProbeResult{}, ErrMissing
	}
	if _, err := s.OwnKB(ctx, a.Tenant, snapshot.SingleKB); err != nil {
		return ProbeResult{}, err
	}
	for _, row := range rows {
		if row == nil || row.KnowledgeBaseID != snapshot.SingleKB {
			return ProbeResult{}, ErrMissing
		}
		preview := []rune(row.Content)
		result.Results = append(result.Results, Preview{
			Evidence: retrieval.ResultNode(row).Evidence,
			Excerpt:  string(preview[:min(len(preview), 320)]),
		})
	}
	return result, nil
}

// Diagnose is conservative about absence: a partial or sampled trace can
// establish a hit but can't establish that an unseen candidate was rejected.
func Diagnose(s trace.Snapshot, target *types.SearchTarget, e Anchor) Diagnosis {
	d := Diagnosis{Expected: e, Status: "unknown"}
	if len(target.KnowledgeIDs) > 0 && !slices.Contains(target.KnowledgeIDs, e.Document) {
		d.Status = "out_of_scope"
		return d
	}
	if s.Coverage != "detail" || s.Truncated || s.Partial {
		return d
	}
	seenPool := false
	kept := make(map[int]bool)
	for _, call := range s.Calls {
		for _, stage := range call.Stages {
			if stage.Truncated {
				return Diagnosis{Expected: e, Status: "unknown"}
			}
			if stage.Kind == "vector" || stage.Kind == "keyword" || stage.Kind == "store" {
				seenPool = true
			}
			for _, n := range stage.Nodes {
				hit := n.Document == e.Document && (e.Chunk == "" || e.Chunk == n.Chunk)
				for _, parent := range n.Parents {
					if kept[parent] {
						hit = true
					}
				}
				if !hit {
					continue
				}
				if e.Revision != nil && stage.Kind == "materialize" && n.Out > 0 &&
					(n.Revision == nil || *n.Revision != *e.Revision) {
					return Diagnosis{Expected: e, Status: "stale"}
				}
				d.Path = append(d.Path, n.ID)
				if n.Out > 0 {
					kept[n.ID] = true
					if stage.Kind == "final" || stage.Kind == "tool_output" {
						d.Status = "selected"
						d.Reason = ""
					}
				} else if n.Reason != "" && d.Status != "selected" {
					d.Status = "dropped"
					d.Reason = n.Reason
				}
			}
		}
	}
	if len(d.Path) == 0 && seenPool {
		d.Status = "not_returned"
	}
	return d
}
