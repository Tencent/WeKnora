package service

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestFAQImportProgressKeepsStatisticsForRequestedTask(t *testing.T) {
	f := newFAQWriteFixture(t)
	client := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = client.Close() })
	f.svc.redisClient = client

	first := &types.FAQImportProgress{
		TaskID: "first-import", KBID: f.kb.ID, KnowledgeID: "faq",
		Total: 50, FailedCount: 50,
		FailedEntriesURL: "first-import-failures.csv",
	}
	require.NoError(t, f.svc.finalizeFAQValidation(f.ctx, &types.FAQImportPayload{
		TaskID: first.TaskID, KBID: first.KBID, KnowledgeID: first.KnowledgeID, Mode: types.FAQBatchModeAppend,
	}, first, first.Total))

	second := &types.FAQImportProgress{
		TaskID: "second-import", KBID: f.kb.ID, KnowledgeID: "faq",
		Total: 50,
	}
	require.NoError(t, f.svc.finalizeFAQValidation(f.ctx, &types.FAQImportPayload{
		TaskID: second.TaskID, KBID: second.KBID, KnowledgeID: second.KnowledgeID, Mode: types.FAQBatchModeAppend,
	}, second, second.Total))

	previous, err := f.svc.GetFAQImportProgress(f.ctx, first.TaskID)
	require.NoError(t, err)
	require.Equal(t, first.TaskID, previous.TaskID)
	require.Zero(t, previous.SuccessCount)
	require.Equal(t, first.Total, previous.FailedCount)
	require.Equal(t, first.FailedEntriesURL, previous.FailedEntriesURL)
	require.Equal(t, types.FAQBatchModeAppend, previous.ImportMode)

	latest, err := f.svc.GetFAQImportProgress(f.ctx, second.TaskID)
	require.NoError(t, err)
	require.Equal(t, second.Total, latest.SuccessCount)
	require.Zero(t, latest.FailedCount)
	require.Equal(t, types.FAQBatchModeAppend, latest.ImportMode)
	require.Equal(t, "open", latest.DisplayStatus)

	require.NoError(t, f.svc.UpdateLastFAQImportResultDisplayStatus(f.ctx, f.kb.ID, "close"))
	latest, err = f.svc.GetFAQImportProgress(f.ctx, second.TaskID)
	require.NoError(t, err)
	require.Equal(t, "close", latest.DisplayStatus)

	dryRun := &types.FAQImportProgress{
		TaskID: second.TaskID, KBID: f.kb.ID, KnowledgeID: "faq",
		Total: 1, FailedCount: 1, DryRun: true,
	}
	require.NoError(t, f.svc.finalizeFAQValidation(f.ctx, &types.FAQImportPayload{
		TaskID: dryRun.TaskID, KBID: dryRun.KBID, KnowledgeID: dryRun.KnowledgeID, DryRun: true,
	}, dryRun, dryRun.Total))

	validation, err := f.svc.GetFAQImportProgress(f.ctx, dryRun.TaskID)
	require.NoError(t, err)
	require.Equal(t, dryRun.FailedCount, validation.FailedCount)
	require.Zero(t, validation.SuccessCount)
	require.Empty(t, validation.DisplayStatus)
}
