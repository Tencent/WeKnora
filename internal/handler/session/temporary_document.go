package session

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/filetransport"
	"github.com/Tencent/WeKnora/internal/infrastructure/docparser"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
)

// isUploadTooLarge reports whether a multipart error is the body cap firing
// rather than a malformed or absent part. The parent handler package keeps the
// same check for its own routes; session is a subpackage of it, so the two
// cannot share the symbol without an import cycle.
func isUploadTooLarge(err error) bool {
	var tooLarge *http.MaxBytesError
	return errors.As(err, &tooLarge)
}

// UploadTemporaryDocument accepts one multipart file and immediately returns
// a session-scoped document ID. Parsing continues in the document worker.
func (h *Handler) UploadTemporaryDocument(c *gin.Context) {
	ctx := c.Request.Context()
	sessionID := c.Param("session_id")
	// Uploading attaches content to the session, so use the strict owner scope:
	// a tenant admin may read an API-key session but must not add attachments.
	if _, err := h.sessionService.GetOwnedSession(ctx, sessionID); err != nil {
		c.Error(apperrors.NewNotFoundError("Session not found"))
		return
	}
	maxBytes := secutils.GetMaxFileSizeMB()*1024*1024 + 1024*1024
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes)
	fileHeader, err := c.FormFile("file")
	if err != nil {
		// A capped body fails the multipart parse, so an oversized upload
		// arrives here rather than in any size check below. Report it as the
		// limit it hit: "invalid attachment upload" sends the caller looking for
		// a missing field when the file was sent and refused.
		if isUploadTooLarge(err) {
			_ = c.Error(apperrors.NewBadRequestError(fmt.Sprintf(
				"attachment exceeds the %d MB upload limit", secutils.GetMaxFileSizeMB())))
			return
		}
		c.Error(apperrors.NewBadRequestError(fmt.Sprintf("invalid attachment upload: %v", err)))
		return
	}
	file, err := fileHeader.Open()
	if err != nil {
		c.Error(apperrors.NewBadRequestError("failed to open attachment"))
		return
	}
	defer file.Close()

	// Native clients may upload a private temporary copy with a generated name.
	fileName := fileHeader.Filename
	if name := strings.TrimSpace(c.PostForm("fileName")); name != "" {
		fileName = name
	}

	sourceTenantID, parseErr := types.ParseAgentSourceTenantID(c.PostForm(types.AgentSourceTenantIDParam))
	if parseErr != nil {
		c.Error(apperrors.NewBadRequestError(parseErr.Error()))
		return
	}
	agent, resourceTenantID, _ := h.resolveAgent(ctx, c, c.PostForm("agent_id"), sourceTenantID)
	if sourceTenantID != 0 && agent == nil {
		c.Error(apperrors.NewNotFoundError("Shared agent not found"))
		return
	}
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(fileName)), ".")
	options := types.TemporaryDocumentCreateOptions{ParserEngine: strings.TrimSpace(c.PostForm("parser_engine"))}
	if agent != nil {
		options.ResourceTenantID = resourceTenantID
		// A shared agent parses in its owner's workspace, with the parser
		// engines (and credentials) configured there: only the agent's own
		// rules may pick one, not the caller.
		if resourceTenantID != 0 && resourceTenantID != c.GetUint64(types.TenantIDContextKey.String()) {
			options.ParserEngine = ""
		}
		if len(agent.Config.SupportedFileTypes) > 0 && !containsFileType(agent.Config.SupportedFileTypes, ext) {
			c.Error(apperrors.NewBadRequestError("file type is not supported by this agent"))
			return
		}
		if isAudioExtension(ext) {
			if !agent.Config.AudioUploadEnabled || agent.Config.ASRModelID == "" {
				c.Error(apperrors.NewBadRequestError("audio upload is not enabled or no ASR model is configured"))
				return
			}
			options.ASRModelID = agent.Config.ASRModelID
		}
		// Resolve the parser engine from the agent's chat rules when the caller
		// did not pass an explicit engine. Tenant-level rules remain the final
		// fallback and are applied in the parse worker.
		if options.ParserEngine == "" || options.ParserEngine == "auto" {
			if engine := agent.Config.ResolveChatParserEngine(ext); engine != "" {
				options.ParserEngine = engine
			}
		}
		// Image understanding (caption/OCR) uses the agent's VLM model. Images
		// always benefit; scanned/image-only documents only OCR when the agent
		// enabled AttachmentImageUnderstanding (see parse worker threshold gate).
		if agent.Config.ImageUploadEnabled && agent.Config.VLMModelID != "" {
			options.VLMModelID = agent.Config.VLMModelID
			options.ImageUnderstanding = agent.Config.AttachmentImageUnderstanding
			options.OCRMaxPages = agent.Config.AttachmentOCRMaxPages
		}
	}
	document, err := h.temporaryDocuments.Create(
		ctx, c.GetUint64(types.TenantIDContextKey.String()), sessionID,
		fileName, fileHeader.Header.Get("Content-Type"), fileHeader.Size, file, options,
	)
	if err != nil {
		if document == nil || document.Status != types.TemporaryDocumentStatusFailed {
			c.Error(apperrors.NewBadRequestError(err.Error()))
			return
		}
		// The upload succeeded. Return the failed draft so parsing can be retried.
		logger.Warnf(ctx, "failed to enqueue attachment %s: %v", document.ID, err)
	}
	c.JSON(http.StatusAccepted, gin.H{"success": true, "data": document.ForClient()})
}

func (h *Handler) RetryTemporaryDocument(c *gin.Context) {
	ctx := c.Request.Context()
	sessionID := sessionIDParam(c)
	if _, err := h.sessionService.GetOwnedSession(ctx, sessionID); err != nil {
		c.Error(apperrors.NewNotFoundError("Session not found"))
		return
	}
	document, err := h.temporaryDocuments.RetryDraft(ctx, c.GetUint64(types.TenantIDContextKey.String()),
		sessionID, c.Param("attachment_id"))
	if err != nil {
		if appErr, ok := apperrors.IsAppError(err); ok {
			c.Error(appErr)
		} else {
			logger.ErrorWithFields(ctx, err, nil)
			c.Error(apperrors.NewServiceUnavailableError("暂时无法重试解析，请稍后再试。"))
		}
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": document.ForClient()})
}

func (h *Handler) ListTemporaryDocuments(c *gin.Context) {
	ctx := c.Request.Context()
	sessionID := sessionIDParam(c)
	getSession, list := h.sessionService.GetSession, h.temporaryDocuments.List
	draft := c.Query("draft") == "1"
	if draft {
		getSession, list = h.sessionService.GetOwnedSession, h.temporaryDocuments.ListDrafts
	}
	if _, err := getSession(ctx, sessionID); err != nil {
		c.Error(apperrors.NewNotFoundError("Session not found"))
		return
	}
	documents, err := list(ctx, c.GetUint64(types.TenantIDContextKey.String()), sessionID)
	if err != nil {
		c.Error(apperrors.NewInternalServerError(err.Error()))
		return
	}
	for i := range documents {
		documents[i] = documents[i].ForClient()
	}
	response := gin.H{"success": true, "data": documents}
	if draft {
		response["draft_only"] = true
	}
	c.JSON(http.StatusOK, response)
}

func (h *Handler) GetTemporaryDocument(c *gin.Context) {
	ctx := c.Request.Context()
	sessionID := sessionIDParam(c)
	if _, err := h.sessionService.GetSession(ctx, sessionID); err != nil {
		c.Error(apperrors.NewNotFoundError("Session not found"))
		return
	}
	document, err := h.temporaryDocuments.Get(ctx, c.GetUint64(types.TenantIDContextKey.String()), sessionID, c.Param("attachment_id"))
	if err != nil {
		c.Error(apperrors.NewInternalServerError(err.Error()))
		return
	}
	if document == nil {
		c.Error(apperrors.NewNotFoundError("Attachment not found"))
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": document.ForClient()})
}

func (h *Handler) PreviewTemporaryDocument(c *gin.Context) {
	ctx := c.Request.Context()
	sessionID := sessionIDParam(c)
	if _, err := h.sessionService.GetSession(ctx, sessionID); err != nil {
		c.Error(apperrors.NewNotFoundError("Session not found"))
		return
	}
	attachmentID := secutils.SanitizeForLog(c.Param("attachment_id"))
	if attachmentID == "" {
		c.Error(apperrors.NewBadRequestError("Attachment ID cannot be empty"))
		return
	}
	file, filename, err := h.temporaryDocuments.OpenFile(
		ctx, c.GetUint64(types.TenantIDContextKey.String()), sessionID, attachmentID,
	)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "not found") {
			c.Error(apperrors.NewNotFoundError("Attachment not found"))
			return
		}
		logger.ErrorWithFields(ctx, err, nil)
		c.Error(apperrors.NewInternalServerError("Failed to retrieve attachment").WithDetails(err.Error()))
		return
	}
	if err := filetransport.Serve(c.Writer, c.Request, file, filetransport.Options{
		Filename: filename, CacheControl: "private, no-store",
	}); err != nil {
		logger.Errorf(ctx, "Failed to stream attachment preview: %v", err)
	}
}

func (h *Handler) DeleteTemporaryDocument(c *gin.Context) {
	ctx := c.Request.Context()
	sessionID := sessionIDParam(c)
	// Deleting mutates the session's attachments, so use the strict owner scope:
	// a tenant admin may read an API-key session but must not remove attachments.
	if _, err := h.sessionService.GetOwnedSession(ctx, sessionID); err != nil {
		c.Error(apperrors.NewNotFoundError("Session not found"))
		return
	}
	tenantID := c.GetUint64(types.TenantIDContextKey.String())
	attachmentID := c.Param("attachment_id")
	if c.Query("draft") == "1" {
		drafts, err := h.temporaryDocuments.ListDrafts(ctx, tenantID, sessionID)
		if err != nil {
			_ = c.Error(apperrors.NewInternalServerError(err.Error()))
			return
		}
		isDraft := false
		for _, document := range drafts {
			if document.ID == attachmentID {
				isDraft = true
				break
			}
		}
		if !isDraft {
			c.Status(http.StatusNoContent)
			return
		}
	}
	if err := h.temporaryDocuments.Delete(ctx, tenantID, sessionID, attachmentID); err != nil {
		c.Error(apperrors.NewInternalServerError(err.Error()))
		return
	}
	c.Status(http.StatusNoContent)
}

func sessionIDParam(c *gin.Context) string {
	if value := c.Param("session_id"); value != "" {
		return value
	}
	return c.Param("id")
}

var supportedFileTypeAliases = map[string][]string{
	"doc":  {"docx", "wps"},
	"docx": {"doc", "wps"},
	"wps":  {"doc", "docx"},
	"xls":  {"xlsx"},
	"xlsx": {"xls"},
	"jpg":  {"jpeg", "png"},
	"jpeg": {"jpg", "png"},
	"png":  {"jpg", "jpeg"},
}

func containsFileType(supported []string, ext string) bool {
	for _, item := range supported {
		norm := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(item)), ".")
		if norm == ext {
			return true
		}
		for _, alias := range supportedFileTypeAliases[norm] {
			if alias == ext {
				return true
			}
		}
	}
	return false
}

// isAudioExtension reports whether ext is transcribed by ASR rather than
// parsed. It delegates to docparser so the upload gate and the parse worker
// agree on the set: the gate used to accept .aac (and enable ASR for it) while
// docparser.IsAudioFormat, which the worker checks, did not.
func isAudioExtension(ext string) bool {
	return docparser.IsAudioFormat(ext)
}
