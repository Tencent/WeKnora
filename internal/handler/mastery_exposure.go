package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

)

type exposureClickRequest struct {
	CandidateSlug string `json:"candidate_slug"`
}

// ExposureClick godoc
// @Summary      记录一次边界候选点击
// @Tags         知识引导
// @Accept       json
// @Produce      json
// @Param        request  body  exposureClickRequest  true  "点击"
// @Success      200  {object}  map[string]interface{}
// @Router       /memory/exposure/click [post]
func (h *MasteryHandler) ExposureClick(c *gin.Context) {
	var req exposureClickRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}
	kbID := c.Param("kb_id")
	if kbID == "" || req.CandidateSlug == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "kb_id and candidate_slug are required"})
		return
	}
	h.masteryService.MarkExposureClicked(c.Request.Context(), kbID, req.CandidateSlug)
	c.JSON(http.StatusOK, gin.H{"success": true})
}

type recordExposureRequest struct {
	TriggerSlug    string   `json:"trigger_slug"`
	CandidateSlugs []string `json:"candidate_slugs"`
}

// RecordExposure godoc
// @Summary      记录一次边界候选曝光（点击中心节点后展示的局部涟漪候选）
// @Tags         知识引导
// @Accept       json
// @Produce      json
// @Param        request  body  recordExposureRequest  true  "曝光"
// @Success      200  {object}  map[string]interface{}
// @Router       /memory/exposure [post]
func (h *MasteryHandler) RecordExposure(c *gin.Context) {
	var req recordExposureRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}
	kbID := c.Param("kb_id")
	if kbID == "" || req.TriggerSlug == "" || len(req.CandidateSlugs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "kb_id, trigger_slug and candidate_slugs are required"})
		return
	}
	h.masteryService.RecordExposures(c.Request.Context(), kbID, req.TriggerSlug, req.CandidateSlugs)
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// slugMeta is the per-page projection the export/profile handlers need:
// source knowledge ids (for evidence projection) plus title and page type
// (for grouping and display).
