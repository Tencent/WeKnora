package handler

import (
	"io"
	"net/http"

	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

// UploadManualImage godoc
// @Summary Upload an image for a saved manual document
// @Description Stores a PNG, JPEG or GIF image (up to 10 MiB, 40 million pixels) as a document attachment.
// @Description Insert the returned resource reference in Markdown and save the document separately.
// @Tags 知识管理
// @Accept multipart/form-data
// @Produce json
// @Param id path string true "Manual knowledge ID"
// @Param file formData file true "PNG, JPEG or GIF image up to 10 MiB"
// @Success 200 {object} handler.DataResponse{data=handler.ManualImageData}
// @Failure 400 {object} errors.AppError
// @Failure 403 {object} errors.AppError
// @Failure 404 {object} errors.AppError
// @Security Bearer
// @Security ApiKeyAuth
// @Router /knowledge/manual/{id}/images [post]
func (h *KnowledgeHandler) UploadManualImage(c *gin.Context) {
	id := c.Param("id")
	_, ctx, err := h.resolveKnowledgeAndValidateKBAccess(c, id, types.OrgRoleEditor)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, (10<<20)+(1<<20))
	file, err := c.FormFile("file")
	if c.Request.MultipartForm != nil {
		defer func() { _ = c.Request.MultipartForm.RemoveAll() }()
	}
	if err != nil {
		_ = c.Error(errors.NewBadRequestError("an image file up to 10 MiB is required"))
		return
	}
	reader, err := file.Open()
	if err != nil {
		_ = c.Error(err)
		return
	}
	defer func() { _ = reader.Close() }()
	data, err := io.ReadAll(io.LimitReader(reader, (10<<20)+1))
	if err != nil {
		_ = c.Error(err)
		return
	}
	url, err := h.kgService.UploadManualImage(ctx, id, data)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"url": url}})
}

// ManualImageData contains a stable image reference, not a public download URL.
type ManualImageData struct {
	URL string `json:"url"`
}
