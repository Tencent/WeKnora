package handler

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/logger"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
)

// Accommodate 100 maximal slugs even when JSON encodes Unicode as escapes.
const maxWikiBatchDeleteBodyBytes = 512 << 10

// WikiBatchDeleteRequest names an explicit, bounded selection within one KB.
type WikiBatchDeleteRequest struct {
	Slugs []string `json:"slugs" binding:"required,min=1,max=100,dive,required,max=255"`
}

// WikiBatchDeleteResult reports one unique page slug without exposing database errors.
type WikiBatchDeleteResult struct {
	Slug   string `json:"slug"`
	Status string `json:"status" enums:"deleted,not_found,failed"`
	Reason string `json:"reason,omitempty"`
}

// WikiBatchDeleteResponse preserves individual outcomes when a batch partially fails.
type WikiBatchDeleteResponse struct {
	Success  bool                    `json:"success"`
	Deleted  int                     `json:"deleted"`
	NotFound int                     `json:"not_found"`
	Failed   int                     `json:"failed"`
	Results  []WikiBatchDeleteResult `json:"results"`
}

// BatchDeletePages soft-deletes up to 100 explicitly named pages in one KB.
// @Summary      Soft-delete selected wiki pages
// @Description  Uses normal page deletion semantics, including link/chunk cleanup and revision removal.
// @Description  Duplicate slugs are processed once; partial results are returned. The JSON body is limited to 512 KiB.
// @Tags         Wiki
// @Accept       json
// @Produce      json
// @Param        kb_id path string true "Knowledge base ID"
// @Param        request body handler.WikiBatchDeleteRequest true "Between 1 and 100 page slugs"
// @Success      200 {object} handler.WikiBatchDeleteResponse
// @Failure      400 {object} map[string]string
// @Failure      413 {object} map[string]string
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /knowledgebase/{kb_id}/wiki/pages [delete]
func (h *WikiPageHandler) BatchDeletePages(c *gin.Context) {
	kbID, _, err := h.validateWikiKB(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxWikiBatchDeleteBodyBytes)
	var request WikiBatchDeleteRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		var sizeErr *http.MaxBytesError
		if errors.As(err, &sizeErr) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "Batch delete request exceeds 512 KiB"})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": "Provide 1-100 page slugs, each at most 255 characters"})
		return
	}
	// Validate every normalized slug before starting any mutation.
	slugs := make([]string, 0, len(request.Slugs))
	seen := make(map[string]bool, len(request.Slugs))
	for _, slug := range request.Slugs {
		slug = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(slug), "/"))
		if slug == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Page slugs must not be blank"})
			return
		}
		if !seen[slug] {
			seen[slug] = true
			slugs = append(slugs, slug)
		}
	}
	ctx := c.Request.Context()
	response := WikiBatchDeleteResponse{Success: true, Results: make([]WikiBatchDeleteResult, 0, len(slugs))}
	for _, slug := range slugs {
		result := WikiBatchDeleteResult{Slug: slug}
		switch {
		case ctx.Err() != nil:
			result.Status, result.Reason = "failed", "request_cancelled"
			response.Failed++
		default:
			err := h.deleteWikiPageAndRecordActivity(ctx, kbID, slug)
			switch {
			case err == nil:
				result.Status = "deleted"
				response.Deleted++
			case errors.Is(err, repository.ErrWikiPageNotFound):
				result.Status = "not_found"
				response.NotFound++
			default:
				result.Status, result.Reason = "failed", "delete_failed"
				response.Failed++
				logger.Errorf(ctx, "batch wiki delete kb=%s slug=%s: %v", kbID, secutils.SanitizeForLog(slug), err)
			}
		}
		response.Results = append(response.Results, result)
	}
	c.JSON(http.StatusOK, response)
}

// Keep audit and cleanup behavior identical for single-page and batch deletion.
func (h *WikiPageHandler) deleteWikiPageAndRecordActivity(ctx context.Context, kbID, slug string) error {
	page, _ := h.wikiService.GetPageBySlug(ctx, kbID, slug)
	if err := h.wikiService.DeletePage(ctx, kbID, slug); err != nil {
		return err
	}
	h.recordManualWikiActivity(ctx, page, "manual_delete")
	return nil
}
