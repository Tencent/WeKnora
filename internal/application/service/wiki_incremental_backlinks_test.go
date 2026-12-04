package service

import (
	"context"
	"os"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	fixture "github.com/Tencent/WeKnora/internal/testutil/documentaccess"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestWikiIncrementalBacklinksPreserveProofsAndSkipUnchangedWrites(t *testing.T) {
	testWikiIncrementalBacklinks(t, fixture.New)
}

func TestWikiIncrementalBacklinksPostgres(t *testing.T) {
	if os.Getenv("WIKI_HISTORY_POSTGRES_DSN") == "" {
		t.Skip("isolated Wiki PostgreSQL fixture not configured")
	}
	testWikiIncrementalBacklinks(t, wikiPendingRegenerationFixture)
}

func testWikiIncrementalBacklinks(t *testing.T, newFixture func(*testing.T) *fixture.Fixture) {
	t.Helper()
	for _, auto := range []bool{false, true} {
		t.Run(map[bool]string{false: "page_update", true: "auto_links"}[auto], func(t *testing.T) {
			f := newFixture(t)
			f.PreparePublished(t)
			repo := repository.NewWikiPageRepository(f.DB)
			ctx, err := repository.BeginWikiMCPGeneration(context.Background(), repo, "public-two")
			require.NoError(t, err)
			svc := &wikiPageService{repo: repo}
			for _, name := range []string{"kept", "removed", "added", "source"} {
				page := &types.WikiPage{
					ID: "delta-" + name, TenantID: 1, KnowledgeBaseID: "public-two",
					Slug: "concept/" + name, Title: name, PageType: types.WikiPageTypeConcept,
					Status: types.WikiPageStatusPublished, Content: "original body",
					SourceRefs: types.StringArray{"public-two-doc"}, Version: 1,
				}
				if name == "source" {
					page.Content = "[[concept/kept]] [[concept/removed]]"
				} else {
					page.InLinks = types.StringArray{"concept/other"}
				}
				_, err = svc.CreatePage(ctx, page)
				require.NoError(t, err)
			}
			require.NoError(t, f.DB.Exec("CREATE TABLE delta_link_audit (page_id TEXT)").Error)
			if f.DB.Name() == "postgres" {
				require.NoError(t, f.DB.Exec(`CREATE FUNCTION audit_delta_link() RETURNS trigger AS $$
					BEGIN INSERT INTO delta_link_audit(page_id) VALUES (NEW.id); RETURN NEW; END;
					$$ LANGUAGE plpgsql`).Error)
				require.NoError(t, f.DB.Exec(`CREATE TRIGGER delta_link_write AFTER UPDATE OF in_links ON wiki_pages
					FOR EACH ROW EXECUTE FUNCTION audit_delta_link()`).Error)
			} else {
				require.NoError(t, f.DB.Exec(`CREATE TRIGGER delta_link_write AFTER UPDATE OF in_links ON wiki_pages
					BEGIN INSERT INTO delta_link_audit(page_id) VALUES (NEW.id); END`).Error)
			}
			write := func(content string) {
				page, readErr := svc.GetPageBySlug(ctx, "public-two", "concept/source")
				require.NoError(t, readErr)
				page.Content = content
				if auto {
					require.NoError(t, svc.UpdateAutoLinkedContent(ctx, page))
				} else {
					_, writeErr := svc.UpdatePage(ctx, page)
					require.NoError(t, writeErr)
				}
			}
			write("[[concept/kept]] [[concept/added]]")
			assertTarget := func(name string, count int64, incoming []string) {
				var writes int64
				require.NoError(t, f.DB.Table("delta_link_audit").
					Where("page_id=?", "delta-"+name).Count(&writes).Error)
				require.Equal(t, count, writes, "actual target UPDATE count")
				page, readErr := svc.GetPageBySlug(ctx, "public-two", "concept/"+name)
				require.NoError(t, readErr)
				require.ElementsMatch(t, incoming, page.InLinks)
				require.Equal(t, "original body", page.Content)
				require.Equal(t, 1, page.Version)
				require.Equal(t, types.StringArray{"public-two-doc"}, page.SourceRefs)
			}
			assertTarget("kept", 0, []string{"concept/other", "concept/source"})
			assertTarget("removed", 1, []string{"concept/other"})
			assertTarget("added", 1, []string{"concept/other", "concept/source"})
			// Reordering/re-emitting unchanged links cannot rewrite any target.
			write("[[concept/added|display]] [[concept/kept]]")
			assertTarget("kept", 0, []string{"concept/other", "concept/source"})
			assertTarget("added", 1, []string{"concept/other", "concept/source"})
			// Retained-but-missing legacy backlinks are still repaired, under proof.
			store := repo.(wikiBacklinkStore)
			require.NoError(t, store.UpdateBacklink(ctx, "public-two", "concept/kept", "concept/source", false))
			write("[[concept/added]] [[concept/kept]]")
			assertTarget("kept", 2, []string{"concept/other", "concept/source"})
		})
	}
}
