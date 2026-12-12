package service

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestWikiInputTracePostgresBookkeepingRetainsOnlyExistingUnchangedProof(t *testing.T) {
	if os.Getenv("WIKI_HISTORY_POSTGRES_DSN") == "" {
		t.Skip("requires isolated PostgreSQL mutation triggers")
	}
	for _, scenario := range []string{
		"backlink", "folder-cache", "missing-proof", "invalid-proof",
		"signed-field", "source-changed", "source-revoked",
	} {
		t.Run(scenario, func(t *testing.T) {
			t.Setenv("KNOWHUB_WIKI_DOCUMENT_SELECTION_KBS", "public-two")
			f := wikiPendingRegenerationFixture(t)
			f.PreparePublished(t)
			addWikiSelectionDocument(t, f.DB, "bookkeeping-co-source", "web", "completed", "enabled")
			db := types.EnableLegacyReadGuards(f.DB)
			repo := repository.NewWikiPageRepository(db)
			work, _, err := repository.BeginWikiDocumentRefreshGeneration(
				context.Background(), repo, "public-two", "public-two-doc")
			require.NoError(t, err)
			produce, _ := repository.StartWikiInputTrace(work, "public-two-doc", "bookkeeping-co-source")
			page := &types.WikiPage{
				ID: "bookkeeping-proof", TenantID: 1, KnowledgeBaseID: "public-two", Slug: "concept/bookkeeping-proof",
				Title: "Synthetic producer", Content: "Synthetic two-source output", PageType: "concept",
				Status: "published", Version: 1, SourceRefs: types.StringArray{"public-two-doc"},
			}
			require.NoError(t, repo.Create(produce, page))
			var before repository.WikiMCPProvenance
			require.NoError(t, db.Where("page_id=?", page.ID).Take(&before).Error)
			var sources map[string]string
			require.NoError(t, json.Unmarshal([]byte(before.SourceVersions), &sources))
			require.Len(t, sources, 2, "the transitive input cannot be dropped")
			switch scenario {
			case "missing-proof":
				require.NoError(t, db.Where("page_id=?", page.ID).Delete(&repository.WikiMCPProvenance{}).Error)
			case "invalid-proof":
				require.NoError(t, db.Model(&repository.WikiMCPProvenance{}).
					Where("page_id=?", page.ID).Update("page_sha256", "invalid").Error)
			}
			maintenance := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
			if scenario == "folder-cache" || scenario == "signed-field" {
				current, err := repo.GetBySlug(work, "public-two", page.Slug)
				require.NoError(t, err)
				current.SortOrder++
				current.UpdatedAt = time.Now()
				if scenario == "signed-field" {
					current.Aliases = types.StringArray{"new unsigned alias"}
				}
				require.NoError(t, repo.UpdateMeta(maintenance, current))
			} else {
				backlinks := repo.(interface {
					UpdateBacklink(context.Context, string, string, string, bool) error
				})
				require.NoError(t, backlinks.UpdateBacklink(
					maintenance, "public-two", page.Slug, "concept/incoming", true))
				if scenario == "backlink" {
					require.NoError(t, backlinks.UpdateBacklink(
						maintenance, "public-two", page.Slug, "concept/incoming", false))
				}
			}
			var after repository.WikiMCPProvenance
			err = db.Where("page_id=?", page.ID).Take(&after).Error
			invalid := scenario == "missing-proof" || scenario == "invalid-proof" || scenario == "signed-field"
			if invalid {
				require.Error(t, err, "maintenance cannot repair missing evidence or sign changed fields")
			} else {
				require.NoError(t, err)
				require.Equal(t, before, after, "retain the exact row, complete closure and source versions")
			}
			switch scenario {
			case "source-changed":
				require.NoError(t, db.Model(&types.Knowledge{}).Where("id=?", "bookkeeping-co-source").
					Update("title", "Changed source version").Error)
			case "source-revoked":
				require.NoError(t, db.Model(&types.Knowledge{}).Where("id=?", "bookkeeping-co-source").
					Update("enable_status", "disabled").Error)
			}
			store := repository.PersonalWikiStore{DB: db}
			visible, _, err := store.VerifiedPages(context.Background(), 1, "public-two",
				[]string{"public-two-doc", "bookkeeping-co-source"})
			require.NoError(t, err)
			found := false
			for _, p := range visible {
				found = found || p.ID == page.ID
			}
			require.Equal(t, !invalid && scenario != "source-changed" && scenario != "source-revoked", found)
		})
	}
}
