package repository

import (
	"context"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var errWikiPublicationFallback = errors.New("use ordinary Wiki metadata publication")

// PublishVerifiedWikiDrafts changes only status and updated_at, atomically.
// It retains each existing verified producer seal's exact input closure.
// Source authority and input epochs are checked before and after the batch;
// no published row becomes visible before the final check commits.
func PublishVerifiedWikiDrafts(
	ctx context.Context, repo interfaces.WikiPageRepository, kb string, slugs []string,
) (bool, error) {
	r, ok := repo.(*wikiPageRepository)
	p, _ := ctx.Value(wikiGenerationProofKey{}).(*wikiGenerationProof)
	if !ok || p == nil || p.KB != kb || r.db.Name() != "postgres" || len(slugs) > 2000 {
		return false, nil
	}
	unique := make(map[string]bool, len(slugs))
	for _, slug := range slugs {
		unique[slug] = true
	}
	if len(unique) == 0 {
		return true, nil
	}
	keys := make([]string, 0, len(unique))
	for slug := range unique {
		keys = append(keys, slug)
	}
	err := withWikiMCPProofWrite(ctx, func() error {
		return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			// Preserve page -> epoch lock ordering used by ordinary writes.
			var pages []*types.WikiPage
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("tenant_id=? AND knowledge_base_id=? AND slug IN ?", p.Tenant, kb, keys).
				Order("id").Find(&pages).Error; err != nil {
				return err
			}
			if len(pages) != len(unique) {
				return ErrWikiPageNotFound
			}
			if err := beforeWikiMCPMutation(tx, ctx); err != nil {
				return err
			}
			checkInputs := func() error {
				fresh, err := wikiDependencies(tx, kb, p)
				if err != nil {
					return err
				}
				if fresh.DependencySHA256 != p.DependencySHA256 || wikiDigest(fresh.Epochs) != wikiDigest(p.Epochs) {
					return ErrWikiMCPInputsChanged
				}
				return nil
			}
			if err := checkInputs(); err != nil {
				return err
			}
			ids := make([]string, 0, len(pages))
			for _, page := range pages {
				if page.Status == types.WikiPageStatusDraft {
					ids = append(ids, page.ID)
				}
			}
			if len(ids) == 0 {
				return nil
			}
			var seals []WikiMCPProvenance
			if err := tx.Where("tenant_id=? AND knowledge_base_id=? AND page_id IN ?", p.Tenant, kb, ids).
				Find(&seals).Error; err != nil {
				return err
			}
			byID := make(map[string]*WikiMCPProvenance, len(seals))
			for i := range seals {
				byID[seals[i].PageID] = &seals[i]
			}
			for _, page := range pages {
				if page.Status != types.WikiPageStatusDraft {
					continue
				}
				seal := byID[page.ID]
				if isWikiManualSeal(seal) {
					return errWikiPublicationFallback
				}
				if seal == nil || verifyWikiSeal(page, p, seal, nil, true) != nil {
					return ErrWikiMCPUnverified
				}
			}
			updated := time.Now()
			result := tx.Model(&types.WikiPage{}).Where("tenant_id=? AND knowledge_base_id=? AND id IN ? AND status=?",
				p.Tenant, kb, ids, types.WikiPageStatusDraft).
				UpdateColumns(map[string]any{"status": types.WikiPageStatusPublished, "updated_at": updated})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != int64(len(ids)) {
				return ErrWikiPageConflict
			}
			for _, page := range pages {
				if page.Status != types.WikiPageStatusDraft {
					continue
				}
				before := *page
				page.Status, page.UpdatedAt = types.WikiPageStatusPublished, updated
				byID[page.ID].PageSHA256 = wikiPageDigest(page)
				if err := retireWikiPublishedSnapshot(tx, page); err != nil {
					return err
				}
				if err := sealWikiRecoveryPage(ctx, tx, page); err != nil {
					return err
				}
				if err := advanceWikiRecoveryPostprocess(ctx, tx, &before, page); err != nil {
					return err
				}
			}
			if err := checkInputs(); err != nil {
				return err
			}
			epoch, err := readWikiMCPEpoch(tx, kb)
			if err != nil {
				return err
			}
			if epoch.Generation != p.WikiGeneration+int64(len(ids)) || epoch.Incarnation != p.WikiIncarnation {
				return ErrWikiMCPInputsChanged
			}
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "page_id"}},
				DoUpdates: clause.AssignmentColumns([]string{"page_sha256", "dependency_sha256", "source_versions"}),
			}).
				Create(&seals).Error; err != nil {
				return err
			}
			p.WikiGeneration, p.WikiIncarnation = epoch.Generation, epoch.Incarnation
			return nil
		})
	})
	if errors.Is(err, errWikiPublicationFallback) {
		return false, nil
	}
	return true, err
}
