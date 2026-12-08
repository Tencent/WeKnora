package repository

import (
	"errors"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Called only inside the new-page transaction, after generation and before the
// page insert. A rejected page, failed insert or process exit rolls back every
// newly created directory. Reusing an existing directory never changes its
// provenance, retention intent, name or placement.
func materializeWikiPageFolder(tx *gorm.DB, page *types.WikiPage) error {
	path := types.CleanWikiCategoryPath(page.PlannedFolderPath)
	if page.FolderID != "" || len(path) == 0 {
		return nil
	}
	parent := ""
	var folder types.WikiFolder
	for depth, name := range path {
		folder = types.WikiFolder{}
		find := func() error {
			return tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("knowledge_base_id=? AND tenant_id=? AND parent_id=? AND name=?",
					page.KnowledgeBaseID, page.TenantID, parent, name).
				Take(&folder).
				Error
		}
		err := find()
		if errors.Is(err, gorm.ErrRecordNotFound) {
			now := time.Now()
			folder = types.WikiFolder{
				ID: uuid.NewString(), TenantID: page.TenantID,
				KnowledgeBaseID: page.KnowledgeBaseID, ParentID: parent, Name: name,
				Path: strings.Join(path[:depth+1], "/"), Depth: depth + 1,
				Origin: "ai", RetainEmpty: false, CreatedAt: now, UpdatedAt: now,
			}
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&folder).Error; err != nil {
				return err
			}
			// A concurrent batch can win the sibling unique constraint. Read
			// the authoritative row instead of using our proposed UUID.
			folder = types.WikiFolder{}
			if err := find(); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		parent = folder.ID
	}
	page.FolderID = folder.ID
	page.CategoryPath = types.StringArray(types.WikiFolderPathSegments(folder.Path))
	page.Depth = len(page.CategoryPath)
	display := strings.TrimSpace(page.Title)
	if display == "" {
		display = strings.TrimSpace(page.Slug)
	}
	parts := []string{strings.TrimSpace(page.PageType)}
	parts = append(parts, page.CategoryPath...)
	if display != "" {
		parts = append(parts, display)
	}
	page.WikiPath = strings.Join(parts, "/")
	return nil
}
