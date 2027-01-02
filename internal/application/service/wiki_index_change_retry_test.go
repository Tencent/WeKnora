package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func finalizeChangeRows(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.Table("task_pending_ops").
		Where("task_type = ? AND op = ?", "wiki:finalize", "change").
		Count(&n).Error)
	return n
}

// A synthesis-model failure during the finalize window must not consume the
// queued index-intro changes: they stay in the finalize lane and a later
// pass applies them once the model recovers.
func TestWikiFinalizeRetriesIndexChangeAfterModelFailure(t *testing.T) {
	ctx := context.Background()
	s, db, _, m, _ := newMeteredWikiBatch(t, nil)
	task := seedWikiLookupTask(t, s, db, "kb-1", "k-1")
	_, err := s.wikiService.CreatePage(ctx, &types.WikiPage{
		TenantID: 7, KnowledgeBaseID: "kb-1", Slug: "index", Title: "Index",
		PageType: types.WikiPageTypeIndex, Content: "A previous introduction.",
	})
	require.NoError(t, err)
	m.respond = func(_ context.Context, purpose, _ string, _ int) (string, error) {
		if purpose == "wiki_index_intro" {
			return "", errors.New("synthesis model unavailable")
		}
		return wikiCostFixtureResponse(purpose, 2)
	}
	require.NoError(t, s.ProcessWikiIngest(ctx, task))
	require.NoError(t, s.ProcessWikiFinalize(ctx, asynq.NewTask(types.TypeWikiFinalize, task.Payload())))
	require.Equal(t, 1, m.count("wiki_index_intro"), "the failed rebuild must still be attempted once")
	require.Positive(t, finalizeChangeRows(t, db), "failed rebuild must retain the queued change rows")

	m.respond = nil // model recovers; the fixture default regenerates the intro
	require.NoError(t, s.ProcessWikiFinalize(ctx, asynq.NewTask(types.TypeWikiFinalize, task.Payload())))
	require.Zero(t, finalizeChangeRows(t, db), "the recovered pass must consume the change rows")
	require.Equal(t, 2, m.count("wiki_index_intro"))
	var page types.WikiPage
	require.NoError(t, db.Where("slug = ?", "index").First(&page).Error)
	require.Equal(t, "Updated introduction.", page.Content)
}

// The retry budget bounds the loop: after every rebuild attempt failed, the
// change rows are drained instead of retried forever.
func TestWikiFinalizeDropsIndexChangeAfterRetryBudget(t *testing.T) {
	ctx := context.Background()
	s, db, _, m, _ := newMeteredWikiBatch(t, nil)
	task := seedWikiLookupTask(t, s, db, "kb-1", "k-1")
	_, err := s.wikiService.CreatePage(ctx, &types.WikiPage{
		TenantID: 7, KnowledgeBaseID: "kb-1", Slug: "index", Title: "Index",
		PageType: types.WikiPageTypeIndex, Content: "A previous introduction.",
	})
	require.NoError(t, err)
	m.respond = func(_ context.Context, purpose, _ string, _ int) (string, error) {
		if purpose == "wiki_index_intro" {
			return "", errors.New("synthesis model unavailable")
		}
		return wikiCostFixtureResponse(purpose, 2)
	}
	require.NoError(t, s.ProcessWikiIngest(ctx, task))
	for range 4 {
		require.NoError(t, s.ProcessWikiFinalize(ctx, asynq.NewTask(types.TypeWikiFinalize, task.Payload())))
	}
	require.Zero(t, finalizeChangeRows(t, db), "budget-exhausted changes must be drained")
	require.Equal(t, 3, m.count("wiki_index_intro"), "rebuild attempts are bounded by the budget")
}
