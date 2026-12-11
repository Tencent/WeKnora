package service

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/config"
	fixture "github.com/Tencent/WeKnora/internal/testutil/documentaccess"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func wikiPublishedSourceRefreshFixture(t *testing.T, other bool) (*gorm.DB, *wikiIngestService, *types.WikiPage) {
	t.Helper()
	t.Setenv("KNOWHUB_WIKI_DOCUMENT_SELECTION", "false")
	t.Setenv("KNOWHUB_WIKI_DOCUMENT_SELECTION_KBS", "")
	var f *fixture.Fixture
	if os.Getenv("WIKI_SELECTION_NATIVE_TEST") == "true" {
		f = prepareWikiSelectionFixture(t)
	} else {
		f = fixture.New(t)
		f.PreparePublished(t)
	}
	t.Setenv("KNOWHUB_WIKI_DOCUMENT_SELECTION_KBS", "")
	require.False(t, repository.WikiDocumentSelectionForKB("public-two"))
	if other {
		addWikiSelectionDocument(t, f.DB, "other-current", "web", "completed", "enabled")
		f.Approve(t, "knowledge", "other-current", "inherit", "ordinary")
	}
	db := types.EnableLegacyReadGuards(f.DB)
	require.NoError(t, db.AutoMigrate(&types.WikiPageRevision{}))
	repo := repository.NewWikiPageRepository(db)
	initial, err := repository.BeginWikiMCPGeneration(context.Background(), repo, "public-two")
	require.NoError(t, err)
	old := &types.WikiPage{
		ID: "published-history", TenantID: 1, KnowledgeBaseID: "public-two",
		Slug: "concept/current", Title: "Before", Content: "OLD_TEXT_MUST_NOT_ENTER_NEW_PROMPTS",
		PageType: "concept", Status: "published", Version: 1,
		SourceRefs: types.StringArray{"public-two-doc"},
	}
	if other {
		old.SourceRefs = append(old.SourceRefs, "other-current")
	}
	require.NoError(t, repo.Create(initial, old))
	require.NoError(t, db.Model(&types.Knowledge{}).
		Where("id=?", "public-two-doc").Update("title", "New published source version").Error)
	_, err = repository.BeginWikiMCPGeneration(context.Background(), repo, "public-two")
	require.Error(t, err, "ordinary generation and retrieval must still reject the stale proof")
	svc := &wikiIngestService{
		wikiService: &wikiPageService{repo: repo},
		knowledgeSvc: &knowledgeService{config: &config.Config{
			PersonalMCP: &config.PersonalMCPConfig{Enabled: true},
		}},
	}
	return db, svc, old
}

func TestWikiPublishedSourceRefreshDefaultPreservesHistoryAndReadFence(t *testing.T) {
	db, svc, old := wikiPublishedSourceRefreshFixture(t, false)
	repo := svc.wikiService.(*wikiPageService).repo
	work, err := svc.personalWikiProofContext(context.Background(), "public-two", "public-two-doc")
	require.NoError(t, err, "a proved update must not require the old page to already use the new version")
	_, err = repo.GetBySlug(work, "public-two", old.Slug)
	require.ErrorIs(t, err, repository.ErrWikiPageNotFound, "stale text is not a model input")
	var retained types.WikiPage
	require.NoError(t, db.First(&retained, "id=?", old.ID).Error)
	require.Equal(t, old.Content, retained.Content)
	require.False(t, retained.DeletedAt.Valid)
	candidate := &types.WikiPage{
		ID: "candidate", TenantID: 1, KnowledgeBaseID: "public-two", Slug: old.Slug,
		Title: "After", Content: "new output from current verified sources", PageType: "concept",
		Status: "published", SourceRefs: types.StringArray{"public-two-doc"},
	}
	_, err = svc.wikiService.CreatePage(work, candidate)
	require.NoError(t, err)
	require.Equal(t, old.ID, candidate.ID)
	require.Equal(t, old.Version+1, candidate.Version)
	var revision types.WikiPageRevision
	require.NoError(t, db.First(&revision, "page_id=? AND version=?", old.ID, old.Version).Error)
	require.Equal(t, old.Content, revision.Content)
	_, err = repository.BeginWikiMCPGeneration(context.Background(), repo, "public-two")
	require.NoError(t, err, "replacement must carry an independently verifiable current seal")
}

func TestWikiPublishedSourceRefreshRejectsUnknownOrUnaffectedScope(t *testing.T) {
	cases := []string{
		"no-batch", "unknown-source", "other-current", "tampered-page", "missing-seal", "disabled-source",
	}
	for _, name := range cases {
		t.Run(name, func(t *testing.T) {
			db, svc, old := wikiPublishedSourceRefreshFixture(t, name == "other-current")
			inputs := []string{"public-two-doc"}
			switch name {
			case "no-batch":
				inputs = nil
			case "unknown-source":
				inputs = []string{"outside-this-kb"}
			case "other-current":
				inputs = []string{"other-current"}
			case "tampered-page":
				require.NoError(t, db.Exec("UPDATE wiki_pages SET content=? WHERE id=?", "tampered", old.ID).Error)
			case "missing-seal":
				require.NoError(t, db.Exec("DELETE FROM wiki_mcp_provenance WHERE page_id=?", old.ID).Error)
			case "disabled-source":
				require.NoError(t, db.Model(&types.Knowledge{}).
					Where("id=?", "public-two-doc").Update("enable_status", "disabled").Error)
			}
			_, err := svc.personalWikiProofContext(context.Background(), "public-two", inputs...)
			require.Error(t, err, "ordinary refresh cannot authorize unrelated or unverified historical input")
			var stored types.WikiPage
			require.NoError(t, db.First(&stored, "id=?", old.ID).Error)
			require.False(t, stored.DeletedAt.Valid)
			require.Equal(t, old.Version, stored.Version)
			var revisions int64
			require.NoError(t, db.Model(&types.WikiPageRevision{}).Count(&revisions).Error)
			require.Zero(t, revisions)
		})
	}
}

func TestWikiPublishedSourceRefreshRetainsConcurrentSourceAndHumanFences(t *testing.T) {
	for _, name := range []string{"source", "human"} {
		t.Run(name, func(t *testing.T) {
			db, svc, old := wikiPublishedSourceRefreshFixture(t, false)
			work, err := svc.personalWikiProofContext(context.Background(), "public-two", "public-two-doc")
			require.NoError(t, err)
			expected := old.Content
			if name == "source" {
				require.NoError(t, db.Model(&types.Knowledge{}).
					Where("id=?", "public-two-doc").Update("title", "changed again").Error)
			} else {
				expected = "concurrent human content"
				require.NoError(t, db.Exec("UPDATE wiki_pages SET content=? WHERE id=?", expected, old.ID).Error)
			}
			candidate := *old
			candidate.ID, candidate.Content = "candidate", "must not overwrite a concurrent change"
			_, err = svc.wikiService.CreatePage(work, &candidate)
			require.Error(t, err)
			var stored types.WikiPage
			require.NoError(t, db.First(&stored, "id=?", old.ID).Error)
			require.Equal(t, expected, stored.Content)
			require.Equal(t, old.Version, stored.Version)
			var revisions int64
			require.NoError(t, db.Model(&types.WikiPageRevision{}).Count(&revisions).Error)
			require.Zero(t, revisions)
		})
	}
}

func wikiPublishedFinalizeFixture(
	t *testing.T, unrelated bool,
) (*gorm.DB, *wikiIngestService, *types.WikiPage, *types.WikiPage) {
	t.Helper()
	db, svc, old := wikiPublishedSourceRefreshFixture(t, unrelated)
	work, err := svc.personalWikiProofContext(context.Background(), "public-two", "public-two-doc")
	require.NoError(t, err)
	source := "public-two-doc"
	if unrelated {
		source = "other-current"
	}
	trace, _ := repository.StartWikiInputTrace(work, source)
	current := &types.WikiPage{
		ID: "current-producer", TenantID: 1, KnowledgeBaseID: "public-two",
		Slug: "concept/current-producer", Title: "Current producer", Content: "Verified current source contribution",
		Status: types.WikiPageStatusPublished, PageType: "concept", Version: 1,
		SourceRefs: types.StringArray{source},
	}
	repo := svc.wikiService.(*wikiPageService).repo
	require.NoError(t, repo.Create(trace, current))
	return db, svc, old, current
}

func TestWikiPublishedSourceRefreshFinalizeUsesCurrentProducerProof(t *testing.T) {
	db, svc, old, current := wikiPublishedFinalizeFixture(t, false)
	_, err := svc.personalWikiProofContext(context.Background(), "public-two")
	require.Error(t, err, "a queued slug alone must not weaken normal generation or reads")
	work, err := svc.personalWikiFinalizeProofContext(context.Background(), "public-two", []string{current.Slug})
	require.NoError(t, err)
	_, err = svc.wikiService.GetPageBySlug(work, "public-two", old.Slug)
	require.Error(t, err, "the stale index body is excluded from finalize model inputs")
	candidate := *old
	candidate.ID, candidate.Content = "new-finalize-candidate", "Verified replacement index"
	page, err := svc.wikiService.CreatePage(work, &candidate)
	require.NoError(t, err)
	require.Equal(t, old.ID, page.ID)
	var stored types.WikiPage
	require.NoError(t, db.First(&stored, "id=?", old.ID).Error)
	require.Equal(t, old.Version+1, stored.Version)
	_, err = svc.personalWikiProofContext(context.Background(), "public-two")
	require.NoError(t, err, "independent strict generation verifies the finalized pages")
}

func TestWikiPublishedSourceRefreshFirstProducerExcludesUnreadSources(t *testing.T) {
	db, svc, old := wikiPublishedSourceRefreshFixture(t, true)
	// Remove only the synthetic old-page setup: this case starts with no Wiki
	// history and must capture a narrow producer proof on its first publish.
	require.NoError(t, db.Exec("DELETE FROM wiki_mcp_provenance WHERE page_id=?", old.ID).Error)
	require.NoError(t, db.Exec("DELETE FROM wiki_pages WHERE id=?", old.ID).Error)
	work, err := svc.personalWikiProofContext(context.Background(), "public-two", "public-two-doc")
	require.NoError(t, err)
	trace, _ := repository.StartWikiInputTrace(work, "public-two-doc")
	require.True(t, repository.WikiInputTraceActive(trace))
	page := &types.WikiPage{
		ID: "first-producer", TenantID: 1, KnowledgeBaseID: "public-two", Slug: "summary/first",
		Title: "First source only", Content: "Verified first source body", PageType: "summary", Status: "published",
		SourceRefs: types.StringArray{"public-two-doc"},
	}
	require.NoError(t, svc.wikiService.(*wikiPageService).repo.Create(trace, page))
	var seal repository.WikiMCPProvenance
	require.NoError(t, db.First(&seal, "page_id=?", page.ID).Error)
	var versions map[string]string
	require.NoError(t, json.Unmarshal([]byte(seal.SourceVersions), &versions))
	require.Len(t, versions, 1)
	require.NotEmpty(t, versions["public-two-doc"])
	require.Empty(t, versions["other-current"], "an unread document must not invalidate this summary")
}

func TestWikiPublishedSourceRefreshFinalizeRejectsUnprovedProducers(t *testing.T) {
	cases := []string{"no-slug", "unknown-slug", "stale-page", "unrelated", "tampered", "missing-seal", "draft"}
	for _, name := range cases {
		t.Run(name, func(t *testing.T) {
			db, svc, old, current := wikiPublishedFinalizeFixture(t, name == "unrelated")
			slugs := []string{current.Slug}
			switch name {
			case "no-slug":
				slugs = nil
			case "unknown-slug":
				slugs = append(slugs, "concept/outside-this-kb")
			case "stale-page":
				slugs = []string{old.Slug}
			case "tampered":
				require.NoError(t, db.Exec("UPDATE wiki_pages SET content=? WHERE id=?", "tampered", current.ID).Error)
			case "missing-seal":
				require.NoError(t, db.Exec("DELETE FROM wiki_mcp_provenance WHERE page_id=?", current.ID).Error)
			case "draft":
				require.NoError(t, db.Exec("UPDATE wiki_pages SET status=? WHERE id=?", "draft", current.ID).Error)
			}
			_, err := svc.personalWikiFinalizeProofContext(context.Background(), "public-two", slugs)
			require.Error(t, err)
			var stored types.WikiPage
			require.NoError(t, db.First(&stored, "id=?", old.ID).Error)
			require.Equal(t, old.Content, stored.Content)
			require.Equal(t, old.Version, stored.Version)
			var revisions int64
			require.NoError(t, db.Model(&types.WikiPageRevision{}).Count(&revisions).Error)
			require.Zero(t, revisions)
		})
	}
}
