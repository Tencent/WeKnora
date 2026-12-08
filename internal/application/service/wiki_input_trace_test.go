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

func TestWikiInputTracePendingSourcesDoNotPoisonOtherBatches(t *testing.T) {
	testWikiInputTracePendingSources(t, prepareWikiSelectionFixture(t))
}

func TestWikiInputTracePostgresPendingSources(t *testing.T) {
	if os.Getenv("WIKI_HISTORY_POSTGRES_DSN") == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	t.Setenv("KNOWHUB_WIKI_DOCUMENT_SELECTION_KBS", "public-two")
	f := wikiPendingRegenerationFixture(t)
	f.PreparePublished(t)
	testWikiInputTracePendingSources(t, f)
}

func testWikiInputTracePendingSources(t *testing.T, f *fixture.Fixture) {
	t.Helper()
	db := types.EnableLegacyReadGuards(f.DB)
	addWikiSelectionDocument(t, db, "completed-other", "web", "completed", "enabled")
	addWikiSelectionDocument(t, db, "pending-other", "web", "finalizing", "enabled")
	repo := repository.NewWikiPageRepository(db)
	legacy, _, err := repository.BeginWikiDocumentRefreshGeneration(context.Background(), repo, "public-two")
	require.NoError(t, err)
	create := func(ctx context.Context, slug string, source ...string) *types.WikiPage {
		page := &types.WikiPage{
			ID: slug, TenantID: 1, KnowledgeBaseID: "public-two", Slug: slug,
			Title: slug, Content: "verified content " + slug, PageType: "concept", Status: "published",
			Version: 1, SourceRefs: types.StringArray(source),
		}
		require.NoError(t, repo.Create(ctx, page))
		return page
	}
	broad := create(legacy, "concept/old-wide", "public-two-doc")
	shared := create(legacy, "concept/shared", "public-two-doc", "pending-other")
	completed, _ := repository.StartWikiInputTrace(legacy, "completed-other")
	other := create(completed, "concept/completed", "completed-other")
	pending, _ := repository.StartWikiInputTrace(legacy, "pending-other")
	waiting := create(pending, "concept/pending", "pending-other")
	var before int64
	require.NoError(t, db.Model(&types.TaskPendingOp{}).Count(&before).Error)
	work, selection, err := repository.BeginWikiDocumentRefreshGeneration(
		context.Background(), repo, "public-two", "public-two-doc")
	require.NoError(t, err)
	require.True(t, selection.Eligible["pending-other"], "source authority is retained")
	sharedPage, err := repo.GetBySlug(work, "public-two", shared.Slug)
	require.NoError(t, err, "shared content keeps its complete proof and all contributors")
	require.Equal(t, shared.Content, sharedPage.Content)
	mapContext := repository.WikiMapInputContext(work)
	_, err = repo.GetBySlug(mapContext, "public-two", shared.Slug)
	require.ErrorIs(t, err, repository.ErrWikiPageNotFound,
		"broad shared metadata must not contaminate document-wide extraction")
	mapContext = types.WithWikiVerifiedPageSubset(mapContext, "public-two", []string{shared.ID, other.ID})
	_, err = repo.GetBySlug(mapContext, "public-two", shared.Slug)
	require.ErrorIs(t, err, repository.ErrWikiPageNotFound, "a subset cannot widen its existing read grant")
	mapPages, err := repo.ListBySlugs(mapContext, "public-two", []string{shared.Slug, other.Slug})
	require.NoError(t, err)
	require.NotContains(t, mapPages, shared.Slug)
	require.Contains(t, mapPages, other.Slug, "completed transitive metadata remains available")
	_, err = types.CheckWikiVerifiedRead(db.WithContext(work), "pending-other", "public-two", nil)
	require.NoError(t, err, "co-source collection retains the original source authority")
	_, err = repo.GetBySlug(work, "public-two", broad.Slug)
	require.ErrorIs(t, err, repository.ErrWikiPageNotFound)
	_, err = repo.GetBySlug(work, "public-two", waiting.Slug)
	require.ErrorIs(t, err, repository.ErrWikiPageNotFound)
	lite, err := repo.ListBySlugs(work, "public-two", []string{broad.Slug, waiting.Slug, other.Slug})
	require.NoError(t, err)
	require.NotContains(t, lite, broad.Slug)
	require.NotContains(t, lite, waiting.Slug)
	require.Contains(t, lite, other.Slug)
	stored, err := repo.GetByID(context.Background(), broad.ID)
	require.NoError(t, err)
	require.Equal(t, broad.Content, stored.Content, "old browser content must survive input isolation")
	var after int64
	require.NoError(t, db.Model(&types.TaskPendingOp{}).Count(&after).Error)
	require.Equal(t, before, after, "input isolation must not enqueue unrelated regeneration")
	current, _ := repository.StartWikiInputTrace(repository.WikiMapInputContext(work), "public-two-doc")
	if db.Name() == "postgres" {
		slugs, err := repo.ListSlugsBySourceRef(current, "public-two", "public-two-doc")
		require.NoError(t, err)
		require.NotContains(t, slugs, shared.Slug, "previous-slug prompt input must use the narrower map scope")
	}
	first := create(current, "concept/new-current", "public-two-doc")
	var seal repository.WikiMCPProvenance
	require.NoError(t, db.Where("page_id=?", first.ID).Take(&seal).Error)
	var sources map[string]string
	require.NoError(t, json.Unmarshal([]byte(seal.SourceVersions), &sources))
	require.Len(t, sources, 1)
	transitive, _ := repository.StartWikiInputTrace(work, "public-two-doc")
	_, err = repo.GetBySlug(transitive, "public-two", other.Slug)
	require.NoError(t, err)
	combined := create(transitive, "concept/current-with-completed", "public-two-doc")
	seal = repository.WikiMCPProvenance{}
	require.NoError(t, db.Where("page_id=?", combined.ID).Take(&seal).Error)
	require.NoError(t, json.Unmarshal([]byte(seal.SourceVersions), &sources))
	require.Len(t, sources, 2, "actual completed transitive input must remain a dependency")
	sharedInput, _ := repository.StartWikiInputTrace(work, "public-two-doc")
	_, err = repo.GetBySlug(sharedInput, "public-two", shared.Slug)
	require.NoError(t, err)
	sharedOutput := create(sharedInput, "concept/shared-reduce", "public-two-doc")
	seal = repository.WikiMCPProvenance{}
	require.NoError(t, db.Where("page_id=?", sharedOutput.ID).Take(&seal).Error)
	require.NoError(t, json.Unmarshal([]byte(seal.SourceVersions), &sources))
	require.Len(t, sources, 3, "Reduce retains the complete actual shared-page input closure")
	activePending, _, err := repository.BeginWikiDocumentRefreshGeneration(
		context.Background(), repo, "public-two", "pending-other")
	require.NoError(t, err)
	_, err = repo.GetBySlug(activePending, "public-two", waiting.Slug)
	require.NoError(t, err, "the batch may read its own verified finalizing source")
	require.NoError(t, db.Model(&types.Knowledge{}).Where("id='pending-other'").Update("title", "changed").Error)
	_, err = repo.GetBySlug(work, "public-two", first.Slug)
	require.Error(t, err, "the complete in-flight authority fence still detects unrelated source changes")
	store := repository.PersonalWikiStore{DB: db}
	pages, _, err := store.VerifiedPages(context.Background(), 1, "public-two", []string{"public-two-doc"})
	require.NoError(t, err)
	require.Len(t, pages, 1)
	require.Equal(t, first.ID, pages[0].ID)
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
