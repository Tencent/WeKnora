package repository

import (
	"context"
	"errors"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// withWikiDependencies uses a short row lock only around compare + commit.
// LLM calls and remote requests occur before this transaction. PostgreSQL
// serializes even writers that UPDATE the row without using this helper.
func withWikiDependencies(db *gorm.DB, page *types.WikiPage, mutatesBody bool, write func(*gorm.DB) error) error {
	if page.ReadETag == "" {
		return ErrWikiPageConflict
	}
	originalETag, originalVersion := page.ReadETag, page.Version
	err := db.Transaction(func(tx *gorm.DB) error {
		if tx.Name() == "sqlite" {
			// Acquire the SQLite writer reservation before reading dependencies.
			// A zero-row UPDATE reserves the writer without firing page mutation
			// triggers: acquiring a lock must not invalidate provenance or epochs.
			if err := tx.Exec("UPDATE wiki_pages SET version = version WHERE id = ? AND 1 = 0", page.ID).Error; err != nil {
				return err
			}
		}
		var current types.WikiPage
		if err := tx.Clauses(
			clause.Locking{
				Strength: "UPDATE",
			},
		).
			Where(
				"id = ?",
				page.ID,
			).
			First(
				&current,
			).
			Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrWikiPageNotFound
			}
			return err
		}
		if current.ReadETag != page.ReadETag {
			_, proved := WikiMCPGenerationTenant(db.Statement.Context)
			if !proved || page.ReadBodyETag == "" || page.ReadBodyETag != current.BodyDependencyETag() {
				return ErrWikiPageConflict
			}
			// Merge only incoming links and retain every content dependency.
			page.InLinks = append(types.StringArray(nil), current.InLinks...)
		}
		if mutatesBody {
			if err := checkStrictWikiTables(db.Statement.Context, tx, &current, page); err != nil {
				return err
			}
		}
		if err := write(tx); err != nil {
			return err
		}
		// Reload canonical database values (not a digest of a partially-selected
		// projection). The next mutation of this object is a new guarded write.
		var saved types.WikiPage
		if err := tx.Where("id = ?", page.ID).First(&saved).Error; err != nil {
			return err
		}
		page.ReadETag = saved.ReadETag
		page.ReadBodyETag = saved.ReadBodyETag
		return nil
	})
	if err != nil {
		page.ReadETag, page.Version = originalETag, originalVersion
	}
	return err
}

// Kept separate so tests can exercise real lock ordering without model mocks.
func (r *wikiPageRepository) guardedWikiWrite(
	ctx context.Context,
	page *types.WikiPage,
	mutatesBody bool,
	write func(*gorm.DB) error,
) (writeErr error) {
	defer func() {
		if writeErr != nil {
			noteWikiRecoveryPersistenceFailure(ctx, r.db, writeErr)
			writeErr = attachStrictWikiReviewReference(ctx, writeErr)
		}
	}()
	return withWikiMCPProofWrite(ctx, func() error {
		return withWikiDependencies(r.db.WithContext(ctx), page, mutatesBody, func(tx *gorm.DB) error {
			var manualBefore types.WikiPage
			if err := tx.Where("id=?", page.ID).Take(&manualBefore).Error; err != nil {
				return err
			}
			manualSeal, err := readWikiManualSeal(tx, &manualBefore)
			if err != nil {
				return err
			}
			var unchangedSeal *WikiMCPProvenance
			_, producing := ctx.Value(wikiGenerationProofKey{}).(*wikiGenerationProof)
			if !mutatesBody && !producing {
				unchangedSeal, err = readUnchangedWikiSeal(tx, &manualBefore)
				if err != nil {
					return err
				}
			}
			var publicationSeal *WikiMCPProvenance
			if !mutatesBody && manualBefore.Status == types.WikiPageStatusDraft &&
				page.Status == types.WikiPageStatusPublished {
				if proof, ok := ctx.Value(wikiGenerationProofKey{}).(*wikiGenerationProof); ok {
					var seal WikiMCPProvenance
					if err := tx.Where("page_id=?", page.ID).Take(&seal).Error; err != nil {
						return err
					}
					if err := verifyWikiSeal(&manualBefore, proof, &seal, nil, true); err != nil {
						return err
					}
					publicationSeal = &seal
				}
			}
			var recoveryBefore *types.WikiPage
			if wikiRecoveryPostprocessActive(ctx) {
				recoveryBefore = &types.WikiPage{}
				if err := tx.Where("id=?", page.ID).Take(recoveryBefore).Error; err != nil {
					return err
				}
			}
			if err := beforeWikiMCPMutation(tx, ctx); err != nil {
				return err
			}
			if err := write(tx); err != nil {
				return err
			}
			if err := retireWikiPublishedSnapshot(tx, page); err != nil {
				return err
			}
			var saved types.WikiPage
			if preservingGeneration(ctx) != nil {
				// The row has just changed inside this fenced transaction. Read
				// it only for sealing; its previous seal cannot validate new bytes.
				err = readPreservingOutput(tx, page.ID, &saved)
			} else {
				err = tx.Where("id=?", page.ID).First(&saved).Error
			}
			if err != nil {
				return err
			}
			if err := sealWikiMCPMutation(tx, ctx, &saved); err != nil {
				return err
			}
			if err := retainUnchangedWikiSeal(tx, &saved, unchangedSeal); err != nil {
				return err
			}
			if publicationSeal != nil {
				// Publishing verified bytes does not introduce model input. Keep
				// their exact complete closure rather than the batch-wide fence.
				// The ordinary mutation above still checks all source authority
				// and epochs. Any other signed field change keeps its new seal.
				published := manualBefore
				published.Status = saved.Status
				if wikiPageDigest(&published) == wikiPageDigest(&saved) {
					publicationSeal.PageSHA256 = wikiPageDigest(&saved)
					if err := tx.Model(&WikiMCPProvenance{}).Where("page_id=?", saved.ID).
						Updates(map[string]any{
							"page_sha256":       publicationSeal.PageSHA256,
							"dependency_sha256": publicationSeal.DependencySHA256,
							"source_versions":   publicationSeal.SourceVersions,
						}).Error; err != nil {
						return err
					}
				}
			}
			if err := sealWikiManualMutation(ctx, tx, &manualBefore, &saved, manualSeal); err != nil {
				return err
			}
			if err := sealWikiRecoveryPage(ctx, tx, &saved); err != nil {
				return err
			}
			return advanceWikiRecoveryPostprocess(ctx, tx, recoveryBefore, &saved)
		})
	})
}
