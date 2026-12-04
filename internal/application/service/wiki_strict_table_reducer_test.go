package service

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	fixture "github.com/Tencent/WeKnora/internal/testutil/documentaccess"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/wiki/tableguard"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

func TestWikiStrictTableReducerAndRetainedBlock(t *testing.T) {
	for _, pg := range []bool{false, true} {
		name := "sqlite"
		if pg {
			name = "postgres"
		}
		t.Run(name, func(t *testing.T) {
			if pg && os.Getenv("WIKI_HISTORY_POSTGRES_DSN") == "" {
				require.NotEqual(
					t,
					"1",
					os.Getenv("REQUIRE_WIKI_STRICT_POSTGRES"),
					"required native PostgreSQL source fixture missing",
				)
				t.Skip("native PostgreSQL fixture not configured")
			}
			f := fixture.New(t)
			if pg {
				f = wikiPendingRegenerationFixture(t)
			}
			f.PreparePublished(t)
			require.NoError(t, f.DB.AutoMigrate(&types.WikiPageRevision{}))
			require.NoError(t, f.DB.Model(&types.KnowledgeBase{}).Where("id=?", "public-two").
				Update("wiki_config", &types.WikiConfig{TableProtection: "strict_cells"}).Error)
			repo := repository.NewWikiPageRepository(f.DB)
			ctx, err := repository.BeginWikiMCPGeneration(t.Context(), repo, "public-two")
			require.NoError(t, err)
			pages := NewWikiPageService(repo, nil, nil, nil, nil, nil)
			page := &types.WikiPage{
				ID:              "strict-canary",
				TenantID:        1,
				KnowledgeBaseID: "public-two",
				Slug:            "concept/strict",
				Title:           "spec",
				PageType:        types.WikiPageTypeConcept,
				Status:          types.WikiPageStatusDraft,
				Content: ledger(
					"spec",
					"RowA",
					"RowA",
					"RowB",
					"RowC",
					"RowD",
				),
				SourceRefs: types.StringArray{"public-two-doc"},
			}
			_, err = pages.CreatePage(ctx, page)
			require.NoError(t, err)
			store := &wikiConflictTestPages{WikiPageService: pages}
			svc := &wikiIngestService{
				wikiService:  store,
				knowledgeSvc: mvpLiveKnowledge{repo: repository.NewKnowledgeRepository(f.DB)},
			}
			model := &wikiRowGuardChatModel{templateCaptureChatModel: templateCaptureChatModel{
				response: "SUMMARY: spec\n" + strings.Replace(page.Content, "CERT-2020", "CERT-0020", 1),
			}}
			_, _, _, err = svc.reduceSlugUpdates(ctx, model, page.KnowledgeBaseID, page.Slug, []SlugUpdate{{
				Slug: page.Slug, Type: types.WikiPageTypeConcept, KnowledgeID: "public-two-doc",
				SourceRef: "public-two-doc",
				DocTitle:  "spec", Item: extractedItem{Name: "spec", Details: "new fact"},
			}}, 1, &WikiBatchContext{
				SlugTitleMany: func(context.Context, []string) map[string]string { return nil },
				StrictTables:  true,
			}, nil)
			require.ErrorIs(t, err, tableguard.ErrChanged)
			require.Equal(t, 1, model.calls, "strict refusal is not a model retry trigger")
			require.Equal(t, 1, store.writes)
			retained, loadErr := pages.GetPageBySlug(ctx, page.KnowledgeBaseID, page.Slug)
			require.NoError(t, loadErr)
			require.Equal(t, page.Content, retained.Content)
			require.Equal(t, page.Version, retained.Version)
			require.Equal(t, page.SourceRefs, retained.SourceRefs)
			var history int64
			require.NoError(
				t,
				f.DB.Model(&types.WikiPageRevision{}).Where("page_id=?", page.ID).Count(&history).Error,
			)
			require.Zero(t, history)
			blocked := &wikiIngestService{wikiService: pages}
			blocked.recordWikiBlock(
				types.WithExecutionTenant(t.Context(), 1),
				WikiIngestPayload{TenantID: 1, KnowledgeBaseID: page.KnowledgeBaseID},
				&err,
			)
			require.ErrorIs(t, err, asynq.SkipRetry)
			require.ErrorIs(
				t,
				blocked.wikiBlocked(t.Context(), page.KnowledgeBaseID),
				asynq.SkipRetry,
				"normal scheduling cannot replay the rejected generation",
			)
			block, loadErr := repository.ReadWikiProcessingBlock(t.Context(), repo, page.KnowledgeBaseID)
			require.NoError(t, loadErr)
			require.Equal(t, "strict_table_review_required", block.Reason)
		})
	}
}
