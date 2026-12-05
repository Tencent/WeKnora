package handler

import (
	"net/http"
	"strconv"

	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

// ListManualKnowledgeRevisions returns source history without fetching full bodies.
// @Summary 获取站内 Markdown 的全文修订列表
// @Tags 知识管理
// @Produce json
// @Param id path string true "手工文档 ID"
// @Param before query int false "只列出小于此版本的快照，默认 0"
// @Param limit query int false "每页数量，默认 20，最多 100"
// @Success 200 {object} handler.DataResponse{data=types.ManualKnowledgeRevisionPage}
// @Failure 400 {object} errors.AppError
// @Failure 403 {object} errors.AppError
// @Failure 404 {object} errors.AppError
// @Security Bearer
// @Security ApiKeyAuth
// @Router /knowledge/{id}/revisions [get]
func (h *KnowledgeHandler) ListManualKnowledgeRevisions(c *gin.Context) {
	before, err := strconv.Atoi(c.DefaultQuery("before", "0"))
	limit, limitErr := strconv.Atoi(c.DefaultQuery("limit", "20"))
	if err != nil || limitErr != nil || before < 0 || limit < 1 || limit > 100 {
		_ = c.Error(errors.NewBadRequestError("invalid revision pagination"))
		return
	}
	var page *types.ManualKnowledgeRevisionPage
	page, err = h.kgService.ListManualKnowledgeRevisions(c.Request.Context(), c.Param("id"), before, limit)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, gin.H{"success": true, "data": page})
}

// GetManualKnowledgeRevision returns one full-source snapshot, not retrieval chunks.
// @Summary 获取站内 Markdown 的全文快照
// @Tags 知识管理
// @Produce json
// @Param id path string true "手工文档 ID"
// @Param version path int true "源版本号"
// @Success 200 {object} handler.DataResponse{data=types.ManualKnowledgeRevision}
// @Failure 400 {object} errors.AppError
// @Failure 403 {object} errors.AppError
// @Failure 404 {object} errors.AppError
// @Security Bearer
// @Security ApiKeyAuth
// @Router /knowledge/{id}/revisions/{version} [get]
func (h *KnowledgeHandler) GetManualKnowledgeRevision(c *gin.Context) {
	version, err := strconv.Atoi(c.Param("version"))
	if err != nil || version < 1 {
		_ = c.Error(errors.NewBadRequestError("invalid source version"))
		return
	}
	var row *types.ManualKnowledgeRevision
	row, err = h.kgService.GetManualKnowledgeRevision(c.Request.Context(), c.Param("id"), version)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, gin.H{"success": true, "data": row})
}
