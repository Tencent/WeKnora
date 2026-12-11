package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type wikiPublicationQueryCounter struct {
	logger.Interface
	queries atomic.Int64
}

func (l *wikiPublicationQueryCounter) Trace(context.Context, time.Time, func() (string, int64), error) {
	l.queries.Add(1)
}

func TestWikiInputTracePostgresBatchDraftPublication(t *testing.T) {
	if os.Getenv("WIKI_HISTORY_POSTGRES_DSN") == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	t.Setenv("KNOWHUB_WIKI_DOCUMENT_SELECTION_KBS", "public-two")
	f := wikiPendingRegenerationFixture(t)
	f.PreparePublished(t)
	addWikiSelectionDocument(t, f.DB, "publication-co-source", "web", "completed", "enabled")
	counter := &wikiPublicationQueryCounter{Interface: logger.Discard}
	db := types.EnableLegacyReadGuards(f.DB.Session(&gorm.Session{Logger: counter}))
	repo := repository.NewWikiPageRepository(db)
	work, _, err := repository.BeginWikiDocumentRefreshGeneration(
		context.Background(), repo, "public-two", "public-two-doc")
	require.NoError(t, err)
	coTrace, _ := repository.StartWikiInputTrace(work, "publication-co-source")
	coPage := &types.WikiPage{
		ID: "publication-co-page", TenantID: 1, KnowledgeBaseID: "public-two",
		Slug: "concept/publication-co", Title: "Verified co-source", Content: "Actual co-source contribution",
		Status: "published", PageType: "concept", Version: 1, SourceRefs: types.StringArray{"publication-co-source"},
	}
	require.NoError(t, repo.Create(coTrace, coPage))
	// A model input snapshot cannot read output created after it began.
	// Start a fresh generation which can legitimately consume this co-source.
	work, _, err = repository.BeginWikiDocumentRefreshGeneration(
		context.Background(), repo, "public-two", "public-two-doc")
	require.NoError(t, err)
	produce, _ := repository.StartWikiInputTrace(repository.WikiMapInputContext(work), "public-two-doc")
	_, err = repo.GetBySlug(produce, "public-two", coPage.Slug)
	require.NoError(t, err)
	groups := make([][]string, 3)
	for group := range groups {
		for i := 0; i < 9; i++ {
			id := fmt.Sprintf("publish-%d-%d", group, i)
			page := &types.WikiPage{
				ID: id, TenantID: 1, KnowledgeBaseID: "public-two",
				Slug: "concept/" + id, Title: "Verified draft", Content: "Actual source-derived output",
				Status: "draft", PageType: "concept", Version: 1, SourceRefs: types.StringArray{"public-two-doc"},
			}
			require.NoError(t, repo.Create(produce, page))
			groups[group] = append(groups[group], page.Slug)
		}
	}
	var before repository.WikiMCPProvenance
	require.NoError(t, db.Where("page_id=?", "publish-0-0").Take(&before).Error)
	ingest := &wikiIngestService{wikiService: &wikiPageService{repo: repo}}
	counter.queries.Store(0)
	require.NoError(t, ingest.publishDraftPages(work, "public-two", groups[0]))
	batchQueries := counter.queries.Load()
	counter.queries.Store(0)
	for _, slug := range groups[1] {
		page, err := ingest.wikiService.GetPageBySlug(work, "public-two", slug)
		require.NoError(t, err)
		page.Status = types.WikiPageStatusPublished
		require.NoError(t, ingest.wikiService.UpdatePageMeta(work, page))
	}
	ordinaryQueries := counter.queries.Load()
	t.Logf("nine status publications: batch SQL=%d ordinary SQL=%d", batchQueries, ordinaryQueries)
	require.Less(t, batchQueries*2, ordinaryQueries, "reduce repeated source proofs without extending the time budget")
	var after repository.WikiMCPProvenance
	require.NoError(t, db.Where("page_id=?", "publish-0-0").Take(&after).Error)
	require.Equal(t, before.SourceVersions, after.SourceVersions)
	require.Equal(t, before.DependencySHA256, after.DependencySHA256)
	var inputs map[string]string
	require.NoError(t, json.Unmarshal([]byte(after.SourceVersions), &inputs))
	require.Len(t, inputs, 2, "status publication must retain the actual transitive co-source")
	require.NotEmpty(t, inputs["publication-co-source"])
	page, err := repo.GetBySlug(work, "public-two", groups[0][0])
	require.NoError(t, err)
	require.Equal(t, "published", page.Status)
	require.Equal(t, 1, page.Version)
	require.Equal(t, types.StringArray{"public-two-doc"}, page.SourceRefs)
	store := repository.PersonalWikiStore{DB: db}
	readable, _, err := store.VerifiedPages(context.Background(), 1, "public-two", []string{"public-two-doc"})
	require.NoError(t, err)
	for _, allowed := range readable {
		require.NotEqual(t, page.ID, allowed.ID, "direct citations cannot replace the full authorization closure")
	}
	readable, _, err = store.VerifiedPages(context.Background(), 1, "public-two",
		[]string{"public-two-doc", "publication-co-source"})
	require.NoError(t, err)
	ids := make([]string, 0, len(readable))
	for _, allowed := range readable {
		ids = append(ids, allowed.ID)
	}
	require.Contains(t, ids, page.ID)
	// One missing seal rolls back the entire publication. It cannot be
	// regenerated from the body or inferred from the other eight pages.
	require.NoError(t, db.Where("page_id=?", "publish-2-8").Delete(&repository.WikiMCPProvenance{}).Error)
	require.Error(t, ingest.publishDraftPages(work, "public-two", groups[2]))
	var published int64
	require.NoError(t, db.Raw("SELECT count(*) FROM wiki_pages WHERE id LIKE 'publish-2-%' AND status='published'").
		Scan(&published).Error)
	require.Zero(t, published)
}
