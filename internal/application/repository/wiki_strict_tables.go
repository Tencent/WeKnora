package repository

import (
	"context"
	"errors"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/wiki/tableguard"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// The canonical page is locked by the existing dependency transaction.
// A share lock keeps the KB policy fixed through the same commit.
func checkStrictWikiTables(ctx context.Context, tx *gorm.DB, previous, next *types.WikiPage) error {
	if previous.Content == next.Content {
		return nil
	}
	var kb types.KnowledgeBase
	err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Select("wiki_config").
		Where("id=? AND tenant_id=?", previous.KnowledgeBaseID, previous.TenantID).Take(&kb).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	} // Legacy orphan handling remains under the original access/proof guards.
	if err != nil {
		return err
	}
	if kb.WikiConfig == nil || kb.WikiConfig.TableProtection == "" ||
		kb.WikiConfig.TableProtection == "row_identity" {
		return nil
	}
	if kb.WikiConfig.TableProtection != "strict_cells" {
		return strictWikiTableRejection(previous, next, tableguard.ErrUnsupported)
	}
	source := types.WikiEditSourceFromContext(ctx)
	if source == types.WikiEditSourceUser || source == types.WikiEditSourceRevert {
		return nil
	}
	if types.WikiExactTableEditMatches(
		ctx,
		previous.KnowledgeBaseID,
		previous.Slug,
		previous.Version,
		previous.Content,
		next.Content,
	) {
		return nil
	}
	return strictWikiTableRejection(previous, next, tableguard.Check(previous.Content, next.Content))
}
