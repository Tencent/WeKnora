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

func TestWikiInputTraceDraftPublication(t *testing.T) {
	testWikiInputTraceDraftPublication(t, prepareWikiSelectionFixture(t))
}

func TestWikiInputTracePostgresDraftPublication(t *testing.T) {
	if os.Getenv("WIKI_HISTORY_POSTGRES_DSN") == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	t.Setenv("KNOWHUB_WIKI_DOCUMENT_SELECTION_KBS", "public-two")
	f := wikiPendingRegenerationFixture(t)
	f.PreparePublished(t)
	testWikiInputTraceDraftPublication(t, f)
}

func testWikiInputTraceDraftPublication(t *testing.T, f *fixture.Fixture) {
	t.Helper()
	db := types.EnableLegacyReadGuards(f.DB)
	addWikiSelectionDocument(t, db, "unrelated-input", "web", "finalizing", "enabled")
	repo := repository.NewWikiPageRepository(db)
	work, _, err := repository.BeginWikiDocumentRefreshGeneration(
		context.Background(), repo, "public-two", "public-two-doc")
	require.NoError(t, err)
	produce, _ := repository.StartWikiInputTrace(repository.WikiMapInputContext(work), "public-two-doc")
	page := &types.WikiPage{
		ID: "new-draft", TenantID: 1, KnowledgeBaseID: "public-two",
		Slug: "concept/new-draft", Title: "Generated", Content: "verified generated content",
		PageType: "concept", Status: "draft", Version: 1, SourceRefs: types.StringArray{"public-two-doc"},
	}
	require.NoError(t, repo.Create(produce, page))
	ingest := &wikiIngestService{wikiService: &wikiPageService{repo: repo}}
	require.NoError(t, ingest.publishDraftPages(work, "public-two", []string{page.Slug}))
	stored, err := repo.GetBySlug(work, "public-two", page.Slug)
	require.NoError(t, err)
	require.Equal(t, "published", stored.Status)
	var seal repository.WikiMCPProvenance
	require.NoError(t, db.Where("page_id=?", page.ID).Take(&seal).Error)
	var sources map[string]string
	require.NoError(t, json.Unmarshal([]byte(seal.SourceVersions), &sources))
	require.Len(t, sources, 1, "a status-only publication must preserve the exact generated input closure")
	store := repository.PersonalWikiStore{DB: db}
	readable, _, err := store.VerifiedPages(context.Background(), 1, "public-two", []string{"public-two-doc"})
	require.NoError(t, err)
	require.Len(t, readable, 1)
	require.Equal(t, page.Content, readable[0].Content)

	// Publication cannot use the old closure to certify changed signed fields.
	changed := &types.WikiPage{
		ID: "changed-draft", TenantID: 1, KnowledgeBaseID: "public-two",
		Slug: "concept/changed-draft", Title: "Changed", Content: "verified other draft",
		PageType: "concept", Status: "draft", Version: 1, SourceRefs: types.StringArray{"public-two-doc"},
	}
	require.NoError(t, repo.Create(produce, changed))
	current, err := repo.GetBySlug(work, "public-two", changed.Slug)
	require.NoError(t, err)
	current.Status = "published"
	current.Aliases = types.StringArray{"unverified alias"}
	require.Error(t, repo.UpdateMeta(work, current))
	unchanged, err := repo.GetBySlug(work, "public-two", changed.Slug)
	require.NoError(t, err)
	require.Equal(t, "draft", unchanged.Status)
	require.Empty(t, unchanged.Aliases)

	// Even an unrelated changed source must still fence an in-flight producer.
	require.NoError(t, db.Model(&types.Knowledge{}).Where("id=?", "unrelated-input").
		Update("title", "changed while publishing").Error)
	require.Error(t, ingest.publishDraftPages(work, "public-two", []string{changed.Slug}))
}
