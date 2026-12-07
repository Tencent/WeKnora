package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// recordingTaskInspector records which queue cleanup a delete asked for, and
// answers the optional set-based capability so the batch path can be observed.
type recordingTaskInspector struct {
	cancelledIDs []string
	cancelledSet [][]string
}

func (r *recordingTaskInspector) CancelTasksForKnowledge(
	_ context.Context, knowledgeID string,
) (int, int, error) {
	r.cancelledIDs = append(r.cancelledIDs, knowledgeID)
	return 0, 0, nil
}

func (r *recordingTaskInspector) CancelTasksForKnowledgeIDs(
	_ context.Context, knowledgeIDs map[string]struct{},
) (int, int, error) {
	ids := make([]string, 0, len(knowledgeIDs))
	for id := range knowledgeIDs {
		ids = append(ids, id)
	}
	r.cancelledSet = append(r.cancelledSet, ids)
	return 0, 0, nil
}

func (r *recordingTaskInspector) HasQueuedTasksForKnowledge(context.Context, string) (bool, error) {
	return false, nil
}

func (r *recordingTaskInspector) QueuedKnowledgeIDs(context.Context) (map[string]struct{}, error) {
	return map[string]struct{}{}, nil
}

func (r *recordingTaskInspector) HasQueuedDeleteTasksForKnowledge(context.Context, string) (bool, error) {
	return false, nil
}

func (r *recordingTaskInspector) QueueStats(context.Context) ([]types.QueueStat, bool, error) {
	return nil, false, nil
}

func (r *recordingTaskInspector) WorkerServerStats(context.Context) ([]types.WorkerServerStat, bool, error) {
	return nil, false, nil
}

// A document still fanning out (finalizing) has queued subtasks that all die
// with it. A batch delete must cancel them in one pass instead of rescanning
// the queues once per document.
func TestDeleteKnowledgeInterruptsFinalizingTasks(t *testing.T) {
	f := newDocumentWriteFixture(t)
	require.NoError(t, f.db.Create(&types.Knowledge{
		ID:              "doc2",
		TenantID:        7,
		KnowledgeBaseID: "kb",
		Title:           "second",
		Type:            types.KnowledgeTypeManual,
		ParseStatus:     types.ParseStatusFinalizing,
		StorageSize:     3,
	}).Error)
	require.NoError(t, f.db.Model(&types.Knowledge{}).Where("id = ?", "doc").
		Update("parse_status", types.ParseStatusFinalizing).Error)
	spy := &recordingTaskInspector{}
	f.svc.taskInspector = spy

	require.NoError(t, f.svc.DeleteKnowledgeList(f.ctx, []string{"doc", "doc2"}))

	require.Empty(t, spy.cancelledIDs, "a batch delete must not scan the queues once per document")
	require.Len(t, spy.cancelledSet, 1, "the whole batch must be cancelled in a single pass")
	require.ElementsMatch(t, []string{"doc", "doc2"}, spy.cancelledSet[0])
}

// A document that was moved away, or that another delete already removed, must
// not produce queue side effects: the moved one is parsed in its new knowledge
// base, and the removed one has nothing left to cancel (AC2).
func TestDeleteCheckpointNeverCancelsQueuedWork(t *testing.T) {
	for _, action := range []string{"moved", "deleted"} {
		t.Run(action, func(t *testing.T) {
			f := newDocumentWriteFixture(t)
			spy := &recordingTaskInspector{}
			f.svc.taskInspector = spy
			require.NoError(t, f.db.Model(&types.Knowledge{}).Where("id = ?", "doc").
				Update("parse_status", types.ParseStatusFinalizing).Error)

			plan, err := f.svc.planKnowledgeDelete(f.ctx, []string{"doc"})
			require.NoError(t, err)
			if action == "moved" {
				require.NoError(t, f.db.Model(&types.Knowledge{}).Where("id = ?", "doc").
					Update("knowledge_base_id", "other").Error)
				require.Error(t, f.svc.executeKnowledgeDelete(plan, true))
			} else {
				require.NoError(t, f.db.Where("id = ?", "doc").Delete(&types.Knowledge{}).Error)
				require.NoError(t, f.svc.executeKnowledgeDelete(plan, true))
			}

			require.Empty(t, spy.cancelledIDs)
			require.Empty(t, spy.cancelledSet)
		})
	}
}
