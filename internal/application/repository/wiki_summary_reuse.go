package repository

import (
	"context"
	"errors"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
)

// ReusableWikiSummary reads through the ordinary generation guard and rechecks
// the complete producer proof. It never reconstructs a proof from source_refs.
// This is only for an unchanged source, default instructions and an existing
// pipeline summary; publication and source completion still use normal ingest.
func ReusableWikiSummary(
	ctx context.Context,
	repo interfaces.WikiPageRepository,
	kb, source, slug string,
) (*types.WikiPage, error) {
	r, ok := repo.(*wikiPageRepository)
	proof, _ := ctx.Value(wikiGenerationProofKey{}).(*wikiGenerationProof)
	if !ok || proof == nil || proof.Replacement == nil || !proof.Replacement.selected {
		return nil, nil
	}
	page, err := r.GetBySlug(ctx, kb, slug)
	if errors.Is(err, ErrWikiPageNotFound) || errors.Is(err, gorm.ErrRecordNotFound) ||
		errors.Is(err, ErrWikiMCPUnverified) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if page.PageType != types.WikiPageTypeSummary || page.LastEditSource != types.WikiEditSourcePipeline ||
		(page.Status != types.WikiPageStatusDraft && page.Status != types.WikiPageStatusPublished) ||
		strings.TrimSpace(
			page.Content,
		) == "" || len(page.SourceKnowledgeIDs()) != 1 || page.SourceKnowledgeIDs()[0] != source {
		return nil, nil
	}
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		fresh, e := wikiDependencies(tx, kb, proof)
		if e != nil {
			return e
		}
		return verifyWikiProof(tx, page, fresh, false, nil)
	})
	if errors.Is(err, ErrWikiMCPUnverified) || errors.Is(err, ErrWikiMCPInputsChanged) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return page, nil
}
