package repository

import (
	"context"
	"encoding/json"
	"sort"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

// WikiDerivedRefreshTarget is server-captured identity and dependency metadata.
// It deliberately has no old body, summary or chunk text. A queue payload is
// never authority: consumers resolve this target again from their live proof.
type WikiDerivedRefreshTarget struct {
	PageID, Slug, Title, PageType string
	BodyETag, EditSource          string
	SourceRefs                    types.StringArray
	Sources, ChangedSources       []string
	Version                       int
}

func wikiDerivedRefreshTarget(
	tx *gorm.DB, page *types.WikiPage, proof *wikiGenerationProof,
) (WikiDerivedRefreshTarget, error) {
	var seal WikiMCPProvenance
	if err := tx.Where("page_id=? AND tenant_id=? AND knowledge_base_id=?", page.ID, proof.Tenant, proof.KB).
		Take(&seal).Error; err != nil {
		return WikiDerivedRefreshTarget{}, err
	}
	var versions map[string]string
	if err := json.Unmarshal([]byte(seal.SourceVersions), &versions); err != nil {
		return WikiDerivedRefreshTarget{}, err
	}
	t := WikiDerivedRefreshTarget{
		PageID: page.ID, Slug: page.Slug, Title: page.Title, PageType: page.PageType,
		SourceRefs: append(types.StringArray(nil), page.SourceRefs...), Version: page.Version,
		BodyETag: page.BodyDependencyETag(), EditSource: page.LastEditSource,
	}
	for id, version := range versions {
		t.Sources = append(t.Sources, id)
		if proof.Sources[id] != version {
			t.ChangedSources = append(t.ChangedSources, id)
		}
	}
	sort.Strings(t.Sources)
	sort.Strings(t.ChangedSources)
	return t, nil
}

// A historical topic is not a permanent exclusion. A changed, verified source
// may support it again. Capture metadata only and reuse the exact row/source CAS;
// unchanged historical notices remain outside prompts and do not incur work.
func captureWikiHistoricalRefresh(
	tx *gorm.DB, page *types.WikiPage, proof *wikiGenerationProof,
	published map[string]bool, state *wikiPreservingGeneration,
) error {
	target, err := wikiDerivedRefreshTarget(tx, page, proof)
	if err != nil {
		return err
	}
	if len(target.ChangedSources) == 0 {
		return nil
	}
	for _, id := range target.ChangedSources {
		if !published[id] || proof.Sources[id] == "" || proof.EmptySources[id] {
			return ErrWikiMCPUnverified
		}
	}
	if state.stale[page.Slug] != "" {
		return ErrWikiPageConflict
	}
	state.stale[page.Slug] = wikiDigest(page)
	state.refresh[page.Slug] = target
	return nil
}

// WikiDerivedRefreshTargets enumerates only stale, sealed pages affected by this
// document's actual dependency change. Valid pages and unrelated pages are absent.
func WikiDerivedRefreshTargets(ctx context.Context, knowledge string) []WikiDerivedRefreshTarget {
	s := preservingGeneration(ctx)
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []WikiDerivedRefreshTarget
	for slug, t := range s.refresh {
		if s.stale[slug] == "" {
			continue
		}
		for _, id := range t.ChangedSources {
			if id == knowledge {
				t.SourceRefs = append(types.StringArray(nil), t.SourceRefs...)
				t.Sources = append([]string(nil), t.Sources...)
				t.ChangedSources = append([]string(nil), t.ChangedSources...)
				out = append(out, t)
				break
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slug < out[j].Slug })
	return out
}

// WikiPageHasCurrentContributions permits a retry to reuse only a page already
// admitted by the current guarded reader and citing every retried source.
// It grants no read/write authority and is disabled for operator regeneration.
func WikiPageHasCurrentContributions(ctx context.Context, page *types.WikiPage, sources []string) bool {
	s := preservingGeneration(ctx)
	proof, _ := ctx.Value(wikiGenerationProofKey{}).(*wikiGenerationProof)
	if s == nil || !s.selected || proof == nil || page == nil || len(sources) == 0 {
		return false
	}
	s.mu.Lock()
	readable := s.readable[page.ID]
	s.mu.Unlock()
	if !readable {
		return false
	}
	refs := map[string]bool{}
	for _, ref := range page.SourceRefs {
		refs[types.WikiSourceKnowledgeID(ref)] = true
	}
	for _, id := range sources {
		if id == "" || !refs[id] || proof.Sources[id] == "" || proof.EmptySources[id] {
			return false
		}
	}
	return true
}

func isWikiDerivedHistory(page *types.WikiPage) bool {
	if page.Status != types.WikiPageStatusArchived || page.LastEditSource != types.WikiEditSourcePipeline {
		return false
	}
	var meta struct {
		Refresh struct {
			State  string `json:"state"`
			Reason string `json:"reason"`
		} `json:"wiki_derived_refresh"`
	}
	return json.Unmarshal(page.PageMetadata, &meta) == nil && meta.Refresh.State == "historical" &&
		meta.Refresh.Reason == "not_supported_by_current_sources"
}

func mergeWikiDerivedMetadata(previous, next types.JSON) (types.JSON, error) {
	meta := map[string]json.RawMessage{}
	if len(previous) > 0 {
		if err := json.Unmarshal(previous, &meta); err != nil {
			return nil, err
		}
	}
	if meta == nil {
		meta = map[string]json.RawMessage{}
	}
	var additions map[string]json.RawMessage
	if len(next) > 0 {
		if err := json.Unmarshal(next, &additions); err != nil {
			return nil, err
		}
	}
	for k, v := range additions {
		meta[k] = v
	}
	b, err := json.Marshal(meta)
	return types.JSON(b), err
}

// Historical dependency evidence is retained atomically with its exact content
// revision. It never grants current read or generation authority.
func retainWikiDerivedRevisionProof(
	tx *gorm.DB, previous *types.WikiPage, revision string, metadata types.JSON,
) (types.JSON, error) {
	var seal WikiMCPProvenance
	if err := tx.Where("page_id=? AND tenant_id=? AND knowledge_base_id=?",
		previous.ID, previous.TenantID, previous.KnowledgeBaseID).Take(&seal).Error; err != nil {
		return nil, err
	}
	var meta map[string]json.RawMessage
	if err := json.Unmarshal(metadata, &meta); err != nil {
		return nil, err
	}
	var history []json.RawMessage
	if raw := meta["wiki_derived_revision_proofs"]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &history); err != nil {
			return nil, err
		}
	}
	entry, err := json.Marshal(struct {
		RevisionID     string            `json:"revision_id"`
		Version        int               `json:"version"`
		PageSHA256     string            `json:"page_sha256"`
		SourceVersions json.RawMessage   `json:"source_versions"`
		SourceRefs     types.StringArray `json:"source_refs"`
	}{revision, previous.Version, seal.PageSHA256, json.RawMessage(seal.SourceVersions), previous.SourceRefs})
	if err != nil {
		return nil, err
	}
	history = append(history, entry)
	meta["wiki_derived_revision_proofs"], err = json.Marshal(history)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(meta)
	return types.JSON(data), err
}
