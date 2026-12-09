package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/service"
	werrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/filetransport"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

const DocumentShareLinkHeader = "X-Miko-Document-Link"

type DocumentShareLinkHandler struct {
	service *service.DocumentShareLinkService
}

func NewDocumentShareLinkHandler(service *service.DocumentShareLinkService) *DocumentShareLinkHandler {
	return &DocumentShareLinkHandler{service: service}
}

func (h *DocumentShareLinkHandler) Capabilities(c *gin.Context) {
	if _, err := service.DocumentShareLinkUser(c.Request.Context()); err != nil {
		documentShareLinkError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"enabled": true}})
}

func (h *DocumentShareLinkHandler) Issue(c *gin.Context) {
	var request struct {
		KnowledgeID    string  `json:"knowledge_id" binding:"required"`
		RecipientEmail *string `json:"recipient_email"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	if err := c.ShouldBindJSON(&request); err != nil {
		documentShareLinkError(c, service.ErrDocumentShareLinkInput)
		return
	}
	link, err := h.service.Issue(c.Request.Context(), request.KnowledgeID, request.RecipientEmail)
	if err != nil {
		documentShareLinkError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "data": link})
}

func (h *DocumentShareLinkHandler) List(c *gin.Context) {
	links, err := h.service.List(c.Request.Context(), c.Query("knowledge_id"))
	if err != nil {
		documentShareLinkError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": links})
}

func (h *DocumentShareLinkHandler) Revoke(c *gin.Context) {
	if err := h.service.Revoke(c.Request.Context(), c.Param("id")); err != nil {
		documentShareLinkError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *DocumentShareLinkHandler) Redeem(public bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		token, err := documentShareRedeemToken(c)
		if err != nil {
			documentShareLinkError(c, err)
			return
		}
		h.read(c, token, public)
	}
}

// The redeem body contains a single named credential. Reject competing
// headers and repeated JSON keys instead of silently choosing one.
func documentShareRedeemToken(c *gin.Context) (string, error) {
	invalid := service.ErrDocumentShareLinkInput
	if len(c.Request.Header.Values(DocumentShareLinkHeader)) != 0 {
		return "", invalid
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	decoder := json.NewDecoder(c.Request.Body)
	if open, err := decoder.Token(); err != nil || open != json.Delim('{') {
		return "", invalid
	}
	if key, err := decoder.Token(); err != nil || key != "token" {
		return "", invalid
	}
	var token string
	if err := decoder.Decode(&token); err != nil || token == "" {
		return "", invalid
	}
	if close, err := decoder.Token(); err != nil || close != json.Delim('}') {
		return "", invalid
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return "", invalid
	}
	return token, nil
}

func (h *DocumentShareLinkHandler) Content(c *gin.Context) {
	h.read(c, documentShareHeaderToken(c), false)
}

func (h *DocumentShareLinkHandler) read(c *gin.Context, token string, public bool) {
	doc, err := h.service.Read(c.Request.Context(), token, public)
	if err != nil {
		documentShareLinkError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": doc})
}

func (h *DocumentShareLinkHandler) Chunks(public bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		var page types.Pagination
		if err := c.ShouldBindQuery(&page); err != nil {
			documentShareLinkError(c, service.ErrDocumentShareLinkInput)
			return
		}
		page.PageSize = min(page.GetPageSize(), 100)
		result, err := h.service.Chunks(c.Request.Context(), documentShareHeaderToken(c), public, &page)
		if err != nil {
			documentShareLinkError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"success": true, "data": result.Data, "total": result.Total, "page": result.Page, "page_size": result.PageSize,
		})
	}
}

func (h *DocumentShareLinkHandler) Preview(public bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		file, name, err := h.service.Preview(c.Request.Context(), documentShareHeaderToken(c), public)
		if err != nil {
			documentShareLinkError(c, err)
			return
		}
		c.Header("Content-Security-Policy", "sandbox; default-src 'none'")
		if err := filetransport.Serve(c.Writer, c.Request, file, filetransport.Options{
			Filename: name, CacheControl: "private, no-store",
		}); err != nil {
			logger.Errorf(c.Request.Context(), "Failed to stream a shared document preview: %v", err)
		}
	}
}

func documentShareHeaderToken(c *gin.Context) string {
	values := c.Request.Header.Values(DocumentShareLinkHeader)
	if len(values) != 1 {
		return ""
	}
	return values[0]
}

func documentShareLinkError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, access.ErrUnauthorized), errors.Is(err, interfaces.ErrDocumentShareLinkLoginRequired):
		c.Error(werrors.NewUnauthorizedError("Sign in to access the document share link"))
	case errors.Is(err, access.ErrForbidden):
		c.Error(werrors.NewForbiddenError("Only the source knowledge base creator can manage document share links"))
	case errors.Is(err, interfaces.ErrDocumentShareLinkNotFound), errors.Is(err, access.ErrNotFound):
		c.Error(werrors.NewNotFoundError("Document share link or source not found"))
	case errors.Is(err, interfaces.ErrDocumentShareLinkRecipient):
		c.Error(werrors.NewBadRequestError("Recipient email must match one active registered user"))
	case errors.Is(err, service.ErrDocumentShareLinkInput):
		c.Error(werrors.NewBadRequestError("Invalid document share link request"))
	default:
		logger.Errorf(c.Request.Context(), "Document share link operation failed: %v", err)
		c.Error(werrors.NewInternalServerError("Document share link operation failed"))
	}
}
