package handler

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/hibiken/asynq"
)

// BatchCancelRuntimeTasksRequest identifies an explicit, bounded selection.
// Optional scope filters are rechecked against each fresh task projection.
type BatchCancelRuntimeTasksRequest struct {
	TaskIDs         []string `json:"task_ids" binding:"required,min=1,max=200,dive,required,max=256"`
	KnowledgeBaseID string   `json:"knowledge_base_id" binding:"omitempty,max=128"`
	KnowledgeID     string   `json:"knowledge_id" binding:"omitempty,max=128"`
}

// RuntimeTaskCancellationResult reports one task without exposing raw errors.
type RuntimeTaskCancellationResult struct {
	TaskID string `json:"task_id"`
	Status string `json:"status"` // cancelled, skipped, or failed
	Reason string `json:"reason,omitempty"`
}

// BatchCancelRuntimeTasksResponse preserves partial success and per-item outcomes.
type BatchCancelRuntimeTasksResponse struct {
	Success   bool                            `json:"success"`
	Cancelled int                             `json:"cancelled"`
	Skipped   int                             `json:"skipped"`
	Failed    int                             `json:"failed"`
	Results   []RuntimeTaskCancellationResult `json:"results"`
}

// BatchCancelRuntimeTasks cancels selected pending document work using business
// cancellation, which also updates document state and removes sibling tasks.
// @Summary      Cancel selected pending document tasks
// @Tags         System Admin
// @Accept       json
// @Produce      json
// @Param        queue path string true "Queue name"
// @Param        request body handler.BatchCancelRuntimeTasksRequest true "At most 200 task IDs and optional exact document scope"
// @Success      200 {object} handler.BatchCancelRuntimeTasksResponse
// @Failure      400 {object} map[string]string
// @Failure      503 {object} map[string]string
// @Router       /system/admin/runtime/queues/{queue}/tasks/batch-cancel [post]
func (h *SystemHandler) BatchCancelRuntimeTasks(c *gin.Context) {
	queue := c.Param("queue")
	if !isKnownRuntimeQueue(queue) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid queue"})
		return
	}
	var req BatchCancelRuntimeTasksRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Provide between 1 and 200 task IDs"})
		return
	}
	ids := make([]string, 0, len(req.TaskIDs))
	seen := make(map[string]bool, len(req.TaskIDs))
	for _, id := range req.TaskIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Task IDs must not be blank"})
			return
		}
		if !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
	}
	inspector, supported := h.taskInspector.(interfaces.RuntimeTaskInspector)
	if !supported || h.knowledgeSvc == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Business cancellation is unavailable"})
		return
	}
	req.KnowledgeBaseID = strings.TrimSpace(req.KnowledgeBaseID)
	req.KnowledgeID = strings.TrimSpace(req.KnowledgeID)
	response := BatchCancelRuntimeTasksResponse{
		Success: true, Results: make([]RuntimeTaskCancellationResult, 0, len(ids)),
	}
	for _, id := range ids {
		result := h.cancelPendingRuntimeTask(c.Request.Context(), inspector, queue, id, req)
		switch result.Status {
		case "cancelled":
			response.Cancelled++
		case "skipped":
			response.Skipped++
		default:
			response.Failed++
		}
		response.Results = append(response.Results, result)
	}
	c.JSON(http.StatusOK, response)
}

func (h *SystemHandler) cancelPendingRuntimeTask(
	ctx context.Context, inspector interfaces.RuntimeTaskInspector, queue, id string,
	req BatchCancelRuntimeTasksRequest,
) RuntimeTaskCancellationResult {
	result := RuntimeTaskCancellationResult{TaskID: id, Status: "skipped"}
	if ctx.Err() != nil {
		result.Status, result.Reason = "failed", "request_cancelled"
		return result
	}
	task, available, err := inspector.GetRuntimeTask(ctx, queue, id)
	if !available {
		result.Status, result.Reason = "failed", "queue_unavailable"
		return result
	}
	if errors.Is(err, asynq.ErrTaskNotFound) || errors.Is(err, asynq.ErrQueueNotFound) || (err == nil && task == nil) {
		result.Reason = "task_unavailable"
		return result
	}
	if err != nil {
		result.Status, result.Reason = "failed", "inspection_failed"
		return result
	}
	if task.State != types.RuntimeTaskPending {
		result.Reason = "not_pending"
		return result
	}
	if (req.KnowledgeBaseID != "" && task.KnowledgeBaseID != req.KnowledgeBaseID) ||
		(req.KnowledgeID != "" && task.KnowledgeID != req.KnowledgeID) {
		result.Reason = "outside_scope"
		return result
	}
	if !task.Allows(types.RuntimeTaskActionCancel) || task.TenantID == 0 || task.KnowledgeID == "" {
		result.Reason = "not_cancellable"
		return result
	}
	orphanPurged, err := h.cancelRuntimeTask(ctx, inspector, queue, id, task)
	if err != nil {
		logger.Errorf(ctx, "batch cancel runtime queue task queue=%s task=%s: %v", queue, id, err)
		result.Status, result.Reason = "failed", "cancellation_failed"
		return result
	}
	details := map[string]string{
		"batch": "true", "from_state": string(task.State), "task_type": task.Type,
		"knowledge_base_id": task.KnowledgeBaseID, "knowledge_id": task.KnowledgeID,
		"tenant_id": strconv.FormatUint(task.TenantID, 10),
	}
	if orphanPurged {
		details["orphan_purge"] = "true"
	}
	h.emitQueueTaskAudit(ctx, types.AuditActionSystemQueueTaskCancelled, queue, id, details)
	result.Status = "cancelled"
	return result
}

// cancelRuntimeTask is shared by single and batch actions so document state,
// tracing, sibling-task cleanup and orphan handling retain the same semantics.
func (h *SystemHandler) cancelRuntimeTask(
	ctx context.Context, inspector interfaces.RuntimeTaskInspector, queue, taskID string, task *types.RuntimeTaskInfo,
) (orphanPurged bool, err error) {
	cancelCtx := context.WithValue(ctx, types.TenantIDContextKey, task.TenantID)
	if _, err = h.knowledgeSvc.CancelKnowledgeParse(cancelCtx, task.KnowledgeID); err != nil {
		if isKnowledgeGone(err) && h.purgeOrphanRuntimeTask(ctx, inspector, queue, taskID, task.KnowledgeID) {
			logger.Warnf(ctx,
				"cancel runtime queue task queue=%s task=%s: knowledge gone, purged queue record", queue, taskID)
			return true, nil
		}
		return false, err
	}
	return false, nil
}
