package service

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type producerPageSourceProbes struct {
	logger.Interface
	unrelated atomic.Int64
	documents atomic.Int64
}

func (l *producerPageSourceProbes) Trace(_ context.Context, _ time.Time, sql func() (string, int64), _ error) {
	query, _ := sql()
	if strings.Contains(query, "knowledges") {
		l.documents.Add(1)
		if strings.Contains(query, "unrelated-producer-doc") {
			l.unrelated.Add(1)
		}
	}
}

func TestWikiInputTracePostgresProducerPageUsesFullSealWithoutUnrelatedSourceProbes(t *testing.T) {
	if os.Getenv("WIKI_HISTORY_POSTGRES_DSN") == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	for _, scenario := range []string{"unrelated-source", "transitive-source", "tampered-page", "missing-seal"} {
		t.Run(scenario, func(t *testing.T) {
			t.Setenv("KNOWHUB_WIKI_DOCUMENT_SELECTION_KBS", "public-two")
			f := wikiPendingRegenerationFixture(t)
			f.PreparePublished(t)
			for _, id := range []string{"producer-co-source", "unrelated-producer-doc"} {
				addWikiSelectionDocument(t, f.DB, id, "web", "completed", "enabled")
			}
			counter := &producerPageSourceProbes{Interface: logger.Discard}
			db := types.EnableLegacyReadGuards(f.DB.Session(&gorm.Session{Logger: counter}))
			repo := repository.NewWikiPageRepository(db)
			work, _, err := repository.BeginWikiDocumentRefreshGeneration(
				context.Background(), repo, "public-two", "public-two-doc")
			require.NoError(t, err)
			coTrace, _ := repository.StartWikiInputTrace(work, "producer-co-source")
			coPage := &types.WikiPage{
				ID: "producer-co-page", TenantID: 1, KnowledgeBaseID: "public-two", Slug: "concept/producer-co",
				Title: "Current co-source", Content: "Synthetic current co-source contribution", Status: "published",
				PageType: "concept", Version: 1, SourceRefs: types.StringArray{"producer-co-source"},
			}
			require.NoError(t, repo.Create(coTrace, coPage))
			work, _, err = repository.BeginWikiDocumentRefreshGeneration(
				context.Background(), repo, "public-two", "public-two-doc")
			require.NoError(t, err)
			produce, _ := repository.StartWikiInputTrace(repository.WikiMapInputContext(work), "public-two-doc")
			_, err = repo.GetBySlug(produce, "public-two", coPage.Slug)
			require.NoError(t, err)
			page := &types.WikiPage{
				ID: "producer-scope-page", TenantID: 1, KnowledgeBaseID: "public-two", Slug: "concept/producer-scope",
				Title: "Current producer", Content: "Synthetic actual generation output", Status: "draft",
				PageType: "concept", Version: 1, SourceRefs: types.StringArray{"public-two-doc"},
			}
			require.NoError(t, repo.Create(produce, page))
			var before repository.WikiMCPProvenance
			require.NoError(t, db.Where("page_id=?", page.ID).Take(&before).Error)
			var closure map[string]string
			require.NoError(t, json.Unmarshal([]byte(before.SourceVersions), &closure))
			require.Len(t, closure, 2)
			require.NotEmpty(t, closure["producer-co-source"], "a transitive source is part of the required closure")
			counter.unrelated.Store(0)
			counter.documents.Store(0)
			require.NoError(t, types.CheckWikiVerifiedPageRead(db.WithContext(work), page))
			require.Zero(t, counter.unrelated.Load(),
				"page reads must not probe documents outside the complete producer seal")
			switch scenario {
			case "unrelated-source":
				require.NoError(t, db.Model(&types.Knowledge{}).
					Where("id=?", "unrelated-producer-doc").Update("enable_status", "disabled").Error)
				require.NoError(t, types.CheckWikiVerifiedPageRead(db.WithContext(work), page))
				// Reading an unaffected page does not narrow generation or
				// publication authority: the original full write fence remains.
				handled, err := repository.PublishVerifiedWikiDrafts(work, repo, "public-two", []string{page.Slug})
				require.True(t, handled)
				require.Error(t, err)
			case "transitive-source":
				require.NoError(t, db.Model(&types.Knowledge{}).
					Where("id=?", "producer-co-source").Update("enable_status", "disabled").Error)
				require.Error(t, types.CheckWikiVerifiedPageRead(db.WithContext(work), page))
			case "tampered-page":
				changed := *page
				changed.Content = "Synthetic unsigned replacement"
				counter.documents.Store(0)
				require.Error(t, types.CheckWikiVerifiedPageRead(db.WithContext(work), &changed))
				require.Zero(t, counter.documents.Load(), "reject a mismatched seal before source probing")
			case "missing-seal":
				require.NoError(t, db.Where("page_id=?", page.ID).Delete(&repository.WikiMCPProvenance{}).Error)
				counter.documents.Store(0)
				require.ErrorIs(t, types.CheckWikiVerifiedPageRead(db.WithContext(work), page),
					repository.ErrWikiMCPUnverified,
					"missing provenance is not evidence that the page or source was deleted")
				require.Zero(t, counter.documents.Load())
			}
			var current types.WikiPage
			require.NoError(t, f.DB.First(&current, "id=?", page.ID).Error)
			require.Equal(t, "draft", current.Status)
			require.Equal(t, page.Content, current.Content)
			if scenario != "missing-seal" {
				var after repository.WikiMCPProvenance
				require.NoError(t, db.Where("page_id=?", page.ID).Take(&after).Error)
				require.Equal(t, before, after, "read selection never shrinks or re-signs the persisted proof")
			}
		})
	}
}
