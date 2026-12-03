package handler

import (
	"net/http"
	"strconv"
	"time"

	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

type DocumentCitationResponse struct {
	Success bool                         `json:"success"`
	Data    []types.DocumentCitationStat `json:"data"`
}

// DocumentCitationStats godoc
// @Summary Count answers citing documents in a knowledge base
// @Description Rank current documents by the number of completed assistant messages in the calling workspace whose stored knowledge_references include the document. Counts use message creation time in [from,to). Uncited documents count as zero.
// @Tags 知识库
// @Produce json
// @Param id path string true "Knowledge base ID"
// @Param from query string true "Inclusive RFC3339 timestamp"
// @Param to query string true "Exclusive RFC3339 timestamp"
// @Param top query int false "Maximum documents returned" minimum(1) maximum(200) default(50)
// @Success 200 {object} DocumentCitationResponse
// @Failure 400 {object} errors.AppError
// @Failure 403 {object} errors.AppError
// @Security Bearer
// @Security ApiKeyAuth
// @Router /knowledge-bases/{id}/usage-stats [get]
func (h *KnowledgeBaseHandler) DocumentCitationStats(c *gin.Context) {
	kb, _, _, _, err := h.validateAndGetKnowledgeBase(c)
	if err != nil {
		c.Error(err)
		return
	}
	from, fromErr := time.Parse(time.RFC3339, c.Query("from"))
	to, toErr := time.Parse(time.RFC3339, c.Query("to"))
	if fromErr != nil || toErr != nil || !from.Before(to) {
		c.Error(errors.NewBadRequestError("from and to must be RFC3339 timestamps with from earlier than to"))
		return
	}
	top, err := strconv.Atoi(c.DefaultQuery("top", "50"))
	if err != nil || top < 1 || top > 200 {
		c.Error(errors.NewBadRequestError("top must be an integer from 1 to 200"))
		return
	}
	ctx := c.Request.Context()
	caller := middleware.KBAccessRequest(c).Caller
	rows, err := h.citations.List(ctx, caller.TenantID, kb.TenantID, kb.ID, from, to, top)
	if err != nil {
		logger.ErrorWithFields(ctx, err, nil)
		c.Error(errors.NewInternalServerError("could not load document citation statistics"))
		return
	}
	c.JSON(http.StatusOK, DocumentCitationResponse{Success: true, Data: rows})
}
