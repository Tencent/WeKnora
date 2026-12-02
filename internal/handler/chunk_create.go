package handler

import (
	stderrors "errors"
	"net/http"

	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

// CreateDocumentChunkRequest appends plain text to a completed document.
type CreateDocumentChunkRequest struct {
	Content   string `json:"content" binding:"required"`
	IsEnabled *bool  `json:"is_enabled"`
}

// CreateDocumentChunkResponse reports the persisted chunk, including index failure state.
type CreateDocumentChunkResponse struct {
	Success bool         `json:"success"`
	Data    *types.Chunk `json:"data"`
}

// CreateDocumentChunk godoc
// @Summary      Append a manual document chunk
// @Description  Appends standalone text to a completed non-FAQ document. Reparse replaces manual chunks.
// @Description  Returns index_status=failed if saved but indexing failed; retry through the existing edit endpoint.
// @Tags         分块管理
// @Accept       json
// @Produce      json
// @Param        knowledge_id path string true "Document ID"
// @Param        request body handler.CreateDocumentChunkRequest true "Nonempty content, at most 200000 UTF-8 bytes"
// @Success      201 {object} handler.CreateDocumentChunkResponse
// @Failure      400 {object} errors.AppError
// @Failure      409 {object} errors.AppError
// @Failure      413 {object} errors.AppError
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /chunks/{knowledge_id} [post]
func (h *ChunkHandler) CreateDocumentChunk(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2<<20)
	var request CreateDocumentChunkRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		var tooLarge *http.MaxBytesError
		if stderrors.As(err, &tooLarge) {
			_ = c.Error(&errors.AppError{
				Code:    errors.ErrBadRequest,
				Message: "manual chunk request exceeds 2 MiB", HTTPCode: http.StatusRequestEntityTooLarge,
			})
			return
		}
		_ = c.Error(errors.NewBadRequestError("invalid manual chunk request"))
		return
	}
	creator, ok := h.service.(interfaces.DocumentChunkCreator)
	if !ok {
		_ = c.Error(errors.NewInternalServerError("manual chunk creation is unavailable"))
		return
	}
	chunk, err := creator.CreateDocumentChunk(
		c.Request.Context(), c.Param("knowledge_id"), request.Content, request.IsEnabled,
	)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusCreated, CreateDocumentChunkResponse{Success: true, Data: chunk})
}
