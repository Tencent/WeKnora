package service

import (
	"fmt"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestPruneEmptyFolderRetentionProtectsManualUnknownAndArchived(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.WikiFolder{}, &types.WikiPage{}, &types.WikiPageRevision{}))
	ctx := t.Context()
	repo := repository.NewWikiPageRepository(db)
	svc := NewWikiPageService(repo, nil, nil, nil, nil, nil)
	manual, err := svc.CreateFolder(ctx, "kb", 1, "", "Manual")
	require.NoError(t, err)
	require.Equal(t, "manual", manual.Origin)
	require.True(t, manual.RetainEmpty)
	unknown := &types.WikiFolder{
		ID:              "unknown",
		TenantID:        1,
		KnowledgeBaseID: "kb",
		Name:            "Historical",
		Path:            "Historical",
		Depth:           1,
	}
	require.NoError(t, repo.CreateFolder(ctx, unknown))
	ai, _, err := svc.FindOrCreateFolderPath(ctx, "kb", 1, []string{"AI"})
	require.NoError(t, err)
	archived, _, err := svc.FindOrCreateFolderPath(ctx, "kb", 1, []string{"Archived"})
	require.NoError(t, err)
	_, err = svc.CreatePage(ctx, &types.WikiPage{
		ID: "archived-page", TenantID: 1, KnowledgeBaseID: "kb",
		Slug: "concept/archived", Title: "Archived", PageType: "concept", Status: "archived", FolderID: archived,
	})
	require.NoError(t, err)
	deleted, err := svc.PruneEmptyFolderChains(ctx, "kb", []string{manual.ID, unknown.ID, ai, archived})
	require.NoError(t, err)
	require.Equal(t, []string{ai}, deleted)
	for _, id := range []string{manual.ID, unknown.ID, archived} {
		_, err := repo.GetFolderByID(ctx, "kb", id)
		require.NoError(t, err)
	}
	deleted, err = svc.PruneEmptyFolderChains(ctx, "kb", []string{ai})
	require.NoError(t, err)
	require.Empty(t, deleted, "cleanup is idempotent")
}

func TestPruneEmptyFolderRetentionProtectsRenamedAI(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.WikiFolder{}, &types.WikiPage{}))
	repo := repository.NewWikiPageRepository(db)
	svc := NewWikiPageService(repo, nil, nil, nil, nil, nil)
	id, _, err := svc.FindOrCreateFolderPath(t.Context(), "kb", 1, []string{"AI"})
	require.NoError(t, err)
	renamed, err := svc.RenameOrMoveFolder(t.Context(), "kb", id, "Keep", "", false)
	require.NoError(t, err)
	require.True(t, renamed.RetainEmpty)
	deleted, err := svc.PruneEmptyFolderChains(t.Context(), "kb", []string{id})
	require.NoError(t, err)
	require.Empty(t, deleted)
}
