package service

import (
	"context"
	"os"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/repository"
	fixture "github.com/Tencent/WeKnora/internal/testutil/documentaccess"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestWikiManualProvenance(t *testing.T) {
	testWikiManualProvenance(t, fixture.New)
	testWikiLegacyManualAttestation(t, fixture.New)
	testWikiManualAuthorityBoundary(t, fixture.New)
}

func TestWikiManualProvenancePostgres(t *testing.T) {
	if os.Getenv("WIKI_HISTORY_POSTGRES_DSN") == "" {
		t.Skip("requires isolated migrated PostgreSQL")
	}
	testWikiManualProvenance(t, wikiPendingRegenerationFixture)
	testWikiLegacyManualAttestation(t, wikiPendingRegenerationFixture)
	testWikiManualAuthorityBoundary(t, wikiPendingRegenerationFixture)
}

func testWikiManualAuthorityBoundary(t *testing.T, newFixture func(*testing.T) *fixture.Fixture) {
	t.Helper()
	for _, phase := range []string{"candidates", "output"} {
		t.Run("authority-during-"+phase, func(t *testing.T) {
			f := newFixture(t)
			f.PreparePublished(t)
			writer := &wikiPageService{repo: repository.NewWikiPageRepository(f.DB)}
			author := types.WithWikiEditSource(
				context.WithValue(fixture.Web("A", 1), types.UserIDContextKey, "A"), types.WikiEditSourceUser,
			)
			_, err := writer.CreatePage(author, &types.WikiPage{
				ID: "boundary-page", TenantID: 1, KnowledgeBaseID: "public-two", Slug: "concept/boundary",
				Title: "Boundary", Content: "Human authored source", PageType: types.WikiPageTypeConcept,
			})
			require.NoError(t, err)
			service := publishedServiceM7(t, f)
			ctx := fixture.Key("A", 1, 1, true)
			targets, err := service.Resolve(ctx, []string{"public-two"})
			require.NoError(t, err)
			require.Len(t, targets, 1)
			ctx, err = access.PortalWikiContext(ctx, targets[0])
			require.NoError(t, err)
			store := &repository.PersonalWikiStore{DB: f.DB}
			pages, _, err := store.VerifiedPages(ctx, 1, "public-two", targets[0].DocumentIDs())
			require.NoError(t, err)
			require.Len(t, pages, 1)
			mutated := false
			// The policy changes on the same transaction connection after the
			// canonical page query. A post-transaction live check must reject it.
			require.NoError(t, f.DB.Callback().Query().After("gorm:query").Register("manual_authority_revoke",
				func(tx *gorm.DB) {
					if mutated || tx.Statement.Table != "wiki_pages" {
						return
					}
					mutated = true
					_ = tx.AddError(tx.Exec("UPDATE tenant_api_keys SET revoked_at=CURRENT_TIMESTAMP WHERE id=1").Error)
				}))
			if phase == "candidates" {
				result, _, err := store.VerifiedPages(ctx, 1, "public-two", targets[0].DocumentIDs())
				require.Error(t, err)
				require.Empty(t, result, "no candidate body survives authority withdrawal during the transaction")
			} else {
				require.Error(t, store.RevalidatePages(ctx, 1, "public-two", targets[0].DocumentIDs(), pages))
			}
			require.True(t, mutated)
		})
	}
}

func testWikiLegacyManualAttestation(t *testing.T, newFixture func(*testing.T) *fixture.Fixture) {
	t.Helper()
	for _, origin := range []string{"manual-v1", "manual-v3", "generated", "pruned"} {
		t.Run("legacy-"+origin, func(t *testing.T) {
			f := newFixture(t)
			f.PreparePublished(t)
			r := repository.NewWikiPageRepository(f.DB)
			writer := &wikiPageService{repo: r}
			author := types.WithWikiEditSource(
				context.WithValue(fixture.Web("A", 1), types.UserIDContextKey, "A"), types.WikiEditSourceUser,
			)
			creation := author
			if origin == "generated" {
				creation = context.Background()
			}
			page, err := writer.CreatePage(creation, &types.WikiPage{
				ID: "legacy-manual", TenantID: 1,
				KnowledgeBaseID: "public-two", Slug: "concept/legacy", Title: "Legacy page",
				Content: "Original legacy version", PageType: types.WikiPageTypeConcept,
			})
			require.NoError(t, err)
			if origin != "manual-v1" {
				for _, body := range []string{"Second version", "Third version"} {
					page.Content = body
					page, err = writer.UpdatePage(author, page)
					require.NoError(t, err)
				}
			}
			require.NoError(t, f.DB.Exec("DELETE FROM wiki_mcp_provenance WHERE page_id=?", page.ID).Error)
			if origin == "pruned" {
				require.NoError(t,
					f.DB.Exec("DELETE FROM wiki_page_revisions WHERE page_id=? AND version=1", page.ID).Error,
				)
			}
			s := publishedServiceM7(t, f)
			ctx := fixture.Key("A", 1, 1, true)
			_, err = s.PersonalWiki(ctx, "wiki_read_page", "", "public-two", page.Slug, 1, 0)
			require.Error(t, err, "a read cannot adopt an unsealed historical page")
			page.Content = "Explicit new human save of complete page"
			page, err = writer.UpdatePage(author, page)
			require.NoError(t, err)
			result, err := s.PersonalWiki(ctx, "wiki_read_page", "", "public-two", page.Slug, 1, 0)
			if origin == "manual-v1" || origin == "manual-v3" {
				require.NoError(t, err)
				require.Equal(t, page.Version, result.Pages[0].Provenance.Version)
				require.Equal(t, "manual", result.Pages[0].Provenance.Kind)
			} else {
				require.Error(t, err, "generated origin or missing history cannot be silently attested")
			}
		})
	}
}

func testWikiManualProvenance(t *testing.T, newFixture func(*testing.T) *fixture.Fixture) {
	t.Helper()
	for _, change := range []string{
		"none", "edit", "raw-body", "raw-version", "draft", "delete", "key-revoke", "member-revoke",
		"portal-revoke", "cross-space", "unsealed", "generated-unsealed", "backlink",
	} {
		t.Run(change, func(t *testing.T) {
			f := newFixture(t)
			f.PreparePublished(t)
			r := repository.NewWikiPageRepository(f.DB)
			writer := &wikiPageService{repo: r}
			author := types.WithWikiEditSource(
				context.WithValue(fixture.Web("A", 1), types.UserIDContextKey, "A"), types.WikiEditSourceUser,
			)
			page, err := writer.CreatePage(author, &types.WikiPage{
				ID: "manual-provenance", TenantID: 1,
				KnowledgeBaseID: "public-two", Slug: "concept/manual", Title: "Manual authored page",
				Content: "Human source with exact version", PageType: types.WikiPageTypeConcept,
			})
			require.NoError(t, err)
			s := publishedServiceM7(t, f)
			ctx := fixture.Key("A", 1, 1, true)
			read := func() (*PortalWikiResult, error) {
				return s.PersonalWiki(ctx, "wiki_read_page", "", "public-two", page.Slug, 1, 0)
			}
			before, err := read()
			require.NoError(t, err)
			require.Len(t, before.Pages, 1)
			require.Equal(t, page.Content, before.Pages[0].Content)
			require.Equal(t, "manual", before.Pages[0].Provenance.Kind)
			require.Equal(t, 1, before.Pages[0].Provenance.Version)
			require.Empty(t, before.Pages[0].Provenance.Sources)
			require.Contains(t, before.Pages[0].Provenance.Reference, ":wiki:manual-provenance:version:1")
			search, err := s.PersonalWiki(ctx, "wiki_search", "Human source", "public-two", "", 50, 0)
			require.NoError(t, err)
			require.Len(t, search.Pages, 1)
			targets, err := s.Resolve(ctx, []string{"public-two"})
			require.NoError(t, err)
			require.Len(t, targets, 1)
			outputCtx, err := access.PortalWikiContext(ctx, targets[0])
			require.NoError(t, err)
			store := &repository.PersonalWikiStore{DB: f.DB}
			pages, _, err := store.VerifiedPages(outputCtx, 1, "public-two", targets[0].DocumentIDs())
			require.NoError(t, err)
			require.Len(t, pages, 1)
			switch change {
			case "edit":
				page.Content = "Second human version"
				_, err = writer.UpdatePage(author, page)
				require.NoError(t, err)
				revisions, total, err := r.ListRevisions(author, "public-two", page.ID, 10, 0)
				require.NoError(t, err)
				require.EqualValues(t, 1, total)
				require.Equal(t, types.WikiEditSourceUser, revisions[0].EditSource)
				historical, err := r.GetRevision(author, "public-two", page.ID, 1)
				require.NoError(t, err)
				require.Equal(t, "Human source with exact version", historical.Content)
			case "raw-body":
				require.NoError(t, f.DB.Exec("UPDATE wiki_pages SET content='untrusted' WHERE id=?", page.ID).Error)
			case "raw-version":
				require.NoError(t, f.DB.Exec("UPDATE wiki_pages SET version=version+1 WHERE id=?", page.ID).Error)
			case "draft":
				require.NoError(t, f.DB.Exec("UPDATE wiki_pages SET status='draft' WHERE id=?", page.ID).Error)
			case "delete":
				require.NoError(t, f.DB.Delete(page).Error)
			case "key-revoke":
				require.NoError(t,
					f.DB.Exec("UPDATE tenant_api_keys SET revoked_at=CURRENT_TIMESTAMP WHERE id=1").Error,
				)
			case "member-revoke":
				require.NoError(t,
					f.DB.Exec("UPDATE tenant_members SET status='inactive' WHERE user_id='A' AND tenant_id=1").Error,
				)
			case "portal-revoke":
				require.NoError(t, f.DB.Exec("UPDATE tenant_portal_configs SET status='draft' WHERE tenant_id=1").Error)
				ctx = fixture.Key("B", 2, 2, true)
			case "cross-space":
				require.NoError(t,
					f.DB.Exec("UPDATE wiki_pages SET knowledge_base_id='private-kb',tenant_id=2 WHERE id=?",
						page.ID).Error,
				)
			case "unsealed", "generated-unsealed":
				require.NoError(t, f.DB.Exec("DELETE FROM wiki_mcp_provenance WHERE page_id=?", page.ID).Error)
				if change == "generated-unsealed" {
					require.NoError(t,
						f.DB.Exec("UPDATE wiki_pages SET last_edit_source='pipeline' WHERE id=?", page.ID).Error,
					)
				}
			case "backlink":
				backlinks := r.(interface {
					UpdateBacklink(context.Context, string, string, string, bool) error
				})
				require.NoError(t, backlinks.UpdateBacklink(author, "public-two", page.Slug, "concept/other", true))
			}
			after, err := read()
			if change == "none" || change == "edit" || change == "backlink" {
				require.NoError(t, err)
				require.Len(t, after.Pages, 1)
				if change == "edit" {
					require.Equal(t, 2, after.Pages[0].Provenance.Version)
					require.NotEqual(t,
						before.Pages[0].Provenance.RevisionSHA256, after.Pages[0].Provenance.RevisionSHA256,
					)
				}
			} else {
				require.Error(t, err)
			}
			finalErr := store.RevalidatePages(outputCtx, 1, "public-two", targets[0].DocumentIDs(), pages)
			if change == "none" || change == "backlink" {
				require.NoError(t, finalErr)
			} else {
				require.Error(t, finalErr)
			}
		})
	}
}
