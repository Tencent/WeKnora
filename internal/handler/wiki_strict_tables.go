package handler

import (
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// ReadStrictTableReview serves the dedicated management route, without issuing
// a published-page scope or treating it as private checkpoint authority.
func (h *WikiPageHandler) ReadStrictTableReview(c *gin.Context) {
	checked, err := time.Parse(time.RFC3339Nano, c.Query("checked_at"))
	reviewID, cursor := c.Query("review_id"), c.Query("cursor")
	if err != nil || checked.IsZero() || uuid.Validate(reviewID) != nil || len(cursor) > 256 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid review identity"})
		return
	}
	kb, _, err := h.validateWikiKBReadMode(c, false)
	if err != nil {
		_ = c.Error(err)
		return
	}
	reader, ok := h.wikiService.(interfaces.WikiStrictTableReviewReader)
	if !ok {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Strict table review unavailable"})
		return
	}
	view, err := reader.ReadStrictTableReview(c.Request.Context(), kb, checked, reviewID, cursor)
	if err != nil {
		c.JSON(http.StatusConflict,
			gin.H{"error": "Review changed or source evidence unavailable; refresh status"})
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"success": true, "data": view})
}

// ResumeStrictTableReview uses the normal Wiki ownership and KB write guards.
func (h *WikiPageHandler) ResumeStrictTableReview(c *gin.Context) {
	kb, _, err := h.validateWikiKB(c)
	if err != nil {
		_ = c.Error(err)
		return
	}
	var body struct {
		CheckedAt time.Time `json:"checked_at"`
		ReviewID  string    `json:"review_id"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2048)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF ||
		body.CheckedAt.IsZero() || body.ReviewID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid review identity"})
		return
	}
	manager, ok := h.wikiService.(interfaces.WikiStrictTableReviewManager)
	if !ok {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Strict table review unavailable"})
		return
	}
	if err := manager.ResumeStrictTableReview(c.Request.Context(), kb, body.CheckedAt, body.ReviewID); err != nil {
		c.JSON(
			http.StatusConflict,
			gin.H{"error": "Review changed or durable model recovery is unavailable; refresh status"},
		)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "work_retained": true})
}
