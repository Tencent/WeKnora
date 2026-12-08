package service

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	fixture "github.com/Tencent/WeKnora/internal/testutil/documentaccess"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestWikiInputTraceRetainsActualTransitiveInputsWithoutWholeSelection(t *testing.T) {
	f := prepareWikiSelectionFixture(t)
	testWikiInputTraceClosure(t, f)
}

func TestWikiInputTracePostgresTransitiveClosure(t *testing.T) {
	if os.Getenv("WIKI_HISTORY_POSTGRES_DSN") == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	t.Setenv("KNOWHUB_WIKI_DOCUMENT_SELECTION_KBS", "public-two")
	f := wikiPendingRegenerationFixture(t)
	f.PreparePublished(t)
	testWikiInputTraceClosure(t, f)
}

func testWikiInputTraceClosure(t *testing.T, f *fixture.Fixture) {
	t.Helper()
	db := types.EnableLegacyReadGuards(f.DB)
	addWikiSelectionDocument(t, db, "independent", "web", "completed", "enabled")
	addWikiSelectionDocument(t, db, "unread", "web", "completed", "enabled")
	repo := repository.NewWikiPageRepository(db)
	ctx, selection, err := repository.BeginWikiDocumentRefreshGeneration(context.Background(), repo, "public-two")
	require.NoError(t, err)
	require.Len(t, selection.Eligible, 3)
	create := func(work context.Context, slug, source string) *types.WikiPage {
		p := &types.WikiPage{
			ID: slug, TenantID: 1, KnowledgeBaseID: "public-two", Slug: slug,
			Title: slug, Content: "verified output " + slug, PageType: "concept", Status: "published",
			Version: 1, SourceRefs: types.StringArray{source},
		}
		require.NoError(t, repo.Create(work, p))
		return p
	}
	proof := func(p *types.WikiPage) map[string]string {
		var seal repository.WikiMCPProvenance
		require.NoError(t, db.Where("page_id=?", p.ID).Take(&seal).Error)
		var sources map[string]string
		require.NoError(t, json.Unmarshal([]byte(seal.SourceVersions), &sources))
		return sources
	}
	a, inputA := repository.StartWikiInputTrace(ctx, "public-two-doc")
	first := create(a, "concept/first", "public-two-doc")
	require.Len(t, proof(first), 1)
	b, _ := repository.StartWikiInputTrace(ctx, "independent")
	second := create(b, "concept/second", "independent")
	require.Len(t, proof(second), 1)
	// The output still cites only A. Reading B's body makes B a real
	// transitive dependency and must be inherited independently of citations.
	body, _ := repository.StartWikiInputTrace(ctx, "public-two-doc")
	_, err = repo.GetBySlug(body, "public-two", second.Slug)
	require.NoError(t, err)
	transitive := create(body, "concept/transitive", "public-two-doc")
	require.Len(t, proof(transitive), 2)
	// Scan projections bypass model AfterFind hooks; titles/aliases must also
	// contribute their sealed input closure before they can reach a prompt.
	lite, _ := repository.StartWikiInputTrace(ctx, "public-two-doc")
	_, err = repo.ListBySlugs(lite, "public-two", []string{second.Slug})
	require.NoError(t, err)
	projected := create(lite, "concept/projected", "public-two-doc")
	require.Len(t, proof(projected), 2)
	// Cached values carry the input snapshot that produced the exact value;
	// a cache hit inherits those inputs, not the entire three-document KB.
	ingest := &wikiIngestService{wikiService: &wikiPageService{repo: repo}}
	batch := ingest.newWikiBatchContext("public-two", nil)
	cached, _ := repository.StartWikiInputTrace(ctx, "public-two-doc")
	require.Equal(t, second.Title, batch.SlugTitle(cached, second.Slug))
	cachedAgain, _ := repository.StartWikiInputTrace(ctx, "public-two-doc")
	require.Equal(t, second.Title, batch.SlugTitle(cachedAgain, second.Slug))
	require.Len(t, proof(create(cachedAgain, "concept/cached-title", "public-two-doc")), 2)
	identity, _ := repository.StartWikiInputTrace(ctx, "public-two-doc")
	identityPages, err := repo.ListBySlugs(identity, "public-two", []string{second.Slug})
	require.NoError(t, err)
	storeCachedIdentityPages(
		identity,
		batch,
		"concept",
		second.Title,
		[]*types.WikiPageLite{identityPages[second.Slug]},
	)
	identityAgain, _ := repository.StartWikiInputTrace(ctx, "public-two-doc")
	_, hit := loadCachedIdentityPages(identityAgain, batch, "concept", second.Title)
	require.True(t, hit)
	require.Len(t, proof(create(identityAgain, "concept/cached-identity", "public-two-doc")), 2)
	if db.Name() == "postgres" {
		summary := &types.WikiPage{
			ID: "summary-b", TenantID: 1, KnowledgeBaseID: "public-two",
			Slug: "summary/b", Title: "B summary", Content: "B verified synopsis", PageType: "summary",
			Status: "published", Version: 1, SourceRefs: types.StringArray{"independent"},
		}
		require.NoError(t, repo.Create(b, summary))
		synopsis, _ := repository.StartWikiInputTrace(ctx, "public-two-doc")
		require.Equal(t, summary.Content, batch.SummaryContentByKnowledgeID(synopsis, "independent"))
		synopsisAgain, _ := repository.StartWikiInputTrace(ctx, "public-two-doc")
		require.Equal(t, summary.Content, batch.SummaryContentByKnowledgeID(synopsisAgain, "independent"))
		require.Len(t, proof(create(synopsisAgain, "concept/cached-summary", "public-two-doc")), 2)
	}
	// Untraced cached input retains the full original selection. Missing
	// instrumentation cannot be mistaken for an empty dependency set.
	broad, _ := repository.StartWikiInputTrace(ctx, "public-two-doc")
	repository.BroadenWikiInputTrace(broad)
	require.Len(t, proof(create(broad, "concept/cache", "public-two-doc")), 3)
	missing := repository.MergeWikiInputTraces(ctx, inputA, nil)
	require.Len(t, proof(create(missing, "concept/legacy", "public-two-doc")), 3)
	// Backlinks do not introduce body input. An unrelated page linking to A
	// must not inflate A's previously exact seal back to the complete KB.
	backlinks := repo.(interface {
		UpdateBacklink(context.Context, string, string, string, bool) error
	})
	require.NoError(t, backlinks.UpdateBacklink(ctx, "public-two", first.Slug, second.Slug, true))
	require.Len(t, proof(first), 1)
	require.NoError(t, db.Model(&types.Knowledge{}).Where("id='independent'").Update("title", "changed").Error)
	fresh, _, err := repository.BeginWikiDocumentRefreshGeneration(context.Background(), repo, "public-two")
	require.NoError(t, err)
	_, err = repo.GetBySlug(fresh, "public-two", first.Slug)
	require.NoError(t, err, "an unrelated source update must not invalidate the single-source output")
	_, err = repo.GetBySlug(fresh, "public-two", transitive.Slug)
	require.ErrorIs(t, err, repository.ErrWikiPageNotFound, "actual transitive body input must invalidate the output")
	_, err = repo.GetBySlug(fresh, "public-two", projected.Slug)
	require.ErrorIs(t, err, repository.ErrWikiPageNotFound, "title-only input is a dependency too")
	// The same rules hold on the real MCP repository boundary.
	store := repository.PersonalWikiStore{DB: db}
	pages, _, err := store.VerifiedPages(context.Background(), 1, "public-two", []string{"public-two-doc"})
	require.NoError(t, err)
	require.Len(t, pages, 1)
	require.Equal(t, first.ID, pages[0].ID)
	require.NoError(
		t,
		db.Model(&types.Knowledge{}).Where("id='public-two-doc'").Update("enable_status", "disabled").Error,
	)
	require.Error(t, store.RevalidatePages(context.Background(), 1, "public-two", []string{"public-two-doc"}, pages),
		"a smaller dependency set never substitutes for live source authorization")
}
