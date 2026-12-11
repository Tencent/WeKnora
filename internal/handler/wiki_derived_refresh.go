package handler

import (
	"context"
	"encoding/json"
	"io"
	"net/http"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/gin-gonic/gin"
)

// RefreshDerivedPages retains the ordinary Wiki owner/write authorization.
// Request bodies name one current source, never page content, proof or a lease.
func (h *WikiPageHandler) RefreshDerivedPages(c *gin.Context) {
	kb, tenant, err := h.validateWikiKBReadMode(c, false)
	if err != nil {
		_ = c.Error(err)
		return
	}
	var body struct {
		KnowledgeID string `json:"knowledge_id"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2048)
	d := json.NewDecoder(c.Request.Body)
	d.DisallowUnknownFields()
	if d.Decode(&body) != nil || d.Decode(new(any)) != io.EOF || body.KnowledgeID == "" || len(body.KnowledgeID) > 128 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid source identity"})
		return
	}
	planner, ok := h.wikiService.(interface {
		DerivedRefreshCandidates(context.Context, string, string) ([]repository.WikiDerivedRefreshTarget, error)
	})
	if !ok {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Wiki refresh unavailable"})
		return
	}
	targets, err := planner.DerivedRefreshCandidates(c.Request.Context(), kb, body.KnowledgeID)
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"error": "Current source evidence unavailable"})
		return
	}
	if len(targets) == 0 {
		c.JSON(http.StatusOK, gin.H{"success": true, "affected_pages": 0})
		return
	}
	if h.task == nil || h.pending == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Wiki queue unavailable"})
		return
	}
	if err := service.EnqueueWikiDerivedRefresh(
		c.Request.Context(), h.task, h.pending, tenant, kb, body.KnowledgeID,
	); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Wiki refresh admission failed"})
		return
	}
	slugs := make([]string, 0, len(targets))
	for _, t := range targets {
		slugs = append(slugs, t.Slug)
	}
	c.JSON(http.StatusAccepted, gin.H{"success": true, "affected_pages": len(slugs), "slugs": slugs})
}
