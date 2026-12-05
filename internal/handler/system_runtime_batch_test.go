package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func batchCancelRequest(t *testing.T, h *SystemHandler, queue, body string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/queues/:queue/tasks/batch-cancel", h.BatchCancelRuntimeTasks)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/queues/"+queue+"/tasks/batch-cancel", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	return w
}

func pendingBatchTask(id, document string) types.RuntimeTaskInfo {
	return types.RuntimeTaskInfo{
		ID: id, Queue: types.QueueDefault, Type: types.TypeDocumentProcess,
		State: types.RuntimeTaskPending, AllowedActions: []types.RuntimeTaskAction{types.RuntimeTaskActionCancel},
		TenantID: 7, KnowledgeBaseID: "kb-1", KnowledgeID: document,
	}
}

func TestBatchCancelRuntimeTasksUpdatesDocumentBeforeQueueCleanup(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "batch-cancel.db")), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&types.Knowledge{}))
	repo := repository.NewKnowledgeRepository(db)
	row := &types.Knowledge{
		ID: "document-1", TenantID: 7, KnowledgeBaseID: "kb-1",
		ParseStatus: types.ParseStatusProcessing, PendingSubtasksCount: 2, SummaryStatus: types.SummaryStatusPending,
	}
	require.NoError(t, db.Create(row).Error)
	inspector := &batchStateCheckingInspector{
		runtimeTaskTestInspector: runtimeTaskTestInspector{tasks: []types.RuntimeTaskInfo{
			pendingBatchTask("task-1", row.ID),
		}},
		t: t, db: db,
	}
	knowledge, err := service.NewKnowledgeService(
		nil, repo, nil, nil, nil, nil, nil, nil, nil, nil,
		nil, nil, nil, nil, nil, inspector, nil, nil, nil,
		nil, nil, nil, nil, nil, nil, nil, nil,
	)
	require.NoError(t, err)
	audit := &capturingAuditService{}
	h := &SystemHandler{taskInspector: inspector, knowledgeSvc: knowledge, auditSvc: audit}
	w := batchCancelRequest(t, h, types.QueueDefault,
		`{"task_ids":["task-1"," task-1 "],"knowledge_base_id":"kb-1","knowledge_id":"document-1"}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var response BatchCancelRuntimeTasksResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	require.Equal(t, 1, response.Cancelled, "duplicate task IDs must not cancel twice")
	require.Len(t, response.Results, 1)
	require.Equal(t, "cancelled", response.Results[0].Status)
	require.Equal(t, 1, inspector.cancelCalls)
	require.Empty(t, inspector.deletedTask, "raw queue deletion would strand business state")
	require.NoError(t, db.First(row, "id = ?", row.ID).Error)
	require.Equal(t, types.ParseStatusCancelled, row.ParseStatus)
	require.Zero(t, row.PendingSubtasksCount)
	require.Equal(t, types.SummaryStatusNone, row.SummaryStatus)
	require.Len(t, audit.entries, 1)
	require.Equal(t, types.AuditActionSystemQueueTaskCancelled, audit.entries[0].Action)
	require.Equal(t, "task-1", audit.entries[0].TargetID)
	require.Contains(t, string(audit.entries[0].Details), `"batch":"true"`)
}

type batchStateCheckingInspector struct {
	runtimeTaskTestInspector
	t           *testing.T
	db          *gorm.DB
	cancelCalls int
}

func (s *batchStateCheckingInspector) CancelTasksForKnowledge(
	ctx context.Context, id string,
) (int, int, error) {
	var row types.Knowledge
	require.NoError(s.t, s.db.First(&row, "id = ?", id).Error)
	require.Equal(s.t, types.ParseStatusCancelled, row.ParseStatus, "persist cancellation before dequeuing")
	require.Equal(s.t, row.TenantID, ctx.Value(types.TenantIDContextKey))
	s.cancelCalls++
	return 1, 0, nil
}

func TestBatchCancelRuntimeTasksReturnsPartialResults(t *testing.T) {
	active := pendingBatchTask("active", "active-document")
	active.State = types.RuntimeTaskActive
	otherKB := pendingBatchTask("other-kb", "other-document")
	otherKB.KnowledgeBaseID = "kb-2"
	unsupported := pendingBatchTask("unsupported", "unsupported-document")
	unsupported.AllowedActions = nil
	inspector := &runtimeTaskTestInspector{tasks: []types.RuntimeTaskInfo{
		active, otherKB, unsupported,
		pendingBatchTask("valid", "document-1"), pendingBatchTask("failure", "document-fail"),
	}}
	knowledge := &batchFailingKnowledgeCanceller{}
	h := &SystemHandler{taskInspector: inspector, knowledgeSvc: knowledge}
	w := batchCancelRequest(t, h, types.QueueDefault,
		`{"task_ids":["active","other-kb","unsupported","valid","failure"],"knowledge_base_id":"kb-1"}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var response BatchCancelRuntimeTasksResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	require.Equal(t, 1, response.Cancelled)
	require.Equal(t, 3, response.Skipped)
	require.Equal(t, 1, response.Failed)
	require.Equal(t, []RuntimeTaskCancellationResult{
		{TaskID: "active", Status: "skipped", Reason: "not_pending"},
		{TaskID: "other-kb", Status: "skipped", Reason: "outside_scope"},
		{TaskID: "unsupported", Status: "skipped", Reason: "not_cancellable"},
		{TaskID: "valid", Status: "cancelled"},
		{TaskID: "failure", Status: "failed", Reason: "cancellation_failed"},
	}, response.Results)
	require.Equal(t, []string{"document-1", "document-fail"}, knowledge.calls)
	require.NotContains(t, w.Body.String(), "secret upstream details")
	require.Empty(t, inspector.deletedTask)
}

type batchFailingKnowledgeCanceller struct{ calls []string }

func (s *batchFailingKnowledgeCanceller) CancelKnowledgeParse(
	ctx context.Context, id string,
) (*types.Knowledge, error) {
	s.calls = append(s.calls, id)
	if id == "document-fail" {
		return nil, errors.New("secret upstream details")
	}
	return &types.Knowledge{ID: id, TenantID: ctx.Value(types.TenantIDContextKey).(uint64)}, nil
}

func TestBatchCancelRuntimeTasksValidatesWholeSelection(t *testing.T) {
	for _, tc := range []struct{ name, queue, body string }{
		{"unknown_queue", "unknown", `{"task_ids":["task"]}`},
		{"malformed", types.QueueDefault, `{`},
		{"empty", types.QueueDefault, `{"task_ids":[]}`},
		{"blank", types.QueueDefault, `{"task_ids":["task"," "]}`},
		{"too_many", types.QueueDefault, `{"task_ids":[` + strings.Repeat(`"task",`, 200) + `"task"]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inspector := &runtimeTaskTestInspector{}
			h := &SystemHandler{taskInspector: inspector, knowledgeSvc: &runtimeKnowledgeCancelTest{}}
			w := batchCancelRequest(t, h, tc.queue, tc.body)
			require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			require.Zero(t, inspector.getRuntimeTaskCalls)
		})
	}
	w := batchCancelRequest(t, &SystemHandler{}, types.QueueDefault, `{"task_ids":["task"]}`)
	require.Equal(t, http.StatusServiceUnavailable, w.Code)
}

func TestBatchCancelRuntimeTasksHandlesDisappearedTaskAndOrphan(t *testing.T) {
	inspector := &runtimeTaskTestInspector{tasks: []types.RuntimeTaskInfo{pendingBatchTask("orphan", "gone")}}
	knowledge := &runtimeKnowledgeCancelTest{err: repository.ErrKnowledgeNotFound}
	h := &SystemHandler{taskInspector: inspector, knowledgeSvc: knowledge}
	w := batchCancelRequest(t, h, types.QueueDefault, `{"task_ids":["orphan"]}`)
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "orphan", inspector.forceDeleted)
	require.Contains(t, w.Body.String(), `"cancelled":1`)

	inspector.getRuntimeErr = asynq.ErrTaskNotFound
	w = batchCancelRequest(t, h, types.QueueDefault, `{"task_ids":["missing"]}`)
	require.Contains(t, w.Body.String(), `"reason":"task_unavailable"`)
	require.Contains(t, w.Body.String(), `"skipped":1`)
	inspector.getRuntimeErr = errors.New("redis unavailable")
	w = batchCancelRequest(t, h, types.QueueDefault, `{"task_ids":["unavailable"]}`)
	require.Contains(t, w.Body.String(), `"reason":"inspection_failed"`)
	require.Contains(t, w.Body.String(), `"failed":1`)
}

func TestBatchCancelRuntimeTasksRechecksDocumentScopeAndCancellation(t *testing.T) {
	inspector := &runtimeTaskTestInspector{tasks: []types.RuntimeTaskInfo{pendingBatchTask("task", "doc-1")}}
	knowledge := &batchFailingKnowledgeCanceller{}
	h := &SystemHandler{taskInspector: inspector, knowledgeSvc: knowledge}
	w := batchCancelRequest(t, h, types.QueueDefault, `{"task_ids":["task"],"knowledge_id":"doc-2"}`)
	require.Contains(t, w.Body.String(), `"reason":"outside_scope"`)
	require.Empty(t, knowledge.calls)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result := h.cancelPendingRuntimeTask(ctx, inspector, types.QueueDefault, "task", BatchCancelRuntimeTasksRequest{})
	require.Equal(t, RuntimeTaskCancellationResult{
		TaskID: "task", Status: "failed", Reason: "request_cancelled",
	}, result)
	require.Equal(t, 1, inspector.getRuntimeTaskCalls, "cancelled requests must not inspect further tasks")
	require.Empty(t, knowledge.calls)
}
