package repository

import (
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestMaterializeWikiFolderRollsBackWithFailedPage(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	failure := errors.New("page write failed")
	p := makeWikiPage("kb", "concept/new", "concept", "published")
	p.PlannedFolderPath = []string{"Networking", "DNS"}
	err := db.Transaction(func(tx *gorm.DB) error {
		require.NoError(t, materializeWikiPageFolder(tx, p))
		require.NoError(t, tx.Create(p).Error)
		return failure
	})
	require.ErrorIs(t, err, failure)
	var count int64
	require.NoError(t, db.Model(&types.WikiFolder{}).Count(&count).Error)
	require.Zero(t, count)
	require.NoError(t, db.Model(&types.WikiPage{}).Count(&count).Error)
	require.Zero(t, count)
}

func TestMaterializeWikiFolderPreservesManualAndReusesPath(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	require.NoError(t, db.Exec(`CREATE UNIQUE INDEX folder_siblings ON wiki_folders
 (knowledge_base_id,parent_id,name) WHERE deleted_at IS NULL`).Error)
	manual := &types.WikiFolder{
		ID: "manual", TenantID: 1, KnowledgeBaseID: "kb",
		Name: "Networking", Path: "Networking", Depth: 1, Origin: "manual", RetainEmpty: true,
	}
	require.NoError(t, db.Create(manual).Error)
	for _, slug := range []string{"concept/a", "concept/b"} {
		p := makeWikiPage("kb", slug, "concept", "published")
		p.PlannedFolderPath = []string{"Networking", "DNS"}
		require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
			if err := materializeWikiPageFolder(tx, p); err != nil {
				return err
			}
			return tx.Create(p).Error
		}))
		require.Equal(t, types.StringArray{"Networking", "DNS"}, p.CategoryPath)
		require.Equal(t, "concept/Networking/DNS/"+p.Title, p.WikiPath)
	}
	var folders []types.WikiFolder
	require.NoError(t, db.Order("depth").Find(&folders).Error)
	require.Len(t, folders, 2)
	require.Equal(t, "manual", folders[0].Origin)
	require.True(t, folders[0].RetainEmpty)
	require.Equal(t, "ai", folders[1].Origin)
	require.False(t, folders[1].RetainEmpty)
}

func TestMaterializeWikiFolderKeepsExistingPlacementAndRoot(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	p := makeWikiPage("kb", "concept/a", "concept", "published")
	p.FolderID = "existing-manual-placement"
	p.PlannedFolderPath = []string{"Do not create"}
	require.NoError(t, materializeWikiPageFolder(db, p))
	require.Equal(t, "existing-manual-placement", p.FolderID)
	p.FolderID = ""
	p.PlannedFolderPath = nil
	require.NoError(t, materializeWikiPageFolder(db, p))
	var count int64
	require.NoError(t, db.Model(&types.WikiFolder{}).Count(&count).Error)
	require.Zero(t, count)
}
