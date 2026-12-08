package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestWikiDocumentRefreshRetainsPageAcrossFailureRestartAndReplacement(t *testing.T) {
	for _, folder := range []string{"", "manual-folder"} {
		t.Run("folder="+folder, func(t *testing.T) {
			f := prepareWikiSelectionFixture(t)
			db := types.EnableLegacyReadGuards(f.DB)
			require.NoError(t, db.AutoMigrate(&types.WikiPageRevision{}))
			repo := repository.NewWikiPageRepository(db)
			path := types.StringArray{}
			if folder != "" {
				path = types.StringArray{"Manual"}
				require.NoError(t, db.Create(&types.WikiFolder{
					ID: folder, TenantID: 1,
					KnowledgeBaseID: "public-two", Name: "Manual", Path: "Manual", Depth: 1,
					Origin: "manual", RetainEmpty: true,
				}).Error)
			}
			old := &types.WikiPage{
				ID: "retained", TenantID: 1, KnowledgeBaseID: "public-two",
				Slug: "concept/retained", Title: "Before", Content: "UNVERIFIED_OLD_TEXT",
				PageType: "concept", Status: "published", Version: 3,
				SourceRefs: types.StringArray{"public-two-doc"}, FolderID: folder, CategoryPath: path,
				Depth: len(path), SortOrder: 7,
			}
			require.NoError(t, db.Create(old).Error)
			// Re-entering after cancellation/crash must preserve the same visible
			// page and durable work, without publishing old text to generation.
			for range 2 {
				work, selection, err := repository.BeginWikiDocumentRefreshGeneration(
					context.Background(),
					repo,
					"public-two",
				)
				require.NoError(t, err)
				require.Zero(t, selection.IsolatedPages)
				_, err = repo.GetBySlug(work, "public-two", old.Slug)
				require.ErrorIs(t, err, repository.ErrWikiPageNotFound)
				var retained types.WikiPage
				require.NoError(t, db.First(&retained, "id=?", old.ID).Error)
				require.False(t, retained.DeletedAt.Valid)
				require.Equal(t, old.Content, retained.Content)
			}
			work, _, err := repository.BeginWikiDocumentRefreshGeneration(context.Background(), repo, "public-two")
			require.NoError(t, err)
			candidate := &types.WikiPage{
				ID: "candidate", TenantID: 1, KnowledgeBaseID: "public-two",
				Slug: old.Slug, Title: "After", Content: "new verified output", PageType: "concept",
				Status: "published", SourceRefs: types.StringArray{"public-two-doc"},
				PlannedFolderPath: []string{"Unwanted", "New"},
			}
			pages := &wikiPageService{repo: repo}
			_, err = pages.CreatePage(work, candidate)
			require.NoError(t, err)
			require.Equal(t, old.ID, candidate.ID)
			require.Equal(t, old.Version+1, candidate.Version)
			require.Equal(t, folder, candidate.FolderID)
			require.Equal(t, path, candidate.CategoryPath)
			require.Equal(t, 7, candidate.SortOrder)
			var count int64
			require.NoError(t, db.Model(&types.WikiFolder{}).Where("name='Unwanted'").Count(&count).Error)
			require.Zero(t, count)
			var revision types.WikiPageRevision
			require.NoError(t, db.First(&revision, "page_id=? AND version=3", old.ID).Error)
			require.Equal(t, old.Content, revision.Content)
			_, err = repo.GetBySlug(work, "public-two", old.Slug)
			require.NoError(t, err, "only the committed verified output joins generation reads")
		})
	}
}

func TestWikiDocumentRefreshRejectsChangedSourcesAndConcurrentEdits(t *testing.T) {
	for _, mutation := range []string{"source", "human"} {
		t.Run(mutation, func(t *testing.T) {
			f := prepareWikiSelectionFixture(t)
			db := types.EnableLegacyReadGuards(f.DB)
			require.NoError(t, db.AutoMigrate(&types.WikiPageRevision{}))
			repo := repository.NewWikiPageRepository(db)
			old := &types.WikiPage{
				ID: "retained", TenantID: 1, KnowledgeBaseID: "public-two",
				Slug: "concept/retained", Content: "old", PageType: "concept", Status: "published",
				Version: 3, SourceRefs: types.StringArray{"public-two-doc"},
			}
			require.NoError(t, db.Create(old).Error)
			work, _, err := repository.BeginWikiDocumentRefreshGeneration(context.Background(), repo, "public-two")
			require.NoError(t, err)
			if mutation == "source" {
				require.NoError(
					t,
					db.Model(&types.Knowledge{}).Where("id='public-two-doc'").Update("title", "changed").Error,
				)
			} else {
				require.NoError(t, db.Model(old).Update("content", "human edit").Error)
			}
			candidate := *old
			candidate.ID, candidate.Content = "candidate", "must not publish"
			require.Error(t, repo.Create(work, &candidate))
			var count int64
			require.NoError(t, db.Model(&types.WikiPageRevision{}).Count(&count).Error)
			require.Zero(t, count)
			var retained types.WikiPage
			require.NoError(t, db.First(&retained, "id=?", old.ID).Error)
			require.False(t, retained.DeletedAt.Valid)
			require.NotEqual(t, "must not publish", retained.Content)
		})
	}
}
