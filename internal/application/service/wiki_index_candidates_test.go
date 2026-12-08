package service

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	fixture "github.com/Tencent/WeKnora/internal/testutil/documentaccess"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestWikiInputTraceIndexCandidates(t *testing.T) {
	testWikiIndexCandidates(t, prepareWikiSelectionFixture(t))
}

func TestWikiInputTracePostgresIndexCandidates(t *testing.T) {
	if os.Getenv("WIKI_HISTORY_POSTGRES_DSN") == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	t.Setenv("KNOWHUB_WIKI_DOCUMENT_SELECTION_KBS", "public-two")
	f := wikiPendingRegenerationFixture(t)
	f.PreparePublished(t)
	testWikiIndexCandidates(t, f)
}

func testWikiIndexCandidates(t *testing.T, f *fixture.Fixture) {
	t.Helper()
	db := types.EnableLegacyReadGuards(f.DB)
	addWikiSelectionDocument(t, db, "other-source", "web", "finalizing", "enabled")
	repo := repository.NewWikiPageRepository(db)
	work, _, err := repository.BeginWikiDocumentRefreshGeneration(context.Background(), repo, "public-two")
	require.NoError(t, err)
	create := func(ctx context.Context, slug, source string) *types.WikiPage {
		page := &types.WikiPage{
			ID: slug, TenantID: 1, KnowledgeBaseID: "public-two", Slug: slug, Title: slug,
			Content: "verified output " + slug, Status: "published", PageType: "concept", Version: 1,
			SourceRefs: types.StringArray{source},
		}
		require.NoError(t, repo.Create(ctx, page))
		return page
	}
	for i := range 205 {
		create(work, fmt.Sprintf("aaa/history-%03d", i), "public-two-doc")
	}
	narrow, _ := repository.StartWikiInputTrace(work, "public-two-doc")
	target := create(narrow, "zzz/readable-target", "public-two-doc")
	denied, _ := repository.StartWikiInputTrace(work, "other-source")
	create(denied, "aaa/denied-narrow", "other-source")
	tampered := create(narrow, "aaa/tampered", "public-two-doc")
	require.NoError(t, db.Exec(
		"UPDATE wiki_mcp_provenance SET source_versions='{}' WHERE page_id=?", tampered.ID).Error)
	store := repository.PersonalWikiStore{DB: db}
	pages, partial, err := store.VerifiedPages(context.Background(), 1, "public-two", []string{"public-two-doc"})
	require.NoError(t, err)
	require.True(t, partial, "historical proofs and the scan bound remain explicit")
	require.Len(t, pages, 1, "old broad proofs must not hide the only currently verified page")
	require.Equal(t, target.ID, pages[0].ID)
	require.NoError(t, store.RevalidatePages(context.Background(), 1, "public-two", []string{"public-two-doc"}, pages))
	require.NoError(t, db.Model(&types.Knowledge{}).Where("id=?", "public-two-doc").Update("title", "changed").Error)
	pages, partial, err = store.VerifiedPages(context.Background(), 1, "public-two", []string{"public-two-doc"})
	require.NoError(t, err)
	require.True(t, partial)
	require.Empty(t, pages, "candidate preference cannot bypass current source validation")
}
