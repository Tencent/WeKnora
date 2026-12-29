package repository

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Use the same source, owner and queue fences as the final plan, including
// when loading a previous worker's output. No lock spans an LLM call.
func (r *taskPendingOpsRepository) withWikiMapClaim(
	ctx context.Context, claim types.WikiProgressClaim, work func(*gorm.DB) error,
) error {
	if claim.Op != wikiProgressIngestOp {
		return types.ErrWikiProgressClaimLost
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := lockWikiProgressClaims(tx, []types.WikiProgressClaim{claim}, true); err != nil {
			return err
		}
		if _, err := wikiSourceAttemptSnapshot(tx, claim, false); err != nil {
			return err
		}
		return work(tx)
	})
}

func (r *taskPendingOpsRepository) LoadWikiMapSteps(
	ctx context.Context, claim types.WikiProgressClaim,
) ([]types.WikiIngestMapStep, error) {
	var steps []types.WikiIngestMapStep
	err := r.withWikiMapClaim(ctx, claim, func(tx *gorm.DB) error {
		return tx.Where("pending_op_id = ? AND source_attempt = ?", claim.PendingOpID, claim.SourceAttempt).
			Find(&steps).Error
	})
	if err != nil {
		return nil, err
	}
	return steps, nil
}

func (r *taskPendingOpsRepository) SaveWikiMapStep(
	ctx context.Context, claim types.WikiProgressClaim, hash string, payload []byte,
) error {
	if digest, err := hex.DecodeString(hash); err != nil || len(digest) != sha256.Size || len(payload) == 0 {
		return errors.New("invalid wiki map checkpoint")
	}
	return r.withWikiMapClaim(ctx, claim, func(tx *gorm.DB) error {
		step := types.WikiIngestMapStep{
			PendingOpID: claim.PendingOpID, SourceAttempt: claim.SourceAttempt,
			RequestHash: hash, Payload: payload,
		}
		return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&step).Error
	})
}
