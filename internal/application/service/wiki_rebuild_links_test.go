package service

import (
	"context"
	"os"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	fixture "github.com/Tencent/WeKnora/internal/testutil/documentaccess"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type wikiRebuildFixture struct {
	f    *fixture.Fixture
	ctx  context.Context
	repo interfaces.WikiPageRepository
	svc  *wikiPageService
}

func newWikiRebuildFixture(t *testing.T, factory func(*testing.T) *fixture.Fixture) *wikiRebuildFixture {
	t.Helper()
	f := factory(t)
	f.PreparePublished(t)
	repo := repository.NewWikiPageRepository(f.DB)
	ctx, err := repository.BeginWikiMCPGeneration(context.Background(), repo, "public-two")
	require.NoError(t, err)
	return &wikiRebuildFixture{f: f, ctx: ctx, repo: repo, svc: &wikiPageService{repo: repo}}
}

func (f *wikiRebuildFixture) create(t *testing.T, slug, body string) *types.WikiPage {
	t.Helper()
	page, err := f.svc.CreatePage(f.ctx, &types.WikiPage{
		ID: "rebuild-" + slug, TenantID: 1, KnowledgeBaseID: "public-two", Slug: "concept/" + slug,
		Title: slug, PageType: types.WikiPageTypeConcept, Status: types.WikiPageStatusPublished,
		Content: body, SourceRefs: types.StringArray{"public-two-doc"}, Version: 1,
	})
	require.NoError(t, err)
	return page
}

func (f *wikiRebuildFixture) read(t *testing.T, slug string) *types.WikiPage {
	t.Helper()
	page, err := f.svc.GetPageBySlug(f.ctx, "public-two", "concept/"+slug)
	require.NoError(t, err) // This also validates the existing source-generation seal.
	return page
}

type wikiRebuildHookRepo struct {
	interfaces.WikiPageRepository
	store     wikiLinkRebuildStore
	afterList func()
}

func (r *wikiRebuildHookRepo) ListAll(ctx context.Context, kb string) ([]*types.WikiPage, error) {
	pages, err := r.WikiPageRepository.ListAll(ctx, kb)
	if err == nil && r.afterList != nil {
		r.afterList()
	}
	return pages, err
}

func (r *wikiRebuildHookRepo) UpdateRebuiltLinks(
	ctx context.Context, before, after *types.WikiPage, dependencies map[string]*types.WikiPage,
) error {
	return r.store.UpdateRebuiltLinks(ctx, before, after, dependencies)
}

func TestWikiRebuildLinksPreservesSnapshotsAndSources(t *testing.T) {
	testWikiRebuildLinks(t, fixture.New)
}

func TestWikiRebuildLinksPostgres(t *testing.T) {
	if os.Getenv("WIKI_HISTORY_POSTGRES_DSN") == "" {
		t.Skip("isolated Wiki PostgreSQL fixture not configured")
	}
	testWikiRebuildLinks(t, wikiPendingRegenerationFixture)
}

func testWikiRebuildLinks(t *testing.T, factory func(*testing.T) *fixture.Fixture) {
	t.Helper()
	t.Run("narrow_idempotent_proof_sealed_writes", func(t *testing.T) {
		f := newWikiRebuildFixture(t, factory)
		f.create(t, "target", "original target body")
		f.create(t, "stable", "original stable body")
		f.create(t, "source", "[[concept/target]] [[concept/target|again]]")
		source := f.read(t, "source")
		source.OutLinks = types.StringArray{"concept/wrong"}
		require.NoError(t, f.repo.UpdateMeta(f.ctx, source))
		target := f.read(t, "target")
		target.InLinks = types.StringArray{"concept/source", "concept/source", "concept/ghost"}
		target.Aliases = types.StringArray{"manual alias"}
		target.PageMetadata = types.JSON(`{"manual":"preserve"}`)
		require.NoError(t, f.repo.UpdateMeta(f.ctx, target))
		require.NoError(t, f.f.DB.Exec("CREATE TABLE rebuild_link_audit (page_id TEXT, kind TEXT)").Error)
		if f.f.DB.Name() == "postgres" {
			require.NoError(t, f.f.DB.Exec(`CREATE FUNCTION audit_rebuild_link() RETURNS trigger AS $$
				BEGIN INSERT INTO rebuild_link_audit VALUES (NEW.id, TG_ARGV[0]); RETURN NEW; END;
				$$ LANGUAGE plpgsql`).Error)
			require.NoError(t, f.f.DB.Exec(`
				CREATE TRIGGER rebuild_link_write AFTER UPDATE OF in_links,out_links ON wiki_pages
				FOR EACH ROW EXECUTE FUNCTION audit_rebuild_link('links')`).Error)
			require.NoError(t, f.f.DB.Exec(`
				CREATE TRIGGER rebuild_other_write AFTER UPDATE OF content,title,summary,status,
				aliases,source_refs,chunk_refs,page_metadata,version ON wiki_pages
				FOR EACH ROW EXECUTE FUNCTION audit_rebuild_link('unrelated')`).Error)
		} else {
			require.NoError(t, f.f.DB.Exec(`
				CREATE TRIGGER rebuild_link_write AFTER UPDATE OF in_links,out_links ON wiki_pages
				BEGIN INSERT INTO rebuild_link_audit VALUES (NEW.id, 'links'); END`).Error)
			require.NoError(t, f.f.DB.Exec(`
				CREATE TRIGGER rebuild_other_write AFTER UPDATE OF content,title,summary,status,
				aliases,source_refs,chunk_refs,page_metadata,version ON wiki_pages
				BEGIN INSERT INTO rebuild_link_audit VALUES (NEW.id, 'unrelated'); END`).Error)
		}
		require.NoError(t, f.svc.RebuildLinks(f.ctx, "public-two"))
		source = f.read(t, "source")
		target = f.read(t, "target")
		require.Equal(t, types.StringArray{"concept/target"}, source.OutLinks)
		require.Equal(t, types.StringArray{"concept/source"}, target.InLinks)
		require.Equal(t, "original target body", target.Content)
		require.Equal(t, types.StringArray{"manual alias"}, target.Aliases)
		require.JSONEq(t, `{"manual":"preserve"}`, string(target.PageMetadata))
		require.Equal(t, types.StringArray{"public-two-doc"}, target.SourceRefs)
		require.Equal(t, 1, target.Version)
		require.Equal(t, 1, source.Version)
		var unrelated, stable, changed int64
		require.NoError(t, f.f.DB.Table("rebuild_link_audit").Where("kind=?", "unrelated").Count(&unrelated).Error)
		require.NoError(t, f.f.DB.Table("rebuild_link_audit").Where("page_id=?", "rebuild-stable").Count(&stable).Error)
		require.NoError(t, f.f.DB.Table("rebuild_link_audit").
			Where("page_id IN ?", []string{"rebuild-source", "rebuild-target"}).Count(&changed).Error)
		require.Zero(t, unrelated, "must not UPDATE unrelated columns even with the same values")
		require.Zero(t, stable)
		require.EqualValues(t, 2, changed)
		require.NoError(t, f.svc.RebuildLinks(f.ctx, "public-two"))
		require.Equal(t, target.UpdatedAt, f.read(t, "target").UpdatedAt)
		var repeated int64
		require.NoError(t, f.f.DB.Table("rebuild_link_audit").
			Where("page_id IN ?", []string{"rebuild-source", "rebuild-target"}).Count(&repeated).Error)
		require.Equal(t, changed, repeated)
	})

	t.Run("source_change_without_target_change_is_conflict", func(t *testing.T) {
		f := newWikiRebuildFixture(t, factory)
		f.create(t, "target", "target body")
		f.create(t, "source", "[[concept/target]]")
		target := f.read(t, "target")
		target.InLinks = nil // An old missing edge; remove via a legitimate sealed write.
		require.NoError(t, f.repo.UpdateMeta(f.ctx, target))
		targetETag := f.read(t, "target").ReadETag
		wrapped := &wikiRebuildHookRepo{WikiPageRepository: f.repo, store: f.repo.(wikiLinkRebuildStore)}
		wrapped.afterList = func() {
			page := f.read(t, "source")
			page.Content = "new body without target link"
			_, err := f.svc.UpdatePage(f.ctx, page)
			require.NoError(t, err)
			require.Equal(t, targetETag, f.read(t, "target").ReadETag, "target-only CAS would miss this race")
		}
		err := (&wikiPageService{repo: wrapped}).RebuildLinks(f.ctx, "public-two")
		require.ErrorIs(t, err, repository.ErrWikiPageConflict)
		require.Empty(t, f.read(t, "target").InLinks, "must not resurrect an edge from stale source content")
		require.Equal(t, "new body without target link", f.read(t, "source").Content)
	})

	t.Run("new_source_can_make_old_ghost_link_valid", func(t *testing.T) {
		f := newWikiRebuildFixture(t, factory)
		f.create(t, "target", "target body")
		target := f.read(t, "target")
		target.InLinks = types.StringArray{"concept/new-source"}
		require.NoError(t, f.repo.UpdateMeta(f.ctx, target))
		targetETag := f.read(t, "target").ReadETag
		wrapped := &wikiRebuildHookRepo{WikiPageRepository: f.repo, store: f.repo.(wikiLinkRebuildStore)}
		wrapped.afterList = func() {
			f.create(t, "new-source", "[[concept/target]]")
			require.Equal(t, targetETag, f.read(t, "target").ReadETag)
		}
		err := (&wikiPageService{repo: wrapped}).RebuildLinks(f.ctx, "public-two")
		require.ErrorIs(t, err, repository.ErrWikiPageConflict)
		require.Equal(t, types.StringArray{"concept/new-source"}, f.read(t, "target").InLinks)
		require.NoError(t, f.svc.RebuildLinks(f.ctx, "public-two"), "a fresh graph can finish normally")
	})

	t.Run("incoming_snapshot_conflict_does_not_hide_later_success", func(t *testing.T) {
		f := newWikiRebuildFixture(t, factory)
		for _, name := range []string{"target", "zz-healthy"} {
			f.create(t, name, "body")
			page := f.read(t, name)
			page.InLinks = types.StringArray{"concept/ghost"}
			require.NoError(t, f.repo.UpdateMeta(f.ctx, page))
		}
		wrapped := &wikiRebuildHookRepo{WikiPageRepository: f.repo, store: f.repo.(wikiLinkRebuildStore)}
		wrapped.afterList = func() {
			require.NoError(t, f.repo.(wikiBacklinkStore).UpdateBacklink(
				f.ctx, "public-two", "concept/target", "concept/concurrent", true))
		}
		err := (&wikiPageService{repo: wrapped}).RebuildLinks(f.ctx, "public-two")
		require.ErrorIs(t, err, repository.ErrWikiPageConflict)
		require.ElementsMatch(t, []string{"concept/ghost", "concept/concurrent"}, f.read(t, "target").InLinks,
			"a generation proof must not enable a stale whole-set merge")
		require.Empty(t, f.read(t, "zz-healthy").InLinks, "the batch must continue after a page conflict")
	})

	t.Run("legacy_adapter_cannot_rewrite_whole_metadata", func(t *testing.T) {
		f := newWikiRebuildFixture(t, factory)
		f.create(t, "target", "target body")
		target := f.read(t, "target")
		target.InLinks = types.StringArray{"concept/ghost"}
		require.NoError(t, f.repo.UpdateMeta(f.ctx, target))
		legacy := struct{ interfaces.WikiPageRepository }{f.repo}
		err := (&wikiPageService{repo: legacy}).RebuildLinks(f.ctx, "public-two")
		require.ErrorContains(t, err, "snapshot-aware link rebuilding")
		require.Equal(t, types.StringArray{"concept/ghost"}, f.read(t, "target").InLinks)
	})
}
