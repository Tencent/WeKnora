package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/Tencent/WeKnora/internal/evaluation/runs"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func (e *EvaluationHandler) evaluationCenter(c *gin.Context) interfaces.EvaluationCenter {
	center, ok := e.evaluationService.(interfaces.EvaluationCenter)
	if !ok {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Evaluation center unavailable"})
		return nil
	}
	return center
}

func evaluationRunError(c *gin.Context, err error) {
	status := http.StatusBadRequest
	message := "Evaluation request rejected; check dataset, models, revision and resource limits"
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		status, message = http.StatusNotFound, "Evaluation not found"
	case errors.Is(err, runs.ErrConflict),
		errors.Is(err, runs.ErrFence),
		errors.Is(err, runs.ErrUnknown):
		status, message = http.StatusConflict, "Evaluation state conflicts; unresolved calls cannot be replayed"
	case errors.Is(err, runs.ErrBusy):
		status, message = http.StatusTooManyRequests, "Evaluation execution capacity unavailable"
	}
	c.JSON(status, gin.H{"error": message})
}

func evaluationRunBody(c *gin.Context, target any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if decoder.Decode(target) != nil || decoder.Decode(new(any)) != io.EOF {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid evaluation request"})
		return false
	}
	return true
}

// StartEvaluationRun admits an immutable, bounded run through the existing evaluator.
func (e *EvaluationHandler) StartEvaluationRun(c *gin.Context) {
	var request interfaces.EvaluationRunRequest
	if !evaluationRunBody(c, &request) {
		return
	}
	// Server build identity, never a user-supplied revision, fences recovery.
	request.EngineRevision = CommitID
	center := e.evaluationCenter(c)
	if center == nil {
		return
	}
	row, err := center.StartEvaluationRun(c.Request.Context(), request)
	if err != nil {
		evaluationRunError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"success": true, "data": row})
}

// ListEvaluationRuns lists private evaluation history in the current workspace.
func (e *EvaluationHandler) ListEvaluationRuns(c *gin.Context) {
	center := e.evaluationCenter(c)
	if center == nil {
		return
	}
	before := c.Query("before")
	if before != "" {
		if _, err := uuid.Parse(before); err != nil || len(before) != 36 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid history cursor"})
			return
		}
	}
	if history, ok := center.(interfaces.EvaluationRunHistory); ok {
		rows, next, err := history.ListEvaluationRunsPage(c.Request.Context(), before)
		if err != nil {
			evaluationRunError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true, "data": rows, "limit": 100, "next_cursor": next})
		return
	}
	if before != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "History pagination unavailable"})
		return
	}
	rows, err := center.ListEvaluationRuns(c.Request.Context())
	if err != nil {
		evaluationRunError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": rows, "limit": 100})
}

// GetEvaluationRun returns a run snapshot and a bounded page of actual observations.
func (e *EvaluationHandler) GetEvaluationRun(c *gin.Context) {
	center := e.evaluationCenter(c)
	if center == nil {
		return
	}
	offset, err := strconv.Atoi(c.DefaultQuery("offset", "0"))
	if err != nil || offset < 0 || offset > 300 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid result offset"})
		return
	}
	row, items, err := center.GetEvaluationRun(c.Request.Context(), c.Param("run_id"), offset)
	if err != nil {
		evaluationRunError(c, err)
		return
	}
	c.JSON(
		http.StatusOK,
		gin.H{"success": true, "data": row, "items": items, "offset": offset, "limit": 20},
	)
}

// ControlEvaluationRun applies administrator lifecycle requests without replaying unknown calls.
func (e *EvaluationHandler) ControlEvaluationRun(c *gin.Context) {
	var request struct {
		Action string `json:"action"`
	}
	if !evaluationRunBody(c, &request) {
		return
	}
	center := e.evaluationCenter(c)
	if center == nil {
		return
	}
	row, err := center.ControlEvaluationRun(
		c.Request.Context(),
		c.Param("run_id"),
		request.Action,
		CommitID,
	)
	if err != nil {
		evaluationRunError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": row})
}
