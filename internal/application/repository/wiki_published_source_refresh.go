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
	return beginWikiPreservingGeneration(ctx, repo, kb, published)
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
