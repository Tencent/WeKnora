package repository

import (
	"context"
	"encoding/json"
	"sort"
	"sync"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

type wikiInputTraceKey struct{}

// WikiMapInputContext excludes broad shared-page metadata from document-wide
// extraction. Reduce still reads the original shared page with its full proof.
func WikiMapInputContext(ctx context.Context) context.Context {
	p, _ := ctx.Value(wikiGenerationProofKey{}).(*wikiGenerationProof)
	if p == nil || p.Replacement == nil || p.Replacement.mapInputs == nil {
		return ctx
	}
	state := p.Replacement
	state.mu.Lock()
	ids := make([]string, 0, len(state.mapInputs))
	for id := range state.mapInputs {
		ids = append(ids, id)
	}
	state.mu.Unlock()
	sort.Strings(ids)
	return types.WithWikiVerifiedPageSubset(ctx, p.KB, ids)
}

// WikiInputTrace is a server-owned, per-operation input closure. It is never
// supplied by clients or reconstructed from an LLM's citation choices. Source
// authority and the full generation fence still run unchanged on every write.
type WikiInputTrace struct {
	mu    sync.Mutex
	proof *wikiGenerationProof
	ids   map[string]bool
	broad bool
}

// StartWikiInputTrace starts an operation-local closure from verified source IDs.
func StartWikiInputTrace(ctx context.Context, sources ...string) (context.Context, *WikiInputTrace) {
	p, _ := ctx.Value(wikiGenerationProofKey{}).(*wikiGenerationProof)
	// Older/full-inventory compositions lack the per-page guarded reader.
	// Preserve their conservative proof rather than narrowing an unseen input.
	if p == nil || p.Replacement == nil || !p.Replacement.selected {
		return ctx, nil
	}
	t := &WikiInputTrace{proof: p, ids: map[string]bool{}}
	for _, id := range sources {
		if p.Sources[id] == "" {
			t.broad = true
		} else {
			t.ids[id] = true
		}
	}
	return context.WithValue(ctx, wikiInputTraceKey{}, t), t
}

// WikiInputTraceActive reports whether the current producer records input reads.
func WikiInputTraceActive(ctx context.Context) bool {
	t, _ := ctx.Value(wikiInputTraceKey{}).(*WikiInputTrace)
	return t != nil
}

// SnapshotWikiInputTrace captures inputs to travel atomically with a cached value.
func SnapshotWikiInputTrace(ctx context.Context) *WikiInputTrace {
	t, _ := ctx.Value(wikiInputTraceKey{}).(*WikiInputTrace)
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	captured := &WikiInputTrace{proof: t.proof, ids: map[string]bool{}, broad: t.broad}
	for id := range t.ids {
		captured.ids[id] = true
	}
	return captured
}

// IncludeWikiInputTrace inherits the complete input closure of a cached value.
func IncludeWikiInputTrace(ctx context.Context, input *WikiInputTrace) {
	t, _ := ctx.Value(wikiInputTraceKey{}).(*WikiInputTrace)
	if t == nil || t == input {
		return
	}
	if input == nil || t.proof != input.proof {
		BroadenWikiInputTrace(ctx)
		return
	}
	input.mu.Lock()
	ids := make([]string, 0, len(input.ids))
	for id := range input.ids {
		ids = append(ids, id)
	}
	broad := input.broad
	input.mu.Unlock()
	t.mu.Lock()
	defer t.mu.Unlock()
	t.broad = t.broad || broad
	for _, id := range ids {
		t.ids[id] = true
	}
}

// BroadenWikiInputTrace retains the full closure for untraced legacy inputs.
func BroadenWikiInputTrace(ctx context.Context) {
	if t, _ := ctx.Value(wikiInputTraceKey{}).(*WikiInputTrace); t != nil {
		t.mu.Lock()
		t.broad = true
		t.mu.Unlock()
	}
}

// MergeWikiInputTraces combines map inputs for one reduce operation.
func MergeWikiInputTraces(ctx context.Context, inputs ...*WikiInputTrace) context.Context {
	ctx, t := StartWikiInputTrace(ctx)
	if t == nil {
		return ctx
	}
	if len(inputs) == 0 {
		t.broad = true
	}
	for _, input := range inputs {
		if input == nil || input.proof != t.proof {
			t.broad = true
			continue
		}
		input.mu.Lock()
		t.broad = t.broad || input.broad
		for id := range input.ids {
			t.ids[id] = true
		}
		input.mu.Unlock()
	}
	return ctx
}

func tracedWikiSources(ctx context.Context, p *wikiGenerationProof) map[string]string {
	t, _ := ctx.Value(wikiInputTraceKey{}).(*WikiInputTrace)
	if t == nil || t.proof != p {
		return p.Sources
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.broad || len(t.ids) == 0 {
		return p.Sources
	}
	out := make(map[string]string, len(t.ids))
	for id := range t.ids {
		if p.Sources[id] == "" {
			return p.Sources
		}
		out[id] = p.Sources[id]
	}
	return out
}

func traceWikiRead(db *gorm.DB, knowledge string, page *types.WikiPage, p *wikiGenerationProof) error {
	t, _ := db.Statement.Context.Value(wikiInputTraceKey{}).(*WikiInputTrace)
	if t == nil || t.proof != p {
		return nil
	}
	if knowledge != "" {
		t.mu.Lock()
		t.ids[knowledge] = true
		t.mu.Unlock()
	}
	if page == nil {
		return nil
	}
	if err := verifyWikiProof(db, page, p, false, nil); err != nil {
		return err
	}
	var seal WikiMCPProvenance
	if err := db.Session(&gorm.Session{NewDB: true}).Where("page_id=?", page.ID).Take(&seal).Error; err != nil {
		return err
	}
	if isWikiManualSeal(&seal) {
		BroadenWikiInputTrace(db.Statement.Context)
		return nil
	}
	if err := verifyWikiSeal(page, p, &seal, nil, true); err != nil {
		return err
	}
	var sources map[string]string
	if err := json.Unmarshal([]byte(seal.SourceVersions), &sources); err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for id := range sources {
		t.ids[id] = true
	}
	return nil
}

// Projection queries use Scan and do not execute WikiPage.AfterFind. Verify
// the exact returned fields against a full, sealed row before consuming them.
func traceWikiLiteReads(ctx context.Context, db *gorm.DB, kb string, rows []types.WikiPageLite) error {
	if !WikiInputTraceActive(ctx) || len(rows) == 0 {
		return nil
	}
	p, _ := ctx.Value(wikiGenerationProofKey{}).(*wikiGenerationProof)
	for _, row := range rows {
		var page types.WikiPage
		err := db.WithContext(ctx).Session(&gorm.Session{SkipHooks: true}).Table("wiki_pages AS traced_input").
			Where("knowledge_base_id=? AND tenant_id=? AND slug=? AND deleted_at IS NULL", kb, p.Tenant, row.Slug).
			Take(&page).Error
		if err != nil {
			return err
		}
		projection := types.WikiPageLite{
			Slug: page.Slug, Title: page.Title, PageType: page.PageType,
			Status: page.Status, Aliases: page.Aliases, OutLinks: page.OutLinks,
		}
		if wikiDigest(projection) != wikiDigest(row) {
			return ErrWikiMCPInputsChanged
		}
		if err = traceWikiRead(db.WithContext(ctx), "", &page, p); err != nil {
			return err
		}
	}
	return nil
}

func traceWikiSlugReads(ctx context.Context, db *gorm.DB, kb string, slugs []string) error {
	if !WikiInputTraceActive(ctx) || len(slugs) == 0 {
		return nil
	}
	var pages []*types.WikiPage
	if err := db.WithContext(ctx).Where("knowledge_base_id=? AND slug IN ?", kb, slugs).Find(&pages).Error; err != nil {
		return err
	}
	if len(pages) != len(slugs) {
		return ErrWikiMCPInputsChanged
	}
	return nil
}
