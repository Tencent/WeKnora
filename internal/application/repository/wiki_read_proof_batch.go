package repository

import (
	"context"
	"encoding/json"

	"github.com/Tencent/WeKnora/internal/perftrace"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

// One transaction verifies the union once; each page still checks its exact seal
// and allowed closure. The output transaction builds another fresh proof. This
// is not an authorization cache and never crosses a transaction boundary.
func wikiBatchReadProof(
	db *gorm.DB,
	kb string,
	pages []*types.WikiPage,
	seals map[string]*WikiMCPProvenance,
) (*wikiGenerationProof, error) {
	defer perftrace.Measure(db.Statement.Context, perftrace.WikiSourceProof)()
	if !types.LocalSourceContentRead(db.Statement.Context) && !WikiDocumentSelectionForKB(kb) {
		return wikiReadDependencies(db, kb)
	}
	selected := map[string]bool{}
	for _, page := range pages {
		seal := seals[page.ID]
		if seal == nil {
			return nil, ErrWikiMCPUnverified
		}
		if isWikiManualSeal(seal) {
			continue
		}
		var versions map[string]string
		if json.Unmarshal([]byte(seal.SourceVersions), &versions) != nil {
			return nil, ErrWikiMCPUnverified
		}
		for id := range versions {
			selected[id] = true
		}
	}
	if len(selected) == 0 || len(selected) > 2048 {
		return nil, ErrWikiMCPUnverified
	}
	if types.LocalSourceContentRead(db.Statement.Context) {
		db = db.WithContext(context.WithValue(db.Statement.Context, wikiLocalPublishedReadKey{}, true))
	}
	return wikiReadSelectedDependencies(db, kb, selected)
}
