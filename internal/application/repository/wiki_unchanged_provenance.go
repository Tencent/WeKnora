package repository

import (
	"errors"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// readUnchangedWikiSeal retains evidence, not authority: a derived-only write
// need not have a generation context. Every subsequent reader must still check
// the original complete closure against current authorization and versions.
func readUnchangedWikiSeal(db *gorm.DB, page *types.WikiPage) (*WikiMCPProvenance, error) {
	// Legacy Lite stores can have Wiki pages without the Personal proof schema.
	// They have no evidence to retain. PostgreSQL/schema probe failures still
	// propagate through the actual proof query rather than becoming a fallback.
	if db.Name() == "sqlite" && !db.Migrator().HasTable(&WikiMCPProvenance{}) {
		return nil, nil
	}
	var seal WikiMCPProvenance
	err := db.Where("page_id=? AND tenant_id=? AND knowledge_base_id=?", page.ID, page.TenantID,
		page.KnowledgeBaseID).Take(&seal).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if isWikiManualSeal(&seal) || verifyWikiSeal(page, nil, &seal, nil, false) != nil {
		return nil, nil
	}
	return &seal, nil
}

func retainUnchangedWikiSeal(db *gorm.DB, page *types.WikiPage, seal *WikiMCPProvenance) error {
	if seal == nil || seal.PageSHA256 != wikiPageDigest(page) {
		return nil
	}
	// Restore exactly the pre-write row. Never derive a new digest, narrow its
	// sources, refresh a source version, or certify previously unsigned bytes.
	return db.Clauses(clause.OnConflict{UpdateAll: true}).Create(seal).Error
}
