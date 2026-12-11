package repository

import (
	"context"
	"encoding/json"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
)

// IsWikiSourceVersionChanged recognizes the typed provenance failure, including wrapped errors.
func IsWikiSourceVersionChanged(err error) bool {
	return wikiReadFailureReason(err) == "source_version_changed"
}

// BeginWikiPublishedSourceRefresh lets a normal ingest batch replace pages
// invalidated only by its current, verified source publications. It neither
// authorizes operator recovery nor accepts unknown historical provenance.
func BeginWikiPublishedSourceRefresh(
	ctx context.Context, repo interfaces.WikiPageRepository, kb string, inputs ...string,
) (context.Context, error) {
	if len(inputs) == 0 || len(inputs) > 2048 {
		return ctx, ErrWikiMCPUnverified
	}
	published := make(map[string]bool, len(inputs))
	for _, id := range inputs {
		if id == "" {
			return ctx, ErrWikiMCPUnverified
		}
		published[id] = true
	}
	return beginWikiPreservingGeneration(ctx, repo, kb, published, nil)
}

// BeginWikiPublishedPageFinalize carries only current, sealed producer inputs
// across the durable finalize handoff. Queued titles and summaries grant no
// authority and are never used to reconstruct historical source content.
func BeginWikiPublishedPageFinalize(
	ctx context.Context, repo interfaces.WikiPageRepository, kb string, slugs []string,
) (context.Context, error) {
	if len(slugs) == 0 || len(slugs) > 2000 {
		return ctx, ErrWikiMCPUnverified
	}
	return beginWikiPreservingGeneration(ctx, repo, kb, nil, slugs)
}

func wikiPublishedFinalizeSources(
	tx *gorm.DB, pages []*types.WikiPage, proof *wikiGenerationProof, slugs []string,
) (map[string]bool, error) {
	wanted := make(map[string]bool, len(slugs))
	for _, slug := range slugs {
		if slug == "" {
			return nil, ErrWikiMCPUnverified
		}
		wanted[slug] = true
	}
	published := map[string]bool{}
	for _, page := range pages {
		if !wanted[page.Slug] {
			continue
		}
		if page.Status != types.WikiPageStatusPublished && !isWikiDerivedHistory(page) {
			return nil, ErrWikiMCPUnverified
		}
		if err := verifyWikiProof(tx, page, proof, false, nil); err != nil {
			return nil, err
		}
		var seal WikiMCPProvenance
		if err := tx.Where("page_id=? AND tenant_id=? AND knowledge_base_id=?",
			page.ID, proof.Tenant, proof.KB).Take(&seal).Error; err != nil {
			return nil, err
		}
		if isWikiManualSeal(&seal) {
			return nil, ErrWikiMCPUnverified
		}
		var versions map[string]string
		if err := json.Unmarshal([]byte(seal.SourceVersions), &versions); err != nil {
			return nil, ErrWikiMCPUnverified
		}
		for id, version := range versions {
			if version == "" || version != proof.Sources[id] || proof.EmptySources[id] {
				return nil, ErrWikiMCPUnverified
			}
			published[id] = true
		}
		delete(wanted, page.Slug)
	}
	if len(wanted) != 0 || len(published) == 0 {
		return nil, ErrWikiMCPUnverified
	}
	return published, nil
}

func verifyWikiPublishedSourceRefresh(
	tx *gorm.DB, page *types.WikiPage, current *wikiGenerationProof,
	published map[string]bool, failure error,
) error {
	if !IsWikiSourceVersionChanged(failure) {
		return failure
	}
	var seal WikiMCPProvenance
	if err := tx.Where("page_id=? AND tenant_id=? AND knowledge_base_id=?",
		page.ID, current.Tenant, current.KB).Take(&seal).Error; err != nil {
		return err
	}
	if isWikiManualSeal(&seal) {
		return failure
	}
	// The old body, dependency closure and seal must be intact. Only the
	// versions of this batch's verified publications may have changed.
	if err := verifyWikiSeal(page, current, &seal, nil, false); err != nil {
		return err
	}
	var previous map[string]string
	if err := json.Unmarshal([]byte(seal.SourceVersions), &previous); err != nil {
		return ErrWikiMCPUnverified
	}
	changed := false
	for id, version := range previous {
		if version == current.Sources[id] {
			continue
		}
		if !published[id] || current.Sources[id] == "" || current.EmptySources[id] {
			return failure
		}
		changed = true
	}
	if !changed {
		return failure
	}
	return nil
}
