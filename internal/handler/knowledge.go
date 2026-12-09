package handler

import (
	"context"
	"encoding/json"
	goerrors "errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/filetransport"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/tracing/langfuse"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/internal/utils"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
	"github.com/hibiken/asynq"
)

// KnowledgeHandler processes HTTP requests related to knowledge resources
type KnowledgeHandler struct {
	cfg               *config.Config
	kgService         interfaces.KnowledgeService
	kbService         interfaces.KnowledgeBaseService
	kbShareService    interfaces.KBShareService
	agentShareService interfaces.AgentShareService
	chunkService      interfaces.ChunkService
	systemSettingSvc  interfaces.SystemSettingService
	userSvc           interfaces.UserService
	asynqClient       interfaces.TaskEnqueuer
	spanRepo          repository.KnowledgeSpanRepository
	backlog           backlogProbe
}

// backlogProbe tells a backlogged document (work still queued) from a stuck
// one; HousekeepingService implements it with the sweep's own probes.
type backlogProbe interface {
	QueuedWork(ctx context.Context, ids []string) (map[string]bool, error)
}

// stallHintAfter is how long an in-flight row may go without progress before
// it gets a stall verdict; keep in step with PROCESSING_STALL_THRESHOLD_MS in
// the frontend.
const stallHintAfter = 20 * time.Minute

// maxKnowledgeIDFilter caps how many source documents one gallery request may
// restrict itself to via the knowledge_ids query parameter.
const maxKnowledgeIDFilter = 50

// maxKnowledgeIDFilterBody is the same cap for the POST /images body variant:
// without URL length limits a generous guard against abuse is enough.
const maxKnowledgeIDFilterBody = 1000

// stallVerdicts probes ids (all quiet past stallHintAfter) and returns each
// one's StallState. Nil when the probe is unavailable or failed: an unknown
// row gets no verdict rather than being called stuck.
func (h *KnowledgeHandler) stallVerdicts(ctx context.Context, ids []string) map[string]string {
	if h.backlog == nil || len(ids) == 0 {
		return nil
	}
	queued, err := h.backlog.QueuedWork(ctx, ids)
	if err != nil {
		logger.Warnf(ctx, "backlog probe failed: %v", err)
		return nil
	}
	out := make(map[string]string, len(ids))
	for _, id := range ids {
		out[id] = types.StallStateStalled
		if queued[id] {
			out[id] = types.StallStateQueued
		}
	}
	return out
}

// NewKnowledgeHandler creates a new knowledge handler instance
func NewKnowledgeHandler(
	cfg *config.Config,
	kgService interfaces.KnowledgeService,
	kbService interfaces.KnowledgeBaseService,
	kbShareService interfaces.KBShareService,
	agentShareService interfaces.AgentShareService,
	chunkService interfaces.ChunkService,
	systemSettingSvc interfaces.SystemSettingService,
	userSvc interfaces.UserService,
	asynqClient interfaces.TaskEnqueuer,
	spanRepo repository.KnowledgeSpanRepository,
	housekeeping *service.HousekeepingService,
) *KnowledgeHandler {
	var backlog backlogProbe
	if housekeeping != nil {
		backlog = housekeeping
	}
	return &KnowledgeHandler{
		backlog:           backlog,
		cfg:               cfg,
		kgService:         kgService,
		kbService:         kbService,
		kbShareService:    kbShareService,
		agentShareService: agentShareService,
		chunkService:      chunkService,
		systemSettingSvc:  systemSettingSvc,
		userSvc:           userSvc,
		asynqClient:       asynqClient,
		spanRepo:          spanRepo,
	}
}

// requireKBOwnershipOrAdmin enforces the same "KB creator OR Admin+" matrix
// used by OwnedKBOrAdmin for routes whose KB id comes from the request body.
func (h *KnowledgeHandler) requireKBOwnershipOrAdmin(c *gin.Context, kbID string) error {
	evalErr := middleware.EvaluateOwnershipOrRole(
		c.Request.Context(),
		h.cfg,
		types.TenantRoleAdmin,
		func() (string, error) { return resolveKBCreatorByKBID(c, h.kbService, kbID) },
	)
	if evalErr == nil {
		return nil
	}
	if goerrors.Is(evalErr, middleware.ErrResourceNotFound) {
		return errors.NewNotFoundError("knowledge base not found")
	}
	if goerrors.Is(evalErr, middleware.ErrOwnershipForbidden) {
		return errors.NewForbiddenError("No permission to operate on this knowledge base")
	}
	logger.ErrorWithFields(c.Request.Context(), evalErr, map[string]interface{}{
		"kb_id": secutils.SanitizeForLog(kbID),
	})
	return errors.NewInternalServerError("cannot verify knowledge base ownership")
}

// validateKnowledgeBaseAccess validates access permissions to a knowledge base
// using the ":id" URL path parameter. It delegates to validateKnowledgeBaseAccessWithKBID.
func (h *KnowledgeHandler) validateKnowledgeBaseAccess(c *gin.Context) (*types.KnowledgeBase, string, uint64, types.OrgMemberRole, error) {
	kbID := secutils.SanitizeForLog(c.Param("id"))
	return h.validateKnowledgeBaseAccessWithKBID(c, kbID)
}

// validateKnowledgeBaseAccessWithKBID validates access to the given knowledge base ID (e.g. from query or body).
// Enforces per-API-key KB scope before tenant/share/agent resolution.
// Returns the knowledge base, kbID, effective tenant ID, permission, and error.
func (h *KnowledgeHandler) validateKnowledgeBaseAccessWithKBID(
	c *gin.Context,
	kbID string,
) (*types.KnowledgeBase, string, uint64, types.OrgMemberRole, error) {
	kbID = secutils.SanitizeForLog(kbID)
	grant, err := resolveHandlerKBAccess(c, kbID, h.kbService, h.kbShareService, h.agentShareService)
	if err != nil {
		return nil, kbID, 0, "", err
	}
	return grant.KnowledgeBase, kbID, grant.EffectiveTenantID, grant.Permission, nil
}

func (h *KnowledgeHandler) validateKnowledgeBaseWriteAccessWithKBID(
	c *gin.Context,
	kbID string,
) (*types.KnowledgeBase, string, uint64, types.OrgMemberRole, error) {
	grant, err := resolveHandlerKBAccessFor(
		c,
		kbID,
		h.kbService,
		h.kbShareService,
		h.agentShareService,
		types.OrgRoleEditor,
	)
	if err != nil {
		return nil, kbID, 0, "", err
	}
	if grant.MemberScoped && grant.Permission != types.OrgRoleAdmin {
		return nil, kbID, 0, "", errors.NewForbiddenError("Member shares do not permit this operation")
	}
	if err := access.RequireKBWrite(grant.Context(c.Request.Context()), grant.KnowledgeBase); err != nil {
		return nil, kbID, 0, "", kbAccessHTTPError(err)
	}
	return grant.KnowledgeBase, kbID, grant.EffectiveTenantID, grant.Permission, nil
}

func (h *KnowledgeHandler) admitKnowledgeCreation(c *gin.Context) (context.Context, string, error) {
	ctx := c.Request.Context()
	kbID := secutils.SanitizeForLog(c.Param("id"))
	grant, err := resolveHandlerKBAccessFor(c, kbID, h.kbService, h.kbShareService, h.agentShareService, types.OrgRoleEditor)
	if err != nil {
		return ctx, kbID, err
	}
	ctx = grant.Context(ctx)
	if err := access.RequireKBWrite(ctx, grant.KnowledgeBase); err != nil {
		return ctx, kbID, kbAccessHTTPError(err)
	}
	return ctx, kbID, nil
}

// resolveKnowledgeAndValidateKBAccess resolves a document and checks its parent
// KB using the same policy as KB routes. The persisted document supplies the KB
// and owner reference, so unguarded callers do not need an additional KB lookup.
func (h *KnowledgeHandler) resolveKnowledgeAndValidateKBAccess(
	c *gin.Context,
	knowledgeID string,
	requiredPermission types.OrgMemberRole,
) (*types.Knowledge, context.Context, error) {
	return h.resolveKnowledgeOperation(c, knowledgeID, requiredPermission, false)
}

func (h *KnowledgeHandler) resolveKnowledgeForDocumentWrite(c *gin.Context, knowledgeID string) (context.Context, error) {
	_, ctx, err := h.resolveDocumentWriteOperation(c, knowledgeID)
	return ctx, err
}

func (h *KnowledgeHandler) resolveDocumentWriteOperation(c *gin.Context, knowledgeID string) (*types.Knowledge, context.Context, error) {
	document, ctx, err := h.resolveKnowledgeOperation(c, knowledgeID, types.OrgRoleEditor, true)
	if err != nil {
		return nil, ctx, err
	}
	if tenant, ok := types.TenantInfoFromContext(ctx); ok && tenant != nil && tenant.ID == document.TenantID {
		return document, ctx, nil
	}
	scoper, ok := h.kgService.(interface {
		WithDocumentWriteTenantInfo(context.Context, *types.KnowledgeBase) (context.Context, error)
	})
	if !ok {
		return nil, ctx, errors.NewServiceUnavailableError("Cannot load the knowledge base workspace")
	}
	ctx, err = scoper.WithDocumentWriteTenantInfo(ctx, &types.KnowledgeBase{
		ID: document.KnowledgeBaseID, TenantID: document.TenantID,
	})
	return document, ctx, err
}

func (h *KnowledgeHandler) resolveKnowledgeOperation(
	c *gin.Context,
	knowledgeID string,
	requiredPermission types.OrgMemberRole,
	allowMemberDocumentWrite bool,
) (*types.Knowledge, context.Context, error) {
	ctx := c.Request.Context()
	request := middleware.KBAccessRequest(c)
	if request.Caller.TenantID == 0 {
		return nil, ctx, errors.NewUnauthorizedError("Unauthorized")
	}
	knowledge, err := h.kgService.GetKnowledgeByIDOnly(ctx, knowledgeID)
	if err != nil || knowledge == nil {
		return nil, ctx, errors.NewNotFoundError("Knowledge not found")
	}
	if err := requireTenantAPIKeyKnowledgeBase(ctx, knowledge.KnowledgeBaseID); err != nil {
		return nil, ctx, err
	}
	grant, found := resolvedKBAccess(c, knowledge.KnowledgeBaseID, requiredPermission)
	if !found {
		kb := &types.KnowledgeBase{ID: knowledge.KnowledgeBaseID, TenantID: knowledge.TenantID}
		grant, err = access.ResolveKB(ctx, request, kb, requiredPermission, h.kbShareService, h.agentShareService)
		if goerrors.Is(err, access.ErrForbidden) {
			return nil, ctx, errors.NewForbiddenError("Permission denied to access this knowledge")
		}
		if err != nil {
			return nil, ctx, kbAccessHTTPError(err)
		}
	}
	if grant.EffectiveTenantID != knowledge.TenantID ||
		(grant.MemberScoped && grant.Permission != types.OrgRoleAdmin &&
			requiredPermission != types.OrgRoleViewer && !allowMemberDocumentWrite) {
		return nil, ctx, errors.NewForbiddenError("Permission denied to access this knowledge")
	}
	return knowledge, grant.Context(ctx), nil
}

// handleDuplicateKnowledgeError handles cases where duplicate knowledge is detected
// Returns true if the error was a duplicate error and was handled, false otherwise
func (h *KnowledgeHandler) handleDuplicateKnowledgeError(c *gin.Context,
	err error, knowledge *types.Knowledge, duplicateType string,
) bool {
	if dupErr, ok := err.(*types.DuplicateKnowledgeError); ok {
		ctx := c.Request.Context()
		logger.Warnf(ctx, "Detected duplicate %s: %s", duplicateType, secutils.SanitizeForLog(dupErr.Error()))
		c.JSON(http.StatusConflict, gin.H{
			"success": false,
			"message": dupErr.Error(),
			"data":    knowledge, // knowledge contains the existing document
			"code":    fmt.Sprintf("duplicate_%s", duplicateType),
		})
		return true
	}
	return false
}

// enqueueKnowledgeListDelete enqueues an async batch-delete task for the
// given knowledge IDs and returns the asynq task ID.
func (h *KnowledgeHandler) enqueueKnowledgeListDelete(
	ctx context.Context, tenantID uint64, kbID string, ids []string,
) (string, error) {
	payload := types.KnowledgeListDeletePayload{
		KnowledgeBaseID: kbID,
		TenantID:        tenantID,
		KnowledgeIDs:    ids,
		Initiator:       types.TaskInitiatorFromContext(ctx),
		Language:        types.LanguageFromContextOrDefault(ctx),
	}
	langfuse.InjectTracing(ctx, &payload)
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("marshal payload: %w", err)
	}
	task := asynq.NewTask(types.TypeKnowledgeListDelete, payloadBytes,
		asynq.Queue(types.QueueMaintenance), asynq.MaxRetry(3), asynq.Timeout(2*time.Hour))
	info, err := h.asynqClient.Enqueue(task)
	if err != nil {
		return "", fmt.Errorf("enqueue task: %w", err)
	}
	return info.ID, nil
}

// enqueueKnowledgeListReparse enqueues an async batch-reparse task for the
// given knowledge IDs and returns the asynq task ID.
func (h *KnowledgeHandler) enqueueKnowledgeListReparse(
	ctx context.Context, tenantID uint64, kbID string, ids []string, processConfig *types.KnowledgeProcessOverrides,
) (string, error) {
	payload := types.KnowledgeListReparsePayload{
		KnowledgeBaseID: kbID,
		TenantID:        tenantID,
		KnowledgeIDs:    ids,
		ProcessConfig:   processConfig,
		Initiator:       types.TaskInitiatorFromContext(ctx),
		Language:        types.LanguageFromContextOrDefault(ctx),
	}
	langfuse.InjectTracing(ctx, &payload)
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("marshal payload: %w", err)
	}
	task := asynq.NewTask(types.TypeKnowledgeListReparse, payloadBytes,
		asynq.Queue(types.QueueMaintenance), asynq.MaxRetry(3), asynq.Timeout(time.Hour))
	info, err := h.asynqClient.Enqueue(task)
	if err != nil {
		return "", fmt.Errorf("enqueue task: %w", err)
	}
	return info.ID, nil
}

// enqueueKnowledgeListReembed enqueues an async re-embed task for the given
// knowledge IDs and returns the asynq task ID.
func (h *KnowledgeHandler) enqueueKnowledgeListReembed(
	ctx context.Context, tenantID uint64, kbID string, ids []string,
) (string, error) {
	payload := types.KnowledgeListReembedPayload{
		KnowledgeBaseID: kbID,
		TenantID:        tenantID,
		KnowledgeIDs:    ids,
		Initiator:       types.TaskInitiatorFromContext(ctx),
	}
	langfuse.InjectTracing(ctx, &payload)
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("marshal payload: %w", err)
	}
	task := asynq.NewTask(types.TypeKnowledgeListReembed, payloadBytes,
		asynq.Queue(types.QueueMaintenance), asynq.MaxRetry(3), asynq.Timeout(time.Hour))
	info, err := h.asynqClient.Enqueue(task)
	if err != nil {
		return "", fmt.Errorf("enqueue task: %w", err)
	}
	return info.ID, nil
}

// rebuildIndexMode reads the optional rebuild-index body. An empty body keeps
// the reparse behaviour existing callers rely on.
func rebuildIndexMode(c *gin.Context) (string, error) {
	var req RebuildIndexRequest
	if err := c.ShouldBindJSON(&req); err != nil && !goerrors.Is(err, io.EOF) {
		return "", errors.NewBadRequestError("invalid request body")
	}
	switch mode := strings.TrimSpace(req.Mode); mode {
	case "", types.RebuildIndexModeReparse:
		return types.RebuildIndexModeReparse, nil
	case types.RebuildIndexModeReembed:
		return mode, nil
	default:
		return "", errors.NewBadRequestError("mode must be reparse or reembed")
	}
}

// CreateKnowledgeFromFile godoc
// @Summary      从文件创建知识
// @Description  上传文件并创建知识条目
// @Tags         知识管理
// @Accept       multipart/form-data
// @Produce      json
// @Param        id                path      string  true   "知识库ID"
// @Param        file              formData  file    true   "上传的文件"
// @Param        fileName          formData  string  false  "自定义文件名"
// @Param        metadata          formData  string  false  "元数据JSON"
// @Param        enable_multimodel formData  bool    false  "启用多模态处理"
// @Param        tag_ids       formData  string  false  "分类ID列表，逗号分隔"
// @Param        process_config    formData  string  false  "处理配置JSON（KnowledgeProcessOverrides）"
// @Success      200               {object}  handler.DataResponse{data=types.Knowledge}  "创建的知识"
// @Failure      400               {object}  errors.AppError         "请求参数错误"
// @Failure      409               {object}  map[string]interface{}  "文件重复"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /knowledge-bases/{id}/knowledge/file [post]
func (h *KnowledgeHandler) CreateKnowledgeFromFile(c *gin.Context) {
	ctx := c.Request.Context()
	logger.Info(ctx, "Start creating knowledge from file")

	ctx, kbID, err := h.admitKnowledgeCreation(c)
	if err != nil {
		c.Error(err)
		return
	}

	// Validate file size — read MAX_FILE_SIZE_MB env (50MB default).
	// Deliberately not a runtime system_setting; see filesize.go for the
	// rationale (nginx / docreader / browser bundle all cache this at
	// container startup, so a UI knob would silently mismatch).
	maxSizeMB := utils.GetMaxFileSizeMB()
	maxSize := maxSizeMB * 1024 * 1024
	// Capped before the multipart parse, not after: FormFile buffers the whole
	// body first, so the size check below only ever sees an upload we already
	// accepted. nginx location /api/ still enforces MAX_FILE_SIZE; this is the
	// same cap for requests that reach the app without that proxy.
	limitUploadBody(c, maxSize)

	// Get the uploaded file
	file, err := c.FormFile("file")
	if err != nil {
		if isRequestBodyTooLarge(err) {
			logger.Error(ctx, "File size too large")
			c.Error(errors.NewBadRequestError(fmt.Sprintf("文件大小不能超过%dMB", maxSizeMB)))
			return
		}
		logger.Error(ctx, "File upload failed", err)
		c.Error(errors.NewBadRequestError("File upload failed").WithDetails(err.Error()))
		return
	}
	if file.Size == 0 {
		c.Error(errors.NewBadRequestError("文件为空，请选择包含内容的文件"))
		return
	}
	if file.Size > maxSize {
		logger.Error(ctx, "File size too large")
		c.Error(errors.NewBadRequestError(fmt.Sprintf("文件大小不能超过%dMB", maxSizeMB)))
		return
	}
	if filepath.Separator == '\\' {
		file.Filename = recoverWindowsMultipartFilename(file)
	}

	// Get custom filename if provided (for folder uploads with path)
	customFileName := c.PostForm("fileName")
	customFileName = secutils.SanitizeForLog(customFileName)
	displayFileName := file.Filename
	displayFileName = secutils.SanitizeForLog(displayFileName)
	if customFileName != "" {
		displayFileName = customFileName
		logger.Infof(ctx, "Using custom filename: %s (original: %s)", customFileName, displayFileName)
	}

	logger.Infof(ctx, "File upload successful, filename: %s, size: %.2f KB", displayFileName, float64(file.Size)/1024)
	logger.Infof(ctx, "Creating knowledge, knowledge base ID: %s, filename: %s", kbID, displayFileName)

	// Parse metadata if provided
	var metadata map[string]string
	metadataStr := c.PostForm("metadata")
	if metadataStr != "" {
		if err := json.Unmarshal([]byte(metadataStr), &metadata); err != nil {
			logger.Error(ctx, "Failed to parse metadata", err)
			c.Error(errors.NewBadRequestError("Invalid metadata format").WithDetails(err.Error()))
			return
		}
		logger.Infof(ctx, "Received file metadata: %s", secutils.SanitizeForLog(fmt.Sprintf("%v", metadata)))
	}

	enableMultimodelForm := c.PostForm("enable_multimodel")
	var enableMultimodel *bool
	if enableMultimodelForm != "" {
		parseBool, err := strconv.ParseBool(enableMultimodelForm)
		if err != nil {
			logger.Error(ctx, "Failed to parse enable_multimodel", err)
			c.Error(errors.NewBadRequestError("Invalid enable_multimodel format").WithDetails(err.Error()))
			return
		}
		enableMultimodel = &parseBool
	}

	var processOverrides *types.KnowledgeProcessOverrides
	if raw := c.PostForm("process_config"); raw != "" {
		processOverrides = &types.KnowledgeProcessOverrides{}
		if err := json.Unmarshal([]byte(raw), processOverrides); err != nil {
			logger.Error(ctx, "Failed to parse process_config", err)
			c.Error(errors.NewBadRequestError("Invalid process_config format").WithDetails(err.Error()))
			return
		}
	}
	if enableMultimodel != nil && (processOverrides == nil || processOverrides.EnableMultimodel == nil) {
		if processOverrides == nil {
			processOverrides = &types.KnowledgeProcessOverrides{EnableMultimodel: enableMultimodel}
		} else {
			processOverrides.EnableMultimodel = enableMultimodel
		}
	}

	// 获取分类ID列表（如果提供），逗号分隔，用于知识多标签分类管理
	tagIDs := parseCommaSeparatedTagIDs(c.PostForm("tag_ids"))

	channel := c.PostForm("channel")

	// Reject malformed .json at the HTTP boundary so users get 400 immediately.
	// Kept out of CreateKnowledgeFromFile so datasource sync / IM keep creating
	// a knowledge row that fails in async parse instead of vanishing.
	jsonCheckName := file.Filename
	if customFileName != "" {
		if _, base := types.SplitKnowledgeRelativePath(customFileName); base != "" {
			jsonCheckName = base
		}
	}
	if err := service.ValidateJSONUploadContent(jsonCheckName, file); err != nil {
		logger.Errorf(ctx, "Invalid JSON upload content for %s: %v", jsonCheckName, err)
		_ = c.Error(err)
		return
	}

	// Create knowledge entry from the file
	knowledge, err := h.kgService.CreateKnowledgeFromFile(ctx, kbID, file, metadata, enableMultimodel, customFileName, tagIDs, channel, processOverrides)
	// Check for duplicate knowledge error
	if err != nil {
		if h.handleDuplicateKnowledgeError(c, err, knowledge, "file") {
			return
		}
		if goerrors.Is(err, types.ErrCaptureUploadIDConflict) {
			c.Error(errors.NewConflictError(err.Error()))
			return
		}
		if goerrors.Is(err, service.ErrInvalidFileType) {
			c.Error(errors.NewBadRequestError(err.Error()))
			return
		}
		if appErr, ok := errors.IsAppError(err); ok {
			c.Error(appErr)
			return
		}
		logger.ErrorWithFields(ctx, err, nil)
		c.Error(errors.NewInternalServerError(err.Error()))
		return
	}

	logger.Infof(
		ctx,
		"Knowledge created successfully, ID: %s, title: %s",
		secutils.SanitizeForLog(knowledge.ID),
		secutils.SanitizeForLog(knowledge.Title),
	)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    knowledge,
	})
}

// CreateKnowledgeFromURLRequest is the body of the URL import endpoint.
type CreateKnowledgeFromURLRequest struct {
	// Page or file URL to import.
	URL              string `json:"url" binding:"required" extensions:"x-agent"`
	FileName         string `json:"file_name"`
	FileType         string `json:"file_type"`
	EnableMultimodel *bool  `json:"enable_multimodel"`
	// Title of the document; defaults to the fetched one.
	Title           string                           `json:"title" extensions:"x-agent"`
	TagIDs          []string                         `json:"tag_ids"`
	Channel         string                           `json:"channel"`
	ProcessConfig   *types.KnowledgeProcessOverrides `json:"process_config"`
	CaptureUploadID string                           `json:"capture_upload_id,omitempty"`
}

// CreateKnowledgeFromURL godoc
// @Summary      从URL创建知识
// @Description  从指定URL抓取内容并创建知识条目。当提供 file_name/file_type 或 URL 路径含已知文件扩展名时，自动切换为文件下载模式
// @Tags         知识管理
// @Accept       json
// @Produce      json
// @Param        id       path      string  true  "知识库ID"  extensions(x-agent=knowledge_base_id)
// @Param        request  body      CreateKnowledgeFromURLRequest  true  "URL请求"
// @Success      201      {object}  handler.DataResponse{data=types.Knowledge}  "创建的知识"
// @Failure      400      {object}  errors.AppError         "请求参数错误"
// @Failure      409      {object}  map[string]interface{}  "URL重复"
// @Security     Bearer
// @Security     ApiKeyAuth
// @x-agent      {"id":"knowledge.create_from_url","risk":"write","target":"knowledge_base.get","label":"name"}
// @x-agent-hint "Imports a user-provided public web page or file URL as a source document; ingests asynchronously. Check knowledge.get_parse_progress."
// @Router       /knowledge-bases/{id}/knowledge/url [post]
func (h *KnowledgeHandler) CreateKnowledgeFromURL(c *gin.Context) {
	ctx := c.Request.Context()
	logger.Info(ctx, "Start creating knowledge from URL")

	ctx, kbID, err := h.admitKnowledgeCreation(c)
	if err != nil {
		c.Error(err)
		return
	}

	// Parse URL from request body
	var req CreateKnowledgeFromURLRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		logger.Error(ctx, "Failed to parse URL request", err)
		c.Error(errors.NewBadRequestError(err.Error()))
		return
	}
	if req.CaptureUploadID != "" {
		if !types.ValidCaptureUploadID(req.CaptureUploadID) {
			_ = c.Error(errors.NewBadRequestError("invalid capture_upload_id"))
			return
		}
		if types.CaptureUploadUserID(ctx) == "" {
			_ = c.Error(errors.NewForbiddenError("请使用登录账户保存资料回执"))
			return
		}
		ctx = types.WithCaptureUploadID(ctx, req.CaptureUploadID)
	}

	logger.Infof(ctx, "Received URL request: %s, file_name: %s, file_type: %s",
		secutils.SanitizeForLog(req.URL),
		secutils.SanitizeForLog(req.FileName),
		secutils.SanitizeForLog(req.FileType),
	)

	// SSRF validation for user-supplied URL
	if err := secutils.ValidateURLForSSRF(req.URL); err != nil {
		logger.Warnf(ctx, "SSRF validation failed for knowledge URL: %v", err)
		c.Error(errors.NewBadRequestError(secutils.FormatSSRFError("URL", req.URL, err)))
		return
	}

	logger.Infof(ctx,
		"Creating knowledge from URL, knowledge base ID: %s, URL: %s",
		secutils.SanitizeForLog(kbID),
		secutils.SanitizeForLog(req.URL),
	)

	// Create knowledge entry from the URL
	knowledge, err := h.kgService.CreateKnowledgeFromURL(
		ctx, kbID, req.URL, req.FileName, req.FileType, req.EnableMultimodel, req.Title, req.TagIDs, req.Channel, req.ProcessConfig,
	)
	// Check for duplicate knowledge error
	if err != nil {
		if h.handleDuplicateKnowledgeError(c, err, knowledge, "url") {
			return
		}
		if goerrors.Is(err, types.ErrCaptureUploadIDConflict) {
			_ = c.Error(errors.NewConflictError(err.Error()))
			return
		}
		if appErr, ok := errors.IsAppError(err); ok {
			c.Error(appErr)
			return
		}
		logger.ErrorWithFields(ctx, err, nil)
		c.Error(errors.NewInternalServerError(err.Error()))
		return
	}

	logger.Infof(
		ctx,
		"Knowledge created successfully from URL, ID: %s, title: %s",
		secutils.SanitizeForLog(knowledge.ID),
		secutils.SanitizeForLog(knowledge.Title),
	)
	c.JSON(http.StatusCreated, gin.H{
		"success": true,
		"data":    knowledge,
	})
}

// CreateManualKnowledge godoc
// @Summary      手工创建知识
// @Description  手工录入Markdown格式的知识内容
// @Tags         知识管理
// @Accept       json
// @Produce      json
// @Param        id       path      string                       true  "知识库ID"  extensions(x-agent=knowledge_base_id)
// @Param        request  body      types.ManualKnowledgePayload true  "手工知识内容"
// @Success      200      {object}  handler.DataResponse{data=types.Knowledge}       "创建的知识"
// @Failure      400      {object}  errors.AppError              "请求参数错误"
// @Failure      409      {object}  errors.AppError              "这次保存已有入库回执"
// @Security     Bearer
// @Security     ApiKeyAuth
// @x-agent      {"id":"knowledge.create_manual","risk":"write","target":"knowledge_base.get","label":"name"}
// @x-agent-hint "Creates a source document from complete Markdown. Set status publish to start asynchronous ingestion; omitted status defaults to draft without indexing. Use draft only when requested. Check knowledge.get_parse_progress."
// @Router       /knowledge-bases/{id}/knowledge/manual [post]
func (h *KnowledgeHandler) CreateManualKnowledge(c *gin.Context) {
	ctx := c.Request.Context()
	logger.Info(ctx, "Start creating manual knowledge")

	ctx, kbID, err := h.admitKnowledgeCreation(c)
	if err != nil {
		c.Error(err)
		return
	}

	var req types.ManualKnowledgePayload
	if err := c.ShouldBindJSON(&req); err != nil {
		logger.Error(ctx, "Failed to parse manual knowledge request", err)
		c.Error(errors.NewBadRequestError(err.Error()))
		return
	}

	knowledge, err := h.kgService.CreateKnowledgeFromManual(ctx, kbID, &req, req.Channel)
	if err != nil {
		if appErr, ok := errors.IsAppError(err); ok {
			c.Error(appErr)
			return
		}
		logger.ErrorWithFields(ctx, err, map[string]interface{}{
			"kb_id": kbID,
		})
		c.Error(errors.NewInternalServerError(err.Error()))
		return
	}

	logger.Infof(ctx, "Manual knowledge created successfully, knowledge ID: %s",
		secutils.SanitizeForLog(knowledge.ID))
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    knowledge,
	})
}

// GetKnowledge godoc
// @Summary      获取知识详情
// @Description  根据ID获取知识条目详情
// @Tags         知识管理
// @Accept       json
// @Produce      json
// @Param        id   path      string  true  "知识ID"  extensions(x-agent=knowledge_id)
// @Success      200  {object}  handler.DataResponse{data=types.Knowledge}  "知识详情"
// @Failure      400  {object}  errors.AppError                             "请求参数错误"
// @Failure      403  {object}  errors.AppError                             "无权访问所属知识库"
// @Failure      404  {object}  errors.AppError                             "知识不存在"
// @Security     Bearer
// @Security     ApiKeyAuth
// @x-agent      {"id":"knowledge.get","risk":"read"}
// @Router       /knowledge/{id} [get]
func (h *KnowledgeHandler) GetKnowledge(c *gin.Context) {
	ctx := c.Request.Context()

	logger.Info(ctx, "Start retrieving knowledge")

	id := secutils.SanitizeForLog(c.Param("id"))
	if id == "" {
		logger.Error(ctx, "Knowledge ID is empty")
		c.Error(errors.NewBadRequestError("Knowledge ID cannot be empty"))
		return
	}

	// Resolve knowledge and validate KB access (at least viewer)
	knowledge, effCtx, err := h.resolveKnowledgeAndValidateKBAccess(c, id, types.OrgRoleViewer)
	if err != nil {
		c.Error(err)
		return
	}

	// Re-fetch with tenant-scoped service so tags and other joined fields are populated.
	if knowledge, err = h.kgService.GetKnowledgeByID(effCtx, id); err != nil {
		logger.ErrorWithFields(ctx, err, nil)
		c.Error(errors.NewNotFoundError("Knowledge not found"))
		return
	}

	logger.Infof(ctx, "Knowledge retrieved successfully, ID: %s, title: %s",
		secutils.SanitizeForLog(knowledge.ID), secutils.SanitizeForLog(knowledge.Title))
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    knowledge,
	})
}

// GetKnowledgeSpans godoc
// @Summary      获取知识文档解析的 Span 树（含历史尝试）
// @Description  返回该知识在解析流水线的 trace tree（root → stage → subspan）：每段状态、耗时、input/output、错误码、langfuse_trace_id。支持 ?attempt=N 查看历史尝试；不传则返回最新尝试。前端用于渲染时间线 + 多模态/embedding 子节点 + 一键跳转 Langfuse。
// @Tags         知识管理
// @Accept       json
// @Produce      json
// @Param        id        path   string  true   "知识ID"  extensions(x-agent=knowledge_id)
// @Param        attempt   query  int     false  "指定尝试号；省略或非正数=最新"  minimum(1)
// @Success      200       {object}  handler.DataResponse{data=handler.KnowledgeSpansData}
// @Failure      403       {object}  errors.AppError  "无权访问所属知识库"
// @Failure      404       {object}  errors.AppError  "知识不存在"
// @Security     Bearer
// @Security     ApiKeyAuth
// @x-agent      {"id":"knowledge.get_parse_progress","risk":"read"}
// @x-agent-hint "Use when a document is stuck or failed: tells a stalled parse from a running one, names the failed stage."
// @Router       /knowledge/{id}/spans [get]
// /knowledge/{id}/stages is registered as a pure alias of this handler
// (issue #1909). It is deliberately NOT annotated as a second @Router:
// swag would copy the x-agent block above onto the alias path, and the
// agent operations catalog enforces global uniqueness of operation IDs,
// so annotating it would make server startup fail with
// operation "knowledge.get_parse_progress" declared twice.
//
// Always returns the canonical 5-stage timeline; missing stage rows are
// synthesized as "pending" so the frontend timeline always renders five
// segments. Subspans (multimodal.image[i], generation.*) ride along under
// each stage as children when present.
func (h *KnowledgeHandler) GetKnowledgeSpans(c *gin.Context) {
	ctx := c.Request.Context()

	id := secutils.SanitizeForLog(c.Param("id"))
	if id == "" {
		c.Error(errors.NewBadRequestError("Knowledge ID cannot be empty"))
		return
	}

	knowledge, _, err := h.resolveKnowledgeAndValidateKBAccess(c, id, types.OrgRoleViewer)
	if err != nil {
		c.Error(err)
		return
	}

	// Pick attempt: explicit ?attempt=N wins; otherwise pull the
	// latest attempt from the spans table. Lite-mode / fresh installs
	// with zero rows fall through to attempt=0, in which case we
	// return a placeholder tree (5 pending stages, no root, no
	// children) so the UI still renders.
	requestedAttempt := 0
	if v := strings.TrimSpace(c.Query("attempt")); v != "" {
		if n, perr := strconv.Atoi(v); perr == nil && n > 0 {
			requestedAttempt = n
		}
	}

	rows := []types.KnowledgeProcessingSpan{}
	currentAttempt := 0
	latestAttempt := 0
	if h.spanRepo != nil {
		latest, lerr := h.spanRepo.LatestAttempt(ctx, knowledge.ID)
		if lerr != nil {
			logger.Warnf(ctx, "spans LatestAttempt failed for %s: %v", knowledge.ID, lerr)
		} else {
			latestAttempt = latest
		}
		if requestedAttempt > 0 {
			currentAttempt = requestedAttempt
		} else {
			currentAttempt = latestAttempt
		}
		if currentAttempt > 0 {
			rows, err = h.spanRepo.ListByAttempt(ctx, knowledge.ID, currentAttempt)
			if err != nil {
				logger.Warnf(ctx, "spans ListByAttempt failed kid=%s attempt=%d: %v",
					knowledge.ID, currentAttempt, err)
				rows = nil
			}
		}
	}

	// Build tree: index by SpanID, then attach to parents. Stages
	// missing from the DB are synthesized as "pending" placeholders
	// under a synthetic (or real, if present) root so the timeline
	// always renders five segments. parse_status threads through so
	// pre-tracker historical knowledge (no rows but parse_status is
	// already terminal) renders as done/failed instead of pending —
	// otherwise legacy completed documents would forever look like
	// they're still waiting in the queue.
	tree, currentStageName, lastErr := buildSpanTree(knowledge.ID, currentAttempt, rows, knowledge.ParseStatus)

	resp := KnowledgeSpansData{
		KnowledgeID:    knowledge.ID,
		Attempt:        currentAttempt,
		LatestAttempt:  latestAttempt,
		ParseStatus:    knowledge.ParseStatus,
		CurrentAttempt: currentAttempt,
		CurrentStage:   currentStageName,
		Trace:          tree,
	}
	if isParseInFlight(knowledge.ParseStatus) {
		last := spansLastActivity(knowledge.UpdatedAt, rows)
		resp.LastActivityAt = &last
		if time.Since(last) >= stallHintAfter {
			resp.StallState = h.stallVerdicts(ctx, []string{knowledge.ID})[knowledge.ID]
		}
	}
	resp.LastError = knowledgeSpansLastError(
		currentAttempt,
		latestAttempt,
		knowledge.ParseStatus,
		knowledge.ErrorMessage,
		knowledge.UpdatedAt,
		lastErr,
	)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    resp,
	})
}

// KnowledgeSpansData is the data object of GET /knowledge/{id}/spans.
type KnowledgeSpansData struct {
	KnowledgeID string `json:"knowledge_id" extensions:"x-agent"`
	// Attempt is the attempt the trace describes; equals CurrentAttempt.
	Attempt        int    `json:"attempt" extensions:"x-agent"`
	LatestAttempt  int    `json:"latest_attempt" extensions:"x-agent"`
	ParseStatus    string `json:"parse_status" extensions:"x-agent"`
	CurrentAttempt int    `json:"current_attempt"`
	// CurrentStage is the stage running now, or the last one that ran.
	CurrentStage string              `json:"current_stage" extensions:"x-agent"`
	Trace        *types.SpanTreeNode `json:"trace"`
	// LastActivityAt is set while the parse is in flight.
	LastActivityAt *time.Time `json:"last_activity_at,omitempty" extensions:"x-agent"`
	// StallState is types.StallStateQueued or types.StallStateStalled when an
	// in-flight parse has gone quiet.
	StallState string              `json:"stall_state,omitempty" extensions:"x-agent"`
	LastError  *KnowledgeSpanError `json:"last_error,omitempty" extensions:"x-agent"`
}

// KnowledgeSpanError is the failure of a parse attempt. Name, ErrorCode and
// ErrorMessage repeat Stage, Code and Message for older clients.
type KnowledgeSpanError struct {
	Stage        string     `json:"stage" extensions:"x-agent=failed_stage"`
	Code         string     `json:"code" extensions:"x-agent=error_code"`
	Message      string     `json:"message" extensions:"x-agent=error_message"`
	Name         string     `json:"name"`
	ErrorCode    string     `json:"error_code"`
	ErrorMessage string     `json:"error_message"`
	FinishedAt   *time.Time `json:"finished_at"`
}

// knowledgeSpansLastError builds the last_error payload for GetKnowledgeSpans.
// Span failures win when present; otherwise a failed knowledge row without a
// matching span error (recovery / dead-letter paths) surfaces ErrorMessage.
func knowledgeSpansLastError(
	currentAttempt, latestAttempt int,
	parseStatus, knowledgeErrorMessage string,
	knowledgeUpdatedAt time.Time,
	spanFailure *types.KnowledgeProcessingSpan,
) *KnowledgeSpanError {
	if spanFailure != nil {
		return &KnowledgeSpanError{
			Stage:        spanFailure.Name,
			Code:         spanFailure.ErrorCode,
			Message:      spanFailure.ErrorMessage,
			Name:         spanFailure.Name,
			ErrorCode:    spanFailure.ErrorCode,
			ErrorMessage: spanFailure.ErrorMessage,
			FinishedAt:   spanFailure.FinishedAt,
		}
	}
	if currentAttempt != latestAttempt || parseStatus != types.ParseStatusFailed || knowledgeErrorMessage == "" {
		return nil
	}
	errorCode := "UNKNOWN"
	if strings.EqualFold(strings.TrimSpace(knowledgeErrorMessage),
		"Task interrupted due to application restart") {
		errorCode = "SERVER_RESTART"
	}
	return &KnowledgeSpanError{
		Stage:        "knowledge_processing",
		Code:         errorCode,
		Message:      knowledgeErrorMessage,
		Name:         "knowledge_processing",
		ErrorCode:    errorCode,
		ErrorMessage: knowledgeErrorMessage,
		FinishedAt:   &knowledgeUpdatedAt,
	}
}

// missingStageStatusFunc resolves a rowless stage against the real failure:
// earlier → skipped, downstream → cancelled, none → the parse_status fallback (#3452).
func missingStageStatusFunc(
	stageRowByName map[string]*types.KnowledgeProcessingSpan, fallback string,
) func(string) string {
	failedIdx := -1
	for i, name := range types.AllStages {
		if row, ok := stageRowByName[name]; ok && row.Status == types.SpanStatusFailed {
			failedIdx = i
			break
		}
	}
	if failedIdx < 0 {
		return func(string) string { return fallback }
	}

	// Redundant with canonical order today; keeps holding if stages are reordered.
	cancelled := map[string]bool{}
	var markDependents func(string)
	markDependents = func(stage string) {
		for candidate, upstreams := range types.StageDependencies {
			if cancelled[candidate] {
				continue
			}
			for _, up := range upstreams {
				if up == stage {
					cancelled[candidate] = true
					markDependents(candidate)
					break
				}
			}
		}
	}
	markDependents(types.AllStages[failedIdx])

	stageIdx := make(map[string]int, len(types.AllStages))
	for i, name := range types.AllStages {
		stageIdx[name] = i
	}
	return func(name string) string {
		if cancelled[name] || stageIdx[name] > failedIdx {
			return types.SpanStatusCancelled
		}
		return types.SpanStatusSkipped
	}
}

// buildSpanTree assembles a flat list of span rows into a parent-child
// tree rooted at the (knowledge, attempt)'s root span. Missing canonical
// stages are filled in with pending placeholders so the UI always renders
// the five timeline segments. Returns the root, the current_stage name
// (the running stage if any), and the most recent failed span if one
// exists.
//
// parseStatus is the knowledge.parse_status string. When the spans table
// has zero rows for this attempt (legacy data parsed before tracking, or
// a fresh knowledge before the pipeline starts), the placeholder status
// is inferred from parseStatus: completed → done, failed → failed,
// otherwise pending. Without this, every historical knowledge would
// render as "all 5 stages pending" forever despite having actually
// completed parsing.
func buildSpanTree(knowledgeID string, attempt int, rows []types.KnowledgeProcessingSpan, parseStatus string) (
	root *types.SpanTreeNode, currentStage string, lastFailure *types.KnowledgeProcessingSpan,
) {
	now := time.Now()
	// Build node lookup, identify root.
	nodes := make(map[string]*types.SpanTreeNode, len(rows))
	var rootRow *types.KnowledgeProcessingSpan
	stageRowByName := map[string]*types.KnowledgeProcessingSpan{}
	for i := range rows {
		r := rows[i]
		nodes[r.SpanID] = &types.SpanTreeNode{KnowledgeProcessingSpan: r}
		if r.Kind == types.SpanKindRoot && rootRow == nil {
			cp := r
			rootRow = &cp
		}
		if r.Kind == types.SpanKindStage {
			cp := r
			stageRowByName[r.Name] = &cp
		}
		if r.Status == types.SpanStatusRunning && r.Kind == types.SpanKindStage && currentStage == "" {
			currentStage = r.Name
		}
		// Housekeeping's TASK_STALLED marks where a stuck run stopped;
		// an older subtask failure must not hide it.
		if r.Status == types.SpanStatusFailed &&
			(lastFailure == nil || !isStallFailure(lastFailure) || isStallFailure(&r)) {
			cp := r
			lastFailure = &cp
		}
	}
	if currentStage == "" {
		currentStage = stageOfRunningSpan(rows)
	}

	// Pick the synthesized stage status from parse_status. Without this,
	// historical knowledge that completed before span tracking was wired
	// would render as "5 pending stages" forever — the rows simply
	// weren't recorded, but parse_status correctly reads "completed".
	// The synthesized stages don't carry duration/timing data; they
	// just communicate the inferred terminal state.
	syntheticStatus := types.SpanStatusPending
	switch parseStatus {
	case types.ParseStatusCompleted:
		syntheticStatus = types.SpanStatusDone
	case types.ParseStatusFailed:
		syntheticStatus = types.SpanStatusFailed
	case types.ParseStatusCancelled:
		syntheticStatus = types.SpanStatusCancelled
	}

	// Synthesize root if no rows came back so the API contract stays
	// stable (frontend always expects a `trace` object).
	if rootRow == nil {
		root = &types.SpanTreeNode{KnowledgeProcessingSpan: types.KnowledgeProcessingSpan{
			KnowledgeID: knowledgeID,
			Attempt:     attempt,
			SpanID:      "",
			Name:        "knowledge_processing",
			Kind:        types.SpanKindRoot,
			Status:      syntheticStatus,
			CreatedAt:   now,
			UpdatedAt:   now,
		}}
	} else {
		root = nodes[rootRow.SpanID]
	}

	// Link real children to their parents. Walk `rows` (not the
	// `nodes` map!) so the append order matches the repo's stable
	// `ORDER BY id ASC`. Iterating the map directly would give
	// callers a different child ordering on every request — Go map
	// iteration is intentionally randomised — and the UI would
	// flicker subspans into a different order on each refresh.
	for i := range rows {
		r := &rows[i]
		n := nodes[r.SpanID]
		if n == nil || n == root {
			continue
		}
		if r.ParentSpanID == "" {
			// Real top-level row with no parent and not the root
			// itself — attach to root so it doesn't dangle.
			root.Children = append(root.Children, n)
			continue
		}
		parent, ok := nodes[r.ParentSpanID]
		if !ok {
			// Unknown parent (orphan); attach to root.
			root.Children = append(root.Children, n)
			continue
		}
		parent.Children = append(parent.Children, n)
	}

	// Synthesize missing stage rows as children of root so the timeline
	// always shows 5 segments. Status mirrors the synthesized root —
	// pending while the pipeline is still running, done/failed for
	// historical knowledge whose terminal state we know but whose
	// per-stage timing was never recorded. Appended in AllStages order
	// so the canonical stage layout is deterministic regardless of
	// which rows are missing.
	missingStageStatus := missingStageStatusFunc(stageRowByName, syntheticStatus)
	for _, name := range types.AllStages {
		if _, ok := stageRowByName[name]; ok {
			continue
		}
		placeholder := types.KnowledgeProcessingSpan{
			KnowledgeID: knowledgeID,
			Attempt:     attempt,
			Name:        name,
			Kind:        types.SpanKindStage,
			Status:      missingStageStatus(name),
			CreatedAt:   now,
			UpdatedAt:   now,
		}
		root.Children = append(root.Children, &types.SpanTreeNode{KnowledgeProcessingSpan: placeholder})
	}

	return root, currentStage, lastFailure
}

// ListKnowledge godoc
// @Summary      获取知识列表
// @Description  获取知识库下的知识列表，支持分页和筛选
// @Tags         知识管理
// @Accept       json
// @Produce      json
// @Description  不传 parse_status 时不返回删除中（deleting）的文档。
// @Param        id         path      string  true   "知识库ID"  extensions(x-agent=knowledge_base_id)
// @Param        page       query     int     false  "页码"  minimum(1)  default(1)  extensions(x-agent,x-agent-maximum=10000)
// @Param        page_size  query     int     false  "每页数量"  minimum(1)  maximum(1000)  default(20)  extensions(x-agent,x-agent-maximum=50)
// @Param        tag_ids       query     string  false  "标签ID筛选，逗号分隔（OR语义）"  extensions(x-agent)
// @Param        keyword       query     string  false  "关键词搜索"  extensions(x-agent)
// @Param        file_type     query     string  false  "文件类型筛选"  extensions(x-agent)
// @Param        file_types    query     string  false  "逗号分隔的文件扩展名，匹配任意一项"  extensions(x-agent)
// @Param parse_status query string false "状态" Enums(pending,processing,finalizing,completed,failed,cancelled,deleting)  extensions(x-agent)
// @Param        source        query     string  false  "来源/渠道筛选 (web/api/feishu/notion/yuque/wechat/...，或 manual/url 按 type 过滤)"
// @Param        start_time    query     string  false  "更新时间起点，RFC3339 格式"
// @Param        end_time      query     string  false  "更新时间终点，RFC3339 格式"
// @Param        created_from   query   string  false  "添加时间起点，包含该时刻，RFC3339 格式"
// @Param        created_before query   string  false  "添加时间终点，不包含该时刻，RFC3339 格式"
// @Param        folder_path      query     string  false  "文件夹路径筛选，空字符串表示知识库根目录；不传该参数则不按文件夹过滤"  extensions(x-agent)
// @Param        folder_recursive query     bool    false  "为 true 时同时返回子文件夹内的文档"  extensions(x-agent)
// @Param        sort_by      query     string  false  "排序字段" Enums(created_at,updated_at,file_name,title) default(created_at)  extensions(x-agent)
// @Param        sort_order   query     string  false  "排序方向"  Enums(asc, desc)  default(desc)  extensions(x-agent)
// @Param        keyword_in_description query bool false "同时匹配资料摘要"
// @Param        capture_upload_id query string false "仅查找当前账户在此知识库中的指定上传回执"
// @Param        follow_capture_move query bool false "通过原库上传回执查找资料，资料已移库时检查当前所在库的权限"
// @Success      200        {object}  handler.PageResponse{data=[]types.Knowledge}  "知识列表"
// @Failure      400        {object}  errors.AppError                               "请求参数错误"
// @Failure      403        {object}  errors.AppError                               "无权访问知识库"
// @Security     Bearer
// @Security     ApiKeyAuth
// @x-agent      {"id":"knowledge.list","risk":"read"}
// @x-agent-hint "Use parse_status=failed to find documents that failed to parse; meta.total counts every match."
// @Router       /knowledge-bases/{id}/knowledge [get]
func (h *KnowledgeHandler) ListKnowledge(c *gin.Context) {
	ctx := c.Request.Context()

	logger.Info(ctx, "Start retrieving knowledge list")

	// Validate access to the knowledge base (read access - any permission level)
	_, kbID, effectiveTenantID, _, err := h.validateKnowledgeBaseAccess(c)
	if err != nil {
		c.Error(err)
		return
	}

	// Update context with effective tenant ID for shared KB access
	ctx = types.WithExecutionTenant(c.Request.Context(), effectiveTenantID)

	uploadID, lookupReceipt := c.GetQuery(types.CaptureUploadIDKey)
	if lookupReceipt {
		if !types.ValidCaptureUploadID(uploadID) {
			c.Error(errors.NewBadRequestError("invalid capture_upload_id"))
			return
		}
		if types.CaptureUploadUserID(ctx) == "" {
			c.Error(errors.NewForbiddenError("Upload receipt lookup requires a user account"))
			return
		}
		if c.Query("follow_capture_move") == "true" {
			h.readCaptureUpload(c, ctx, kbID, uploadID)
			return
		}
	}

	// Parse pagination parameters from query string
	var pagination types.Pagination
	if err := c.ShouldBindQuery(&pagination); err != nil {
		logger.Error(ctx, "Failed to parse pagination parameters", err)
		c.Error(errors.NewBadRequestError(err.Error()))
		return
	}

	keywordInDescription, _ := strconv.ParseBool(c.Query("keyword_in_description"))
	filter := types.KnowledgeListFilter{
		CaptureUploadID:      uploadID,
		TagIDs:               parseCommaSeparatedTagIDs(c.Query("tag_ids")),
		Keyword:              c.Query("keyword"),
		KeywordInDescription: keywordInDescription,
		FileType:             c.Query("file_type"),
		ParseStatus:          c.Query("parse_status"),
		Source:               c.Query("source"),
		SortBy: types.KnowledgeListSortField(
			c.DefaultQuery("sort_by", string(types.KnowledgeListSortByCreatedAt)),
		),
		SortOrder: types.KnowledgeListSortOrder(
			c.DefaultQuery("sort_order", string(types.KnowledgeListSortDescending)),
		),
	}
	if !filter.SortBy.Valid() {
		_ = c.Error(errors.NewBadRequestError("invalid sort_by: must be updated_at, created_at, file_name, or title"))
		return
	}
	if !filter.SortOrder.Valid() {
		_ = c.Error(errors.NewBadRequestError("invalid sort_order: must be asc or desc"))
		return
	}
	if raw := c.Query("start_time"); raw != "" {
		t, err := parseFilterTime(raw)
		if err != nil {
			c.Error(errors.NewBadRequestError("invalid start_time: " + err.Error()))
			return
		}
		filter.UpdatedFrom = t
	}
	if raw := c.Query("end_time"); raw != "" {
		t, err := parseFilterTime(raw)
		if err != nil {
			c.Error(errors.NewBadRequestError("invalid end_time: " + err.Error()))
			return
		}
		filter.UpdatedTo = t
	}
	if raw := c.Query("file_types"); raw != "" {
		for _, entry := range strings.Split(raw, ",") {
			ext := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(entry)), ".")
			if ext == "" || len(ext) > 16 || strings.ContainsFunc(ext, func(r rune) bool {
				return !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9')
			}) || len(filter.FileTypes) >= 16 {
				c.Error(errors.NewBadRequestError("invalid file_types: expected up to 16 file extensions"))
				return
			}
			filter.FileTypes = append(filter.FileTypes, ext)
		}
	}
	for _, bound := range []struct {
		param string
		time  *time.Time
	}{{"created_from", &filter.CreatedFrom}, {"created_before", &filter.CreatedBefore}} {
		if raw := c.Query(bound.param); raw != "" {
			parsed, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				c.Error(errors.NewBadRequestError("invalid " + bound.param + ": expected RFC3339"))
				return
			}
			*bound.time = parsed
		}
	}
	if !filter.CreatedFrom.IsZero() && !filter.CreatedBefore.IsZero() && !filter.CreatedFrom.Before(filter.CreatedBefore) {
		c.Error(errors.NewBadRequestError("created_from must be before created_before"))
		return
	}
	// The folder dimension is opt-in by parameter *presence*: an empty
	// folder_path is meaningful (the knowledge base root), so it cannot be
	// distinguished from "no folder filter" by value alone.
	if raw, ok := c.GetQuery("folder_path"); ok {
		filter.FolderPath = types.NormalizeKnowledgeFolderPath(raw)
		filter.FolderScope = types.FolderScopeExact
		if recursive, err := strconv.ParseBool(c.DefaultQuery("folder_recursive", "false")); err == nil && recursive {
			filter.FolderScope = types.FolderScopeSubtree
		}
	}

	logger.Infof(
		ctx,
		"Retrieving knowledge list under knowledge base, kb_id=%s tag_ids=%s keyword=%s file_type=%s "+
			"parse_status=%s source=%s start_time=%s end_time=%s folder_path=%s folder_scope=%s "+
			"sort_by=%s sort_order=%s page=%d page_size=%d effectiveTenantID=%d",
		secutils.SanitizeForLog(kbID),
		secutils.SanitizeForLog(strings.Join(filter.TagIDs, ",")),
		secutils.SanitizeForLog(filter.Keyword),
		secutils.SanitizeForLog(filter.FileType),
		secutils.SanitizeForLog(filter.ParseStatus),
		secutils.SanitizeForLog(filter.Source),
		secutils.SanitizeForLog(c.Query("start_time")),
		secutils.SanitizeForLog(c.Query("end_time")),
		secutils.SanitizeForLog(filter.FolderPath),
		string(filter.FolderScope),
		string(filter.SortBy),
		string(filter.SortOrder),
		pagination.Page,
		pagination.PageSize,
		effectiveTenantID,
	)

	// Retrieve paginated knowledge entries
	result, err := h.kgService.ListPagedKnowledgeByKnowledgeBaseID(ctx, kbID, &pagination, filter)
	if err != nil {
		logger.ErrorWithFields(ctx, err, nil)
		c.Error(errors.NewInternalServerError(err.Error()))
		return
	}

	logger.Infof(
		ctx,
		"Knowledge list retrieved successfully, knowledge base ID: %s, total: %d",
		secutils.SanitizeForLog(kbID),
		result.Total,
	)
	response := gin.H{
		"success":   true,
		"data":      result.Data,
		"total":     result.Total,
		"page":      result.Page,
		"page_size": result.PageSize,
	}
	if lookupReceipt {
		response[types.CaptureUploadIDKey] = uploadID
	}
	c.JSON(http.StatusOK, response)
}

// GetCaptureUploadReceipt retrieves an account's receipt using the original KB
// as its lookup key. Only the current document and its current KB grant decide
// whether to release the result.
func (h *KnowledgeHandler) GetCaptureUploadReceipt(c *gin.Context) {
	ctx := c.Request.Context()
	kbID, uploadID := c.Param("id"), c.Param("upload_id")
	if !types.ValidCaptureUploadID(kbID) || !types.ValidCaptureUploadID(uploadID) {
		_ = c.Error(errors.NewBadRequestError("Invalid capture receipt"))
		return
	}
	if types.CaptureUploadUserID(ctx) == "" {
		_ = c.Error(errors.NewForbiddenError("Upload receipt lookup requires a user account"))
		return
	}
	h.readCaptureUpload(c, ctx, kbID, uploadID)
}

func (h *KnowledgeHandler) readCaptureUpload(c *gin.Context, ctx context.Context, kbID, uploadID string) {
	id, err := h.kgService.CaptureUploadKnowledgeID(ctx, kbID, uploadID)
	if err != nil {
		logger.ErrorWithFields(ctx, err, nil)
		c.Error(errors.NewInternalServerError("Could not check upload receipt"))
		return
	}
	entries := []*types.Knowledge{}
	if id != "" {
		knowledge, _, err := h.resolveKnowledgeAndValidateKBAccess(c, id, types.OrgRoleViewer)
		if err != nil {
			if appErr, ok := errors.IsAppError(err); !ok || appErr.HTTPCode != http.StatusNotFound {
				c.Error(err)
				return
			}
		} else if knowledge.ParseStatus != types.ParseStatusDeleting {
			entries = append(entries, knowledge)
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true, "data": entries, "total": len(entries), "page": 1, "page_size": 1,
		types.CaptureUploadIDKey: uploadID,
	})
}

// ListImages lists the image assets of a knowledge base for the gallery view.
//
// @Summary      列出知识库图片资产
// @Description  浏览某知识库内的全部图片资产，支持关键字搜索（caption/OCR 文本）、按图片属性筛选（attr_filters / attr_rules）与排序分页。
// @Tags         knowledge
// @Accept       json
// @Produce      json
// @Param        id          path      string  true  "知识库 ID"
// @Param        page        query     int     false "页码，默认 1"
// @Param        page_size   query     int     false "每页数量，默认 20，最大 1000"
// @Param        keyword     query     string  false "关键字，对 search_in 指定字段做不区分大小写的子串匹配"
// @Param        search_in   query     string  false "参与搜索的属性 ID（逗号分隔）；须为 in_searchfield=true"
// @Param        sort_by     query     string  false "排序属性 ID；须为 in_sortfield=true，默认 created_at"
// @Param        sort_order  query     string  false "排序方向：asc / desc，默认 desc"
// @Param        is_enabled  query     bool    false "仅包含启用状态的图片"
// @Param        knowledge_ids query  string  false "来源文档 ID 列表（逗号分隔，最多 50 个），仅返回这些文档的图片"
// @Param        attr_filters query    string  false "属性筛选 JSON，同一属性多值 OR、属性间 AND"
// @Param        attr_rules  query     string  false "属性逐值裁决 JSON（off 隐藏 / on 强制显示，on 优先）"
// @Success      200  {object}  handler.PageResponse{data=[]types.ImageAsset}  "图片资产分页列表"
// @Failure      400  {object}  errors.AppError         "请求参数错误"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /knowledge-bases/{id}/images [get]
func (h *KnowledgeHandler) ListImages(c *gin.Context) {
	_, kbID, effectiveTenantID, _, err := h.validateKnowledgeBaseAccess(c)
	if err != nil {
		_ = c.Error(err)
		return
	}
	ctx := types.WithExecutionTenant(c.Request.Context(), effectiveTenantID)

	var pagination types.Pagination
	if err := c.ShouldBindQuery(&pagination); err != nil {
		logger.Error(ctx, "Failed to parse pagination parameters", err)
		_ = c.Error(errors.NewBadRequestError(err.Error()))
		return
	}

	filter := &types.ImageListFilter{
		Keyword:   strings.TrimSpace(c.Query("keyword")),
		SortBy:    strings.TrimSpace(c.Query("sort_by")),
		SortOrder: c.DefaultQuery("sort_order", "desc"),
	}
	if v := c.Query("is_enabled"); v != "" {
		enabled := v == "true"
		filter.IsEnabled = &enabled
	}

	// knowledge_ids: comma-separated knowledge item ids the gallery should
	// restrict itself to (the "filter by source document" picker). Order is
	// irrelevant; the cap keeps a hand-rolled caller from sending an
	// unbounded URL. The POST variant lifts the cap via a JSON body.
	if raw := strings.TrimSpace(c.Query("knowledge_ids")); raw != "" {
		var ids []string
		for _, id := range strings.Split(raw, ",") {
			if id = strings.TrimSpace(id); id != "" {
				ids = append(ids, id)
			}
			if len(ids) >= maxKnowledgeIDFilter {
				break
			}
		}
		filter.KnowledgeIDs = ids
	}

	// Attribute filters / rules / search fields arrive as raw JSON objects
	// keyed by namespaced attribute id; eligibility against the resolved
	// contract is enforced by constrainGalleryFilter below.
	if raw := c.Query("attr_filters"); raw != "" {
		var attrFilters map[string][]string
		if err := json.Unmarshal([]byte(raw), &attrFilters); err == nil && len(attrFilters) > 0 {
			filter.AttrFilters = attrFilters
		}
	}
	if raw := c.Query("attr_rules"); raw != "" {
		var attrRules map[string]map[string]string
		if err := json.Unmarshal([]byte(raw), &attrRules); err == nil && len(attrRules) > 0 {
			filter.AttrRules = attrRules
		}
	}

	// search_in: comma-separated namespaced attribute ids; ineligible ids
	// are dropped, and an empty remainder falls back to the service default
	// (builtin caption + ocr_text).
	if raw := strings.TrimSpace(c.Query("search_in")); raw != "" {
		for _, id := range strings.Split(raw, ",") {
			if id = strings.TrimSpace(id); id != "" {
				filter.SearchIn = append(filter.SearchIn, id)
			}
		}
	}

	h.constrainGalleryFilter(ctx, kbID, filter)

	result, err := h.chunkService.ListImagesByKnowledgeBaseID(ctx, kbID, &pagination, filter)
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"kb_id": kbID})
		_ = c.Error(errors.NewInternalServerError(err.Error()))
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success":   true,
		"data":      result.Data,
		"total":     result.Total,
		"page":      result.Page,
		"page_size": result.PageSize,
	})
}

// constrainGalleryFilter prunes a client-supplied gallery filter to the KB's
// resolved contract: a client may only search / sort / filter on fields whose
// usage flags allow it, so stale or hand-rolled callers cannot smuggle in
// fields the configuration no longer serves. The GET (query params) and POST
// (JSON body) handlers share it; the filter carries raw values on entry.
func (h *KnowledgeHandler) constrainGalleryFilter(ctx context.Context, kbID string, filter *types.ImageListFilter) {
	resolved := h.resolveGalleryConfig(ctx, kbID)
	filterable, searchable, sortable := galleryEligibility(resolved)

	if len(filter.AttrFilters) > 0 {
		kept := make(map[string][]string, len(filter.AttrFilters))
		for id, values := range filter.AttrFilters {
			if filterable[id] && len(values) > 0 {
				kept[id] = values
			}
		}
		filter.AttrFilters = nil
		if len(kept) > 0 {
			filter.AttrFilters = kept
		}
	}
	if len(filter.AttrRules) > 0 {
		kept := make(map[string]map[string]string, len(filter.AttrRules))
		for id, verdicts := range filter.AttrRules {
			if !filterable[id] || len(verdicts) == 0 {
				continue
			}
			clean := make(map[string]string, len(verdicts))
			for value, verdict := range verdicts {
				switch verdict {
				case "off", "on":
					clean[value] = verdict
				}
			}
			if len(clean) > 0 {
				kept[id] = clean
			}
		}
		filter.AttrRules = nil
		if len(kept) > 0 {
			filter.AttrRules = kept
		}
	}
	if len(filter.SearchIn) > 0 {
		kept := make([]string, 0, len(filter.SearchIn))
		for _, id := range filter.SearchIn {
			if searchable[id] {
				kept = append(kept, id)
			}
		}
		filter.SearchIn = kept // empty falls back to the service default
	}
	// An ineligible sort falls back to the service default (builtin
	// created_at, descending).
	if filter.SortBy != "" && !sortable[filter.SortBy] {
		filter.SortBy = ""
	}
}

// imageListRequestBody carries the same parameters as the GET /images query,
// as JSON. knowledge_ids moved into the body lifts the URL-length cap that
// keeps the GET variant to a handful of documents, so the source picker's
// select-all can name every document of a large KB.
type imageListRequestBody struct {
	types.Pagination
	Keyword      string                       `json:"keyword"`
	SearchIn     []string                     `json:"search_in"`
	SortBy       string                       `json:"sort_by"`
	SortOrder    string                       `json:"sort_order"`
	IsEnabled    *bool                        `json:"is_enabled"`
	KnowledgeIDs []string                     `json:"knowledge_ids"`
	AttrFilters  map[string][]string          `json:"attr_filters"`
	AttrRules    map[string]map[string]string `json:"attr_rules"`
}

// ListImagesPost lists image assets like ListImages, with the filter arriving
// as a JSON body.
//
// @Summary      列出知识库图片资产（body 版）
// @Description  与 GET /images 同义，筛选参数改经 JSON body 传递：knowledge_ids 不再受 URL 长度限制（上限 1000），供来源文档全选使用。
// @Tags         knowledge
// @Accept       json
// @Produce      json
// @Param        id    path      string              true  "知识库 ID"
// @Param        body  body      imageListRequestBody false "筛选参数（与 GET /images 同名参数同义）"
// @Success      200  {object}  handler.PageResponse{data=[]types.ImageAsset}  "图片资产分页列表"
// @Failure      400  {object}  errors.AppError         "请求参数错误"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /knowledge-bases/{id}/images [post]
func (h *KnowledgeHandler) ListImagesPost(c *gin.Context) {
	_, kbID, effectiveTenantID, _, err := h.validateKnowledgeBaseAccess(c)
	if err != nil {
		_ = c.Error(err)
		return
	}
	ctx := types.WithExecutionTenant(c.Request.Context(), effectiveTenantID)

	var body imageListRequestBody
	if err := c.ShouldBindJSON(&body); err != nil && !goerrors.Is(err, io.EOF) {
		logger.Error(ctx, "Failed to parse image list body", err)
		_ = c.Error(errors.NewBadRequestError(err.Error()))
		return
	}
	if len(body.KnowledgeIDs) > maxKnowledgeIDFilterBody {
		_ = c.Error(errors.NewBadRequestError(
			fmt.Sprintf("knowledge_ids exceeds the cap of %d", maxKnowledgeIDFilterBody)))
		return
	}

	ids := make([]string, 0, len(body.KnowledgeIDs))
	for _, id := range body.KnowledgeIDs {
		if id = strings.TrimSpace(id); id != "" {
			ids = append(ids, id)
		}
	}
	sortOrder := body.SortOrder
	if sortOrder == "" {
		sortOrder = "desc"
	}
	filter := &types.ImageListFilter{
		Keyword:      strings.TrimSpace(body.Keyword),
		SearchIn:     body.SearchIn,
		SortBy:       strings.TrimSpace(body.SortBy),
		SortOrder:    sortOrder,
		IsEnabled:    body.IsEnabled,
		KnowledgeIDs: ids,
		AttrFilters:  body.AttrFilters,
		AttrRules:    body.AttrRules,
	}

	h.constrainGalleryFilter(ctx, kbID, filter)

	result, err := h.chunkService.ListImagesByKnowledgeBaseID(ctx, kbID, &body.Pagination, filter)
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"kb_id": kbID})
		_ = c.Error(errors.NewInternalServerError(err.Error()))
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success":   true,
		"data":      result.Data,
		"total":     result.Total,
		"page":      result.Page,
		"page_size": result.PageSize,
	})
}

// galleryEligibility extracts the per-attribute usage sets that incoming
// query parameters are validated against, keyed by namespaced attribute id.
func galleryEligibility(resolved *types.GalleryResolvedConfig) (filterable, searchable, sortable map[string]bool) {
	filterable = map[string]bool{}
	searchable = map[string]bool{}
	sortable = map[string]bool{}
	if resolved == nil {
		return
	}
	for _, attr := range resolved.Attributes {
		if attr.Usage.InFilter {
			filterable[attr.ID] = true
		}
		if attr.Usage.InSearchField {
			searchable[attr.ID] = true
		}
		if attr.Usage.InSortField {
			sortable[attr.ID] = true
		}
	}
	return
}

// resolveGalleryConfig merges the gallery configuration tiers for one
// request: the system tier from system_settings ("gallery.policy"), the user
// tier from the caller's saved preferences. The KB tier slot is reserved for
// the per-KB config (not wired yet — the merge engine already accepts it).
// A missing or malformed tier degrades to "no overrides", never to an error:
// the gallery must render even on a half-configured deployment.
func (h *KnowledgeHandler) resolveGalleryConfig(ctx context.Context, kbID string) *types.GalleryResolvedConfig {
	var systemTier *types.GalleryPolicyTier
	if h.systemSettingSvc != nil {
		if row, err := h.systemSettingSvc.Get(ctx, "gallery.policy"); err == nil && row != nil {
			if raw, err := row.AsString(); err == nil && strings.TrimSpace(raw) != "" {
				tier := &types.GalleryPolicyTier{}
				if err := json.Unmarshal([]byte(raw), tier); err == nil {
					systemTier = tier
				} else {
					logger.Warnf(ctx, "gallery.policy is not valid JSON; ignoring: %v", err)
				}
			}
		}
	}

	var userTier *types.GalleryPolicyTier
	if h.userSvc != nil {
		if userID, ok := types.UserIDFromContext(ctx); ok && userID != "" {
			if u, err := h.userSvc.GetUserByID(ctx, userID); err == nil && u != nil && u.Preferences.Gallery != nil {
				g := u.Preferences.Gallery
				userTier = &types.GalleryPolicyTier{Mode: g.Mode, Status: g.Status}
			}
		}
	}

	return types.ResolveGalleryConfig(kbID, systemTier, nil, userTier)
}

// GetGalleryConfig serves the gallery's self-describing contract: which
// attribute sources are live, every resolved attribute (definition + merged
// usage + which tier decided it), and the caller's search activation state
// (mode + per-field status). The frontend renders its filter panel, search
// field checkboxes and sort dropdown purely from this response — no gallery
// UI rule is hardcoded client-side.
func (h *KnowledgeHandler) GetGalleryConfig(c *gin.Context) {
	ctx := c.Request.Context()

	_, kbID, effectiveTenantID, _, err := h.validateKnowledgeBaseAccess(c)
	if err != nil {
		_ = c.Error(err)
		return
	}
	ctx = types.WithExecutionTenant(ctx, effectiveTenantID)

	resolved := h.resolveGalleryConfig(ctx, kbID)
	status := resolved.Status
	if status == nil {
		status = map[string]string{}
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"attribute_sources": resolved.AttributeSources,
			"attributes":        resolved.Attributes,
			"mode":              resolved.Mode,
			"status":            status,
		},
	})
}

// ListKnowledgeFolders godoc
// @Summary      获取知识库文件夹目录树
// @Description  返回知识库内由文件夹上传形成的目录树，包含每个文件夹的直接文档数与含子目录的总数
// @Tags         知识管理
// @Accept       json
// @Produce      json
// @Param        id   path      string  true  "知识库ID"  extensions(x-agent=knowledge_base_id)
// @Success      200  {object}  handler.DataResponse{data=types.KnowledgeFolderTree}  "目录树"
// @Failure      400  {object}  errors.AppError         "请求参数错误"
// @Security     Bearer
// @Security     ApiKeyAuth
// @x-agent      {"id":"knowledge.list_folders","risk":"read","root":"data.folders","max_items":200}
// @x-agent-hint "Top-level document folders, up to 200. meta.root_document_count is documents with no folder and meta.total_document_count is every document. Sub-folders are not listed; filter knowledge.list by folder_path to look inside one."
// @Router       /knowledge-bases/{id}/knowledge/folders [get]
func (h *KnowledgeHandler) ListKnowledgeFolders(c *gin.Context) {
	ctx := c.Request.Context()

	// Read access mirrors ListKnowledge so the sidebar tree is available to
	// every viewer of a shared knowledge base.
	_, kbID, effectiveTenantID, _, err := h.validateKnowledgeBaseAccess(c)
	if err != nil {
		c.Error(err)
		return
	}
	ctx = types.WithExecutionTenant(c.Request.Context(), effectiveTenantID)

	tree, err := h.kgService.ListKnowledgeFolderTree(ctx, kbID)
	if err != nil {
		logger.ErrorWithFields(ctx, err, nil)
		c.Error(errors.NewInternalServerError(err.Error()))
		return
	}

	logger.Infof(ctx, "Knowledge folder tree retrieved, kb_id=%s folders=%d",
		secutils.SanitizeForLog(kbID), len(tree.Folders))
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    tree,
	})
}

// MoveKnowledgeToFolderRequest is the body schema for POST /knowledge/folder.
type MoveKnowledgeToFolderRequest struct {
	// Knowledge base the documents belong to.
	KBID string `json:"kb_id" binding:"required" extensions:"x-agent=knowledge_base_id"`
	// Documents to move.
	IDs []string `json:"knowledge_ids" binding:"required" extensions:"x-agent"`
	// Target folder path; empty (allowed) means the knowledge base top level.
	FolderPath string `json:"folder_path" extensions:"x-agent"`
}

// MoveKnowledgeToFolder godoc
// @Summary      移动知识到文件夹
// @Description  批量修改知识条目所属文件夹。文件夹由路径推导而来，因此目标路径不存在时会自动创建；空路径表示知识库顶层。仅调整归类，不会重新解析文档
// @Tags         知识管理
// @Accept       json
// @Produce      json
// @Param        request  body      MoveKnowledgeToFolderRequest  true  "移动请求"
// @Success      200      {object}  handler.DataResponse{data=handler.FolderMoveData}  "移动成功"
// @Failure      400      {object}  errors.AppError               "请求参数错误"
// @Failure      403      {object}  errors.AppError               "权限不足"
// @Security     Bearer
// @Security     ApiKeyAuth
// @x-agent      {"id":"knowledge.move_to_folder","risk":"write","target":"knowledge_base.get","label":"name"}
// @x-agent-hint "Files documents of one knowledge base under a folder path such as docs/spec, created on demand; an empty path moves them back to the top level. Nothing is reparsed."
// @Router       /knowledge/folder [post]
func (h *KnowledgeHandler) MoveKnowledgeToFolder(c *gin.Context) {
	ctx := c.Request.Context()

	var req MoveKnowledgeToFolderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.Error(errors.NewBadRequestError("Invalid request parameters: " + err.Error()))
		return
	}

	ids := dedupeKnowledgeIDs(req.IDs)
	if len(ids) == 0 {
		c.Error(errors.NewBadRequestError("knowledge_ids cannot be empty"))
		return
	}
	const maxBatch = 200
	if len(ids) > maxBatch {
		c.Error(errors.NewBadRequestError(fmt.Sprintf("too many ids (max %d per batch)", maxBatch)))
		return
	}

	kbID, effectiveTenantID, err := h.requireKnowledgeWriteAccess(c, req.KBID)
	if err != nil {
		c.Error(err)
		return
	}
	ctx = types.WithExecutionTenant(c.Request.Context(), effectiveTenantID)

	// Guard against cross-KB moves: the service layer scopes by tenant, so the
	// handler must confirm every entry belongs to the requested knowledge base.
	if err := h.requireKnowledgeInKB(ctx, effectiveTenantID, kbID, ids); err != nil {
		c.Error(err)
		return
	}

	affected, err := h.kgService.MoveKnowledgeToFolder(ctx, kbID, ids, req.FolderPath)
	if err != nil {
		if appErr, ok := errors.IsAppError(err); ok {
			c.Error(appErr)
			return
		}
		logger.ErrorWithFields(ctx, err, nil)
		c.Error(errors.NewInternalServerError(err.Error()))
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"moved_count": affected,
			"folder_path": types.NormalizeKnowledgeFolderPath(req.FolderPath),
		},
	})
}

// RenameKnowledgeFolderRequest is the body schema for
// PUT /knowledge-bases/:id/knowledge/folders.
type RenameKnowledgeFolderRequest struct {
	// Current folder path.
	From string `json:"from" binding:"required" extensions:"x-agent=from_path"`
	// New folder path.
	To string `json:"to"   binding:"required" extensions:"x-agent=to_path"`
}

// RenameKnowledgeFolder godoc
// @Summary      重命名或移动文件夹
// @Description  把一个文件夹及其所有子目录改到新路径。目标路径已存在时两个文件夹合并；不能移动到自身子目录下
// @Tags         知识管理
// @Accept       json
// @Produce      json
// @Param        id       path      string                        true  "知识库ID"  extensions(x-agent=knowledge_base_id)
// @Param        request  body      RenameKnowledgeFolderRequest  true  "重命名请求"
// @Success      200      {object}  handler.DataResponse{data=handler.FolderMoveData}  "重命名成功"
// @Failure      400      {object}  errors.AppError               "请求参数错误"
// @Failure      403      {object}  errors.AppError               "权限不足"
// @Security     Bearer
// @Security     ApiKeyAuth
// @x-agent      {"id":"knowledge.rename_folder","risk":"write","target":"knowledge_base.get","label":"name"}
// @x-agent-hint "Moves a document folder and everything under it to a new path; an existing path is merged into."
// @Router       /knowledge-bases/{id}/knowledge/folders [put]
func (h *KnowledgeHandler) RenameKnowledgeFolder(c *gin.Context) {
	ctx := c.Request.Context()

	var req RenameKnowledgeFolderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.Error(errors.NewBadRequestError("Invalid request parameters: " + err.Error()))
		return
	}

	_, kbID, effectiveTenantID, permission, err := h.validateKnowledgeBaseWriteAccessWithKBID(c, c.Param("id"))
	if err != nil {
		c.Error(err)
		return
	}
	if permission != types.OrgRoleAdmin && permission != types.OrgRoleEditor {
		c.Error(errors.NewForbiddenError("No permission to modify knowledge"))
		return
	}
	if err := h.requireKBOwnershipOrAdmin(c, kbID); err != nil {
		c.Error(err)
		return
	}
	ctx = types.WithExecutionTenant(c.Request.Context(), effectiveTenantID)

	affected, err := h.kgService.RenameKnowledgeFolder(ctx, kbID, req.From, req.To)
	if err != nil {
		if appErr, ok := errors.IsAppError(err); ok {
			c.Error(appErr)
			return
		}
		logger.ErrorWithFields(ctx, err, nil)
		c.Error(errors.NewInternalServerError(err.Error()))
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"moved_count": affected,
			"folder_path": types.NormalizeKnowledgeFolderPath(req.To),
		},
	})
}

// dedupeKnowledgeIDs trims, drops empty and de-duplicates a batch of IDs while
// preserving the caller's order.
func dedupeKnowledgeIDs(raw []string) []string {
	seen := make(map[string]struct{}, len(raw))
	ids := make([]string, 0, len(raw))
	for _, item := range raw {
		id := strings.TrimSpace(item)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return ids
}

// requireKnowledgeWriteAccess resolves a knowledge base from a request body and
// enforces the editor-or-admin plus ownership gate shared by the batch routes.
func (h *KnowledgeHandler) requireKnowledgeWriteAccess(
	c *gin.Context,
	requestedKBID string,
) (string, uint64, error) {
	_, kbID, effectiveTenantID, permission, err := h.validateKnowledgeBaseWriteAccessWithKBID(c, requestedKBID)
	if err != nil {
		return "", 0, err
	}
	if permission != types.OrgRoleAdmin && permission != types.OrgRoleEditor {
		return "", 0, errors.NewForbiddenError("No permission to modify knowledge")
	}
	if err := h.requireKBOwnershipOrAdmin(c, kbID); err != nil {
		return "", 0, err
	}
	return kbID, effectiveTenantID, nil
}

// requireKnowledgeInKB verifies every ID exists and belongs to the given
// knowledge base, so a batch operation cannot reach across knowledge bases.
func (h *KnowledgeHandler) requireKnowledgeInKB(
	ctx context.Context,
	tenantID uint64,
	kbID string,
	ids []string,
) error {
	knowledgeList, err := h.kgService.GetKnowledgeBatch(ctx, tenantID, ids)
	if err != nil {
		logger.ErrorWithFields(ctx, err, nil)
		return errors.NewInternalServerError(err.Error())
	}
	if len(knowledgeList) != len(ids) {
		return errors.NewBadRequestError("One or more knowledge entries not found")
	}
	for _, k := range knowledgeList {
		if k.KnowledgeBaseID != kbID {
			return errors.NewBadRequestError(
				fmt.Sprintf("Knowledge %s does not belong to knowledge base %s",
					secutils.SanitizeForLog(k.ID), secutils.SanitizeForLog(kbID)))
		}
	}
	return nil
}

// DeleteKnowledge godoc
// @Summary      删除知识
// @Description  根据ID异步删除知识条目。请求会被入队到与批量删除相同的异步管道（asynq）；
// @Description  接口返回 200 仅表示任务已提交（响应 data.task_id 为任务 ID），实际删除由后台 worker 完成。
// @Tags         知识管理
// @Accept       json
// @Produce      json
// @Param        id   path      string  true  "知识ID"  extensions(x-agent=knowledge_id)
// @Success      200  {object}  handler.DataMessageResponse{data=handler.TaskIDData}  "任务已提交"
// @Failure      400  {object}  errors.AppError  "请求参数错误或知识正在移动"
// @Failure      403  {object}  errors.AppError  "需要编辑权限"
// @Failure      404  {object}  errors.AppError  "知识不存在"
// @Security     Bearer
// @Security     ApiKeyAuth
// @x-agent      {"id":"knowledge.delete","risk":"destructive","target":"knowledge.get","label":"title"}
// @x-agent-hint "Removes the document with its chunks, embeddings and graph data. Cannot be undone."
// @Router       /knowledge/{id} [delete]
func (h *KnowledgeHandler) DeleteKnowledge(c *gin.Context) {
	ctx := c.Request.Context()

	logger.Info(ctx, "Start deleting knowledge")

	id := secutils.SanitizeForLog(c.Param("id"))
	if id == "" {
		logger.Error(ctx, "Knowledge ID is empty")
		c.Error(errors.NewBadRequestError("Knowledge ID cannot be empty"))
		return
	}

	knowledge, effCtx, err := h.resolveKnowledgeAndValidateKBAccess(c, id, types.OrgRoleEditor)
	if err != nil {
		c.Error(err)
		return
	}

	if err := access.RejectMovingKnowledge(knowledge); err != nil {
		_ = c.Error(err)
		return
	}

	// Reuse the batch async pipeline so single-item delete shares the same
	// hardening (asynq retries, business-aware queue routing, marking-as-deleting
	// inside the worker) as BatchDeleteKnowledge / ClearKnowledgeBaseContents.
	effectiveTenantID, _ := effCtx.Value(types.TenantIDContextKey).(uint64)
	if effectiveTenantID == 0 {
		logger.Error(ctx, "Effective tenant ID missing after access validation")
		c.Error(errors.NewInternalServerError("workspace context unavailable"))
		return
	}

	logger.Infof(ctx, "Enqueuing knowledge delete, ID: %s", secutils.SanitizeForLog(id))
	taskID, err := h.enqueueKnowledgeListDelete(effCtx, effectiveTenantID, knowledge.KnowledgeBaseID, []string{id})
	if err != nil {
		logger.Errorf(ctx, "Failed to enqueue knowledge delete task: %v", err)
		c.Error(errors.NewInternalServerError("Failed to enqueue delete task"))
		return
	}

	logger.Infof(ctx, "Knowledge delete task enqueued: %s, knowledge_id: %s", taskID, secutils.SanitizeForLog(id))
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Delete task submitted",
		"data": gin.H{
			"task_id": taskID,
		},
	})
}

// BatchDeleteKnowledgeRequest is the body schema for POST /knowledge/batch-delete.
type BatchDeleteKnowledgeRequest struct {
	// Knowledge base the documents belong to.
	KBID string `json:"kb_id" binding:"required" extensions:"x-agent=knowledge_base_id"`
	// Documents to delete.
	IDs []string `json:"ids"  binding:"required" extensions:"x-agent=knowledge_ids,x-agent-maximum=20"`
}

// BatchDeleteKnowledge godoc
// @Summary      批量删除知识
// @Description  按 ID 列表批量删除单个知识库下的多个知识条目
// @Tags         知识管理
// @Accept       json
// @Produce      json
// @Param        request  body      BatchDeleteKnowledgeRequest  true  "批量删除请求"
// @Success      200      {object}  handler.SubmittedTaskResponse  "删除成功"
// @Failure      400      {object}  errors.AppError              "请求参数错误"
// @Failure      403      {object}  errors.AppError              "权限不足"
// @Security     Bearer
// @Security     ApiKeyAuth
// @x-agent      {"id":"knowledge.batch_delete","risk":"destructive","target":"knowledge_base.get","label":"name","items":{"param":"knowledge_ids","target":"knowledge.get","as":"knowledge_id","label":"title"}}
// @x-agent-hint "Removes up to 20 documents of one knowledge base with their chunks, embeddings and graph data. Cannot be undone; the confirmation lists every document."
// @Router       /knowledge/batch-delete [post]
func (h *KnowledgeHandler) BatchDeleteKnowledge(c *gin.Context) {
	ctx := c.Request.Context()

	var req BatchDeleteKnowledgeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.Error(errors.NewBadRequestError("Invalid request parameters: " + err.Error()))
		return
	}

	ids := dedupeKnowledgeIDs(req.IDs)
	if len(ids) == 0 {
		c.Error(errors.NewBadRequestError("ids cannot be empty"))
		return
	}
	const maxBatch = 200
	if len(ids) > maxBatch {
		c.Error(errors.NewBadRequestError(fmt.Sprintf("too many ids (max %d per batch)", maxBatch)))
		return
	}

	// Validate KB access (editor or admin) using the kb_id from body.
	_, kbID, effectiveTenantID, permission, err := h.validateKnowledgeBaseWriteAccessWithKBID(c, req.KBID)
	if err != nil {
		c.Error(err)
		return
	}
	if permission != types.OrgRoleAdmin && permission != types.OrgRoleEditor {
		c.Error(errors.NewForbiddenError("No permission to delete knowledge"))
		return
	}
	if err := h.requireKBOwnershipOrAdmin(c, kbID); err != nil {
		c.Error(err)
		return
	}
	ctx = types.WithExecutionTenant(c.Request.Context(), effectiveTenantID)

	// Single batch fetch to validate that every id exists and belongs to the
	// requested KB before admitting a task with that exact KB scope.
	knowledgeList, err := h.kgService.GetKnowledgeBatch(ctx, effectiveTenantID, ids)
	if err != nil {
		logger.ErrorWithFields(ctx, err, nil)
		c.Error(errors.NewInternalServerError(err.Error()))
		return
	}
	if len(knowledgeList) != len(ids) {
		c.Error(errors.NewBadRequestError("One or more knowledge entries not found"))
		return
	}
	for _, k := range knowledgeList {
		if err := access.RejectMovingKnowledge(k); err != nil {
			_ = c.Error(err)
			return
		}
		if k.KnowledgeBaseID != kbID {
			c.Error(errors.NewBadRequestError(
				fmt.Sprintf("Knowledge %s does not belong to knowledge base %s",
					secutils.SanitizeForLog(k.ID), secutils.SanitizeForLog(kbID))))
			return
		}
	}

	taskID, err := h.enqueueKnowledgeListDelete(ctx, effectiveTenantID, kbID, ids)
	if err != nil {
		logger.Errorf(ctx, "Failed to enqueue batch knowledge delete task: %v", err)
		c.Error(errors.NewInternalServerError("Failed to enqueue batch delete task"))
		return
	}

	logger.Infof(ctx, "Batch knowledge delete task enqueued: %s, kb_id: %s, count: %d",
		taskID, secutils.SanitizeForLog(kbID), len(ids))

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Batch delete task submitted",
		"data": gin.H{
			"task_id":       taskID,
			"deleted_count": len(ids),
		},
	})
}

// ClearKnowledgeBaseContents godoc
// @Summary      清空知识库内容
// @Description  删除知识库下的所有知识条目（异步任务）。知识库本身保留，仅清空其中的内容
// @Tags         知识管理
// @Accept       json
// @Produce      json
// @Param        id   path      string  true  "知识库ID"
// @Success      200  {object}  handler.SubmittedTaskResponse  "清空任务已提交"
// @Failure      400  {object}  errors.AppError         "请求参数错误"
// @Failure      403  {object}  errors.AppError         "权限不足"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /knowledge-bases/{id}/knowledge [delete]
func (h *KnowledgeHandler) ClearKnowledgeBaseContents(c *gin.Context) {
	ctx := c.Request.Context()
	logger.Info(ctx, "Start clearing knowledge base contents")

	kb, kbID, effectiveTenantID, permission, err := h.validateKnowledgeBaseWriteAccessWithKBID(c, c.Param("id"))
	if err != nil {
		c.Error(err)
		return
	}

	// Only owner (admin with matching tenant) can clear knowledge base contents
	tenantID := c.GetUint64(types.TenantIDContextKey.String())
	if kb.TenantID != tenantID || permission != types.OrgRoleAdmin {
		c.Error(errors.NewForbiddenError("Only knowledge base owner can clear contents"))
		return
	}

	ctx = types.WithExecutionTenant(c.Request.Context(), effectiveTenantID)

	knowledgeList, err := h.kgService.ListKnowledgeByKnowledgeBaseID(ctx, kbID)
	if err != nil {
		logger.ErrorWithFields(ctx, err, nil)
		c.Error(errors.NewInternalServerError("Failed to list knowledge entries").WithDetails(err.Error()))
		return
	}

	if len(knowledgeList) == 0 {
		logger.Infof(ctx, "Knowledge base %s is already empty", secutils.SanitizeForLog(kbID))
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"message": "Knowledge base is already empty",
			"data":    gin.H{"deleted_count": 0},
		})
		return
	}

	knowledgeIDs := make([]string, 0, len(knowledgeList))
	for _, knowledge := range knowledgeList {
		if err := access.RejectMovingKnowledge(knowledge); err != nil {
			_ = c.Error(err)
			return
		}
		knowledgeIDs = append(knowledgeIDs, knowledge.ID)
	}

	taskID, err := h.enqueueKnowledgeListDelete(ctx, effectiveTenantID, kbID, knowledgeIDs)
	if err != nil {
		logger.Errorf(ctx, "Failed to enqueue knowledge list delete task: %v", err)
		c.Error(errors.NewInternalServerError("Failed to enqueue cleanup task"))
		return
	}

	logger.Infof(ctx, "Knowledge base contents clear task enqueued: %s, kb_id: %s, count: %d",
		taskID, secutils.SanitizeForLog(kbID), len(knowledgeIDs))

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Knowledge base contents clear task submitted",
		"data":    gin.H{"deleted_count": len(knowledgeIDs)},
	})
}

// DownloadKnowledgeFile godoc
// @Summary      下载知识文件
// @Description  下载知识条目关联的原始文件
// @Tags         知识管理
// @Accept       json
// @Produce      application/octet-stream
// @Param        id   path      string  true  "知识ID"
// @Success      200  {file}    file    "文件内容"
// @Failure      400  {object}  errors.AppError  "请求参数错误"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /knowledge/{id}/download [get]
func (h *KnowledgeHandler) DownloadKnowledgeFile(c *gin.Context) {
	ctx := c.Request.Context()

	logger.Info(ctx, "Start downloading knowledge file")

	id := secutils.SanitizeForLog(c.Param("id"))
	if id == "" {
		logger.Error(ctx, "Knowledge ID is empty")
		c.Error(errors.NewBadRequestError("Knowledge ID cannot be empty"))
		return
	}

	// Keep a handler-level Editor check in addition to the route guard. The
	// original file is more sensitive than parsed-content reads and must not
	// be downloadable through a read-only organization share.
	_, effCtx, err := h.resolveKnowledgeAndValidateKBAccess(c, id, types.OrgRoleEditor)
	if err != nil {
		c.Error(err)
		return
	}
	logger.Infof(ctx, "Retrieving knowledge file, ID: %s", secutils.SanitizeForLog(id))

	file, filename, err := h.kgService.GetKnowledgeFile(effCtx, id)
	if err != nil {
		logger.ErrorWithFields(ctx, err, nil)
		c.Error(errors.NewInternalServerError("Failed to retrieve file").WithDetails(err.Error()))
		return
	}
	c.Header("Content-Description", "File Transfer")
	c.Header("Content-Transfer-Encoding", "binary")
	c.Header("Expires", "0")
	if err := filetransport.Serve(c.Writer, c.Request, file, filetransport.Options{
		Filename: filename, Download: true, ContentType: "application/octet-stream", CacheControl: "private, no-store",
	}); err != nil {
		logger.Errorf(ctx, "Failed to send file: %v", err)
	}
}

// PreviewKnowledgeFile godoc
// @Summary      预览知识文件
// @Description  返回知识条目关联的原始文件，Content-Type 根据文件类型设置，用于浏览器内嵌预览
// @Tags         知识管理
// @Accept       json
// @Produce      application/pdf,image/jpeg,image/png,text/plain
// @Param        id   path      string  true  "知识ID"
// @Success      200  {file}    file    "文件内容"
// @Failure      400  {object}  errors.AppError  "请求参数错误"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /knowledge/{id}/preview [get]
func (h *KnowledgeHandler) PreviewKnowledgeFile(c *gin.Context) {
	ctx := c.Request.Context()

	id := secutils.SanitizeForLog(c.Param("id"))
	if id == "" {
		c.Error(errors.NewBadRequestError("Knowledge ID cannot be empty"))
		return
	}

	_, effCtx, err := h.resolveKnowledgeAndValidateKBAccess(c, id, types.OrgRoleViewer)
	if err != nil {
		c.Error(err)
		return
	}

	file, filename, err := h.kgService.GetKnowledgeFile(effCtx, id)
	if err != nil {
		logger.ErrorWithFields(ctx, err, nil)
		c.Error(errors.NewInternalServerError("Failed to retrieve file").WithDetails(err.Error()))
		return
	}
	if err := filetransport.Serve(c.Writer, c.Request, file, filetransport.Options{
		Filename: filename, CacheControl: "private, no-store",
	}); err != nil {
		logger.Errorf(ctx, "Failed to stream preview: %v", err)
	}
}

// PreviewKnowledgeWebpage returns the article captured by the URL reader before chunking.
func (h *KnowledgeHandler) PreviewKnowledgeWebpage(c *gin.Context) {
	knowledge, ctx, err := h.resolveKnowledgeAndValidateKBAccess(c, c.Param("id"), types.OrgRoleViewer)
	if err != nil {
		c.Error(err)
		return
	}
	if knowledge.Type != "url" {
		c.Error(errors.NewNotFoundError("Webpage snapshot not found"))
		return
	}
	snapshot, err := h.kgService.GetKnowledgeWebpageSnapshot(ctx, knowledge)
	if err != nil {
		logger.ErrorWithFields(ctx, err, nil)
		c.Error(errors.NewInternalServerError("Could not read webpage snapshot"))
		return
	}
	if snapshot == nil {
		c.Error(errors.NewNotFoundError("Webpage snapshot not found"))
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, gin.H{"success": true, "data": snapshot})
}

// GetKnowledgeBatchRequest defines parameters for batch knowledge retrieval
type GetKnowledgeBatchRequest struct {
	IDs                 []string `form:"ids" binding:"required"` // List of knowledge IDs
	KBID                string   `form:"kb_id"`                  // Optional: scope to this KB (validates access and uses effective tenant for shared KB)
	AgentID             string   `form:"agent_id"`               // Optional: when using a shared agent, use agent's tenant for retrieval (validates shared agent access)
	AgentSourceTenantID uint64   `form:"agent_source_tenant_id"` // Optional source selector, verified against the share relation
}

// GetKnowledgeBatch godoc
// @Summary      批量获取知识
// @Description  根据ID列表批量获取知识条目。可选 kb_id：指定时按该知识库校验权限并用于共享知识库的空间解析；可选 agent_id：使用共享智能体时传此参数，后端按智能体所属空间查询（用于刷新后恢复共享知识库下的文件）
// @Tags         知识管理
// @Accept       json
// @Produce      json
// @Param        ids       query     []string  true   "知识ID列表"
// @Param        kb_id     query     string   false  "可选，知识库ID（用于共享知识库时指定范围）"
// @Param        agent_id  query     string   false  "可选，共享智能体ID（用于按智能体空间批量拉取文件详情）"
// @Success      200       {object}  handler.DataResponse{data=[]types.Knowledge}  "知识列表"
// @Failure      400       {object}  errors.AppError        "请求参数错误"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /knowledge/batch [get]
func (h *KnowledgeHandler) GetKnowledgeBatch(c *gin.Context) {
	ctx := c.Request.Context()

	effectiveTenantID := middleware.KBAccessRequest(c).Caller.TenantID
	if effectiveTenantID == 0 {
		c.Error(errors.NewUnauthorizedError("Unauthorized"))
		return
	}

	var req GetKnowledgeBatchRequest
	if err := c.ShouldBindQuery(&req); err != nil {
		logger.Error(ctx, "Failed to parse request parameters", err)
		c.Error(errors.NewBadRequestError("Invalid request parameters").WithDetails(err.Error()))
		return
	}
	if _, parseErr := types.ParseAgentSourceTenantID(c.Query(types.AgentSourceTenantIDParam)); parseErr != nil {
		c.Error(errors.NewBadRequestError(parseErr.Error()))
		return
	}

	// A nil scope means no agent selector. Every resolved scope, including
	// mode=all, binds results to the authorized agent's source tenant.
	var agentScope *types.SharedAgentKBScope
	if agentID := secutils.SanitizeForLog(req.AgentID); agentID != "" {
		agent, err := resolveSharedAgentForRequest(c, agentID, h.agentShareService)
		if err != nil {
			_ = c.Error(err)
			return
		}
		ctx = access.WithSharedAgent(ctx, agent)
		scope := types.NewSharedAgentKBScope(agent)
		agentScope = &scope
		effectiveTenantID = agent.TenantID
		if scope.IsEmpty() {
			c.JSON(http.StatusOK, gin.H{"success": true, "data": []*types.Knowledge{}})
			return
		}
	}

	var knowledges []*types.Knowledge
	var err error

	// scopeKBID tracks the single KB the results must belong to (set by explicit kb_id).
	var scopeKBID string

	// Optional kb_id: validate KB access and use effective tenant for shared KB
	if kbID := secutils.SanitizeForLog(req.KBID); kbID != "" {
		_, _, effID, _, accessErr := h.validateKnowledgeBaseAccessWithKBID(c, kbID)
		if accessErr != nil {
			_ = c.Error(accessErr)
			return
		}
		if agentScope != nil && !agentScope.Allows(kbID, effID) {
			c.Error(errors.NewForbiddenError("Knowledge base not accessible through this agent"))
			return
		}
		scopeKBID = kbID
		effectiveTenantID = effID
		ctx = types.WithExecutionTenant(c.Request.Context(), effectiveTenantID)

		logger.Infof(ctx, "Batch retrieving knowledge with kb_id, effective tenant ID: %d, IDs count: %d",
			effectiveTenantID, len(req.IDs))

		knowledges, err = h.kgService.GetKnowledgeBatch(ctx, effectiveTenantID, req.IDs)
	} else if agentScope != nil {
		// Keep the authorized agent's read scope and the original caller.
		ctx = types.WithExecutionTenant(ctx, effectiveTenantID)
		knowledges, err = h.kgService.GetKnowledgeBatch(ctx, effectiveTenantID, req.IDs)
	} else {
		knowledges, err = h.kgService.GetKnowledgeBatchWithSharedAccess(ctx, effectiveTenantID, req.IDs)
	}
	if err != nil {
		logger.ErrorWithFields(ctx, err, nil)
		_ = c.Error(errors.NewInternalServerError("Failed to retrieve knowledge list").WithDetails(err.Error()))
		return
	}

	// Build the effective allowed-KB set from explicit kb_id, shared agent
	// scope, and per-API-key KB restrictions.
	var allowedKBSet map[string]bool
	if scopeKBID != "" {
		allowedKBSet = map[string]bool{scopeKBID: true}
	}
	if agentScope != nil {
		knowledges = filterKnowledgeByAgentScope(knowledges, *agentScope)
	}

	if apiKeySet := tenantAPIKeyAllowedKBSet(ctx); apiKeySet != nil {
		allowedKBSet = intersectKBAllowSet(allowedKBSet, apiKeySet)
	}
	if allowedKBSet != nil {
		knowledges = filterKnowledgesByKBAllowSet(knowledges, allowedKBSet)
	}

	h.attachLastActivity(ctx, knowledges)

	logger.Infof(ctx, "Batch knowledge retrieval successful, requested count: %d, returned count: %d",
		len(req.IDs), len(knowledges))

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    knowledges,
	})
}

func isStallFailure(span *types.KnowledgeProcessingSpan) bool {
	return span.ErrorCode == errors.ErrCodeTaskStalled
}

// stageOfRunningSpan names the stage owning the newest running span, for the
// window where no stage span is running but its work still is: post-process
// closes its stage once summary / question / graph / wiki are fanned out.
func stageOfRunningSpan(rows []types.KnowledgeProcessingSpan) string {
	bySpanID := make(map[string]*types.KnowledgeProcessingSpan, len(rows))
	for i := range rows {
		bySpanID[rows[i].SpanID] = &rows[i]
	}
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].Status != types.SpanStatusRunning || rows[i].Kind == types.SpanKindRoot {
			continue
		}
		for span, depth := &rows[i], 0; span != nil && depth < 64; depth++ {
			if span.Kind == types.SpanKindStage {
				return span.Name
			}
			span = bySpanID[span.ParentSpanID]
		}
	}
	return ""
}

// spansLastActivity is the latest of the row's updated_at and the listed
// spans' writes.
func spansLastActivity(updatedAt time.Time, rows []types.KnowledgeProcessingSpan) time.Time {
	last := updatedAt
	for _, row := range rows {
		last = latestActivity(last, row.UpdatedAt)
	}
	return last
}

// attachLastActivity sets LastActivityAt on in-flight rows. updated_at only
// moves at stage transitions, so the latest span write is folded in: it
// advances with every subspan while a long stage is still working.
func (h *KnowledgeHandler) attachLastActivity(ctx context.Context, knowledges []*types.Knowledge) {
	var ids []string
	for _, k := range knowledges {
		if k != nil && isParseInFlight(k.ParseStatus) {
			ids = append(ids, k.ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	var spanActivity map[string]time.Time
	if h.spanRepo != nil {
		var err error
		if spanActivity, err = h.spanRepo.LastActivity(ctx, ids); err != nil {
			logger.Warnf(ctx, "span last activity lookup failed: %v", err)
		}
	}
	var quiet []*types.Knowledge
	var quietIDs []string
	for _, k := range knowledges {
		if k == nil || !isParseInFlight(k.ParseStatus) {
			continue
		}
		last := latestActivity(k.UpdatedAt, spanActivity[k.ID])
		k.LastActivityAt = &last
		if time.Since(last) >= stallHintAfter {
			quiet = append(quiet, k)
			quietIDs = append(quietIDs, k.ID)
		}
	}
	verdicts := h.stallVerdicts(ctx, quietIDs)
	for _, k := range quiet {
		k.StallState = verdicts[k.ID]
	}
}

func isParseInFlight(status string) bool {
	switch status {
	case types.ParseStatusPending, types.ParseStatusProcessing, types.ParseStatusFinalizing:
		return true
	}
	return false
}

func latestActivity(times ...time.Time) time.Time {
	var last time.Time
	for _, t := range times {
		if t.After(last) {
			last = t
		}
	}
	return last
}

// UpdateKnowledgeRequest defines the partial-update body for PUT /knowledge/:id.
// Omitted fields are left unchanged; an explicit empty description clears the summary.
type UpdateKnowledgeRequest struct {
	// New title; omit to keep it.
	Title *string `json:"title" extensions:"x-agent"`
	// New summary; omit to keep it, empty clears it.
	Description    *string         `json:"description" extensions:"x-agent"`
	CustomMetadata json.RawMessage `json:"custom_metadata"`
}

// UpdateKnowledge godoc
// @Summary      更新知识
// @Description  部分更新知识条目（标题/描述/自定义元数据）；未传字段保持不变，显式传空 description 可清空摘要
// @Tags         知识管理
// @Accept       json
// @Produce      json
// @Param        id       path      string                   true  "知识ID"  extensions(x-agent=knowledge_id)
// @Param        request  body      UpdateKnowledgeRequest   true  "更新字段（均可选）"
// @Success      200      {object}  handler.UpdateKnowledgeResponse  "更新成功"
// @Failure      400      {object}  errors.AppError         "请求参数错误"
// @Failure      409      {object}  errors.AppError         "资料已移动、删除或正在更新"
// @Security     Bearer
// @Security     ApiKeyAuth
// @x-agent      {"id":"knowledge.update","risk":"write","target":"knowledge.get","label":"title"}
// @x-agent-hint "Sets a document's title or summary; a field left out is kept."
// @Router       /knowledge/{id} [put]
func (h *KnowledgeHandler) UpdateKnowledge(c *gin.Context) {
	ctx := c.Request.Context()

	id := secutils.SanitizeForLog(c.Param("id"))
	if id == "" {
		logger.Error(ctx, "Knowledge ID is empty")
		c.Error(errors.NewBadRequestError("Knowledge ID cannot be empty"))
		return
	}

	effCtx, err := h.resolveKnowledgeForDocumentWrite(c, id)
	if err != nil {
		c.Error(err)
		return
	}

	var req UpdateKnowledgeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		logger.Error(ctx, "Failed to parse request parameters", err)
		c.Error(errors.NewBadRequestError(err.Error()))
		return
	}
	knowledge := types.Knowledge{ID: id, CustomMetadata: types.JSON(req.CustomMetadata)}
	if req.Title != nil {
		knowledge.Title = *req.Title
	}
	if req.Description != nil {
		knowledge.Description = *req.Description
		knowledge.DescriptionSpecified = true
	}

	if err := h.kgService.UpdateKnowledge(effCtx, &knowledge); err != nil {
		logger.ErrorWithFields(ctx, err, nil)
		var appErr *errors.AppError
		if goerrors.As(err, &appErr) {
			_ = c.Error(appErr)
		} else {
			_ = c.Error(errors.NewInternalServerError(err.Error()))
		}
		return
	}
	updated, getErr := h.kgService.GetKnowledgeByID(effCtx, id)
	if getErr != nil {
		logger.Warnf(ctx, "Knowledge updated but failed to reload status for %s: %v", id, getErr)
	}
	if updated != nil && !access.HasKBGrant(effCtx, updated.KnowledgeBaseID, updated.TenantID, types.OrgRoleViewer) {
		updated = nil
	}

	logger.Infof(ctx, "Knowledge updated successfully, knowledge ID: %s", id)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Knowledge updated successfully",
		"data":    updated,
	})
}

// RegenerateKnowledgeSummary refreshes a stale summary after chunk or metadata edits.
func (h *KnowledgeHandler) RegenerateKnowledgeSummary(c *gin.Context) {
	ctx := c.Request.Context()
	id := secutils.SanitizeForLog(c.Param("id"))
	if id == "" {
		c.Error(errors.NewBadRequestError("Knowledge ID cannot be empty"))
		return
	}
	_, effCtx, err := h.resolveKnowledgeAndValidateKBAccess(c, id, types.OrgRoleEditor)
	if err != nil {
		c.Error(err)
		return
	}
	knowledge, err := h.kgService.GetKnowledgeByID(effCtx, id)
	if err != nil {
		logger.ErrorWithFields(ctx, err, nil)
		var appErr *errors.AppError
		if goerrors.As(err, &appErr) {
			_ = c.Error(appErr)
		} else {
			_ = c.Error(errors.NewInternalServerError(err.Error()))
		}
		return
	}
	if knowledge.SummaryStatus == "" || knowledge.SummaryStatus == types.SummaryStatusNone {
		knowledge, err = h.kgService.RegenerateKnowledgeSummary(effCtx, id)
	} else {
		err = h.kgService.RequestKnowledgeSummaryRefresh(effCtx, id)
		if err == nil {
			knowledge, err = h.kgService.GetKnowledgeByID(effCtx, id)
		}
	}
	if err != nil {
		logger.ErrorWithFields(ctx, err, nil)
		var appErr *errors.AppError
		if goerrors.As(err, &appErr) {
			_ = c.Error(appErr)
		} else {
			_ = c.Error(errors.NewBadRequestError(err.Error()))
		}
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": knowledge})
}

// UpdateManualKnowledge godoc
// @Summary      更新手工知识
// @Description  更新手工录入的Markdown知识内容
// @Tags         知识管理
// @Accept       json
// @Produce      json
// @Param        id       path      string                       true  "知识ID"  extensions(x-agent=knowledge_id)
// @Param        request  body      types.ManualKnowledgePayload true  "手工知识内容"
// @Success      200      {object}  handler.DataResponse{data=types.Knowledge}       "更新后的知识"
// @Failure      400      {object}  errors.AppError              "请求参数错误"
// @Security     Bearer
// @Security     ApiKeyAuth
// @x-agent      {"id":"knowledge.update_manual","risk":"write","target":"knowledge.get","label":"title"}
// @x-agent-hint "Replaces the whole Markdown of a document created as manual knowledge. Send the complete content, not a diff. status draft keeps it out of search; publish indexes it. Uploaded files cannot be edited this way."
// @Router       /knowledge/manual/{id} [put]
func (h *KnowledgeHandler) UpdateManualKnowledge(c *gin.Context) {
	ctx := c.Request.Context()
	logger.Info(ctx, "Start updating manual knowledge")

	id := secutils.SanitizeForLog(c.Param("id"))
	if id == "" {
		logger.Error(ctx, "Knowledge ID is empty")
		c.Error(errors.NewBadRequestError("Knowledge ID cannot be empty"))
		return
	}

	effCtx, err := h.resolveKnowledgeForDocumentWrite(c, id)
	if err != nil {
		c.Error(err)
		return
	}

	var req types.ManualKnowledgePayload
	if err := c.ShouldBindJSON(&req); err != nil {
		logger.Error(ctx, "Failed to parse manual knowledge update request", err)
		c.Error(errors.NewBadRequestError(err.Error()))
		return
	}

	knowledge, err := h.kgService.UpdateManualKnowledge(effCtx, id, &req)
	if err != nil {
		if appErr, ok := errors.IsAppError(err); ok {
			c.Error(appErr)
			return
		}
		logger.ErrorWithFields(ctx, err, map[string]interface{}{
			"knowledge_id": id,
		})
		c.Error(errors.NewInternalServerError(err.Error()))
		return
	}

	logger.Infof(ctx, "Manual knowledge updated successfully, knowledge ID: %s", id)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    knowledge,
	})
}

// ReparseKnowledgeRequest is the optional body of POST /knowledge/{id}/reparse.
type ReparseKnowledgeRequest struct {
	// ProcessConfig overrides the processing options stored at upload time.
	ProcessConfig *types.KnowledgeProcessOverrides `json:"process_config"`
}

// ReparseKnowledge godoc
// @Summary      重新解析知识
// @Description  删除知识中现有的文档内容并重新解析，使用异步任务方式处理
// @Tags         知识管理
// @Accept       json
// @Produce      json
// @Param        id    path  string                   true   "知识ID"  extensions(x-agent=knowledge_id)
// @Param        body  body  ReparseKnowledgeRequest  false  "可选；不传则沿用上传时的处理配置"
// @Success      200  {object}  handler.DataMessageResponse{data=types.Knowledge}  "重新解析任务已提交"
// @Failure      400  {object}  errors.AppError  "请求参数错误"
// @Failure      403  {object}  errors.AppError  "权限不足"
// @Failure      404  {object}  errors.AppError  "知识不存在"
// @Security     Bearer
// @Security     ApiKeyAuth
// @x-agent      {"id":"knowledge.reparse","risk":"write","target":"knowledge.get","label":"title"}
// @x-agent-hint "Runs in the background; follow it with knowledge.get_parse_progress. Search results change meanwhile."
// @Router       /knowledge/{id}/reparse [post]
func (h *KnowledgeHandler) ReparseKnowledge(c *gin.Context) {
	ctx := c.Request.Context()
	logger.Info(ctx, "Start re-parsing knowledge")

	id := secutils.SanitizeForLog(c.Param("id"))
	if knowledgeID := c.Param("knowledge_id"); knowledgeID != "" {
		id = secutils.SanitizeForLog(knowledgeID)
	}
	if id == "" {
		logger.Error(ctx, "Knowledge ID is empty")
		c.Error(errors.NewBadRequestError("Knowledge ID cannot be empty"))
		return
	}

	// Validate KB access with editor permission (reparse requires write access)
	knowledge, effCtx, err := h.resolveDocumentWriteOperation(c, id)
	if err != nil {
		c.Error(err)
		return
	}
	if c.Param("knowledge_id") != "" && knowledge.KnowledgeBaseID != c.Param("id") {
		_ = c.Error(errors.NewBadRequestError("Knowledge does not belong to the URL knowledge base"))
		return
	}

	// Optional per-reparse parse config override. Empty body keeps the
	// overrides stored at upload time.
	var processOverrides *types.KnowledgeProcessOverrides
	if c.Request.ContentLength != 0 {
		var req ReparseKnowledgeRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			logger.Error(ctx, "Failed to parse reparse request body", err)
			c.Error(errors.NewBadRequestError("Invalid reparse request body").WithDetails(err.Error()))
			return
		}
		processOverrides = req.ProcessConfig
	}

	// Call service to reparse knowledge
	knowledge, err = h.kgService.ReparseKnowledge(effCtx, id, processOverrides)
	if err != nil {
		if appErr, ok := errors.IsAppError(err); ok {
			c.Error(appErr)
			return
		}
		logger.ErrorWithFields(ctx, err, map[string]interface{}{
			"knowledge_id": id,
		})
		c.Error(errors.NewInternalServerError(err.Error()))
		return
	}

	logger.Infof(ctx, "Knowledge reparse task submitted successfully, knowledge ID: %s", id)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Knowledge reparse task submitted",
		"data":    knowledge,
	})
}

// CancelKnowledgeParse godoc
// @Summary      取消知识解析
// @Description  取消进行中的知识解析任务。当前已写入的 chunk / 索引保留，可通过 reparse 接口重新触发解析。已完成 / 已失败 / 删除中的知识不支持取消。
// @Tags         知识管理
// @Accept       json
// @Produce      json
// @Param        id   path      string  true  "知识ID"  extensions(x-agent=knowledge_id)
// @Success      200  {object}  handler.DataMessageResponse{data=types.Knowledge}  "取消已提交"
// @Failure      400  {object}  errors.AppError         "状态不支持取消"
// @Failure      403  {object}  errors.AppError         "权限不足"
// @Failure      404  {object}  errors.AppError         "知识不存在"
// @Security     Bearer
// @Security     ApiKeyAuth
// @x-agent      {"id":"knowledge.cancel_parse","risk":"write","target":"knowledge.get","label":"title"}
// @Router       /knowledge/{id}/cancel-parse [post]
func (h *KnowledgeHandler) CancelKnowledgeParse(c *gin.Context) {
	ctx := c.Request.Context()
	logger.Info(ctx, "Start cancelling knowledge parse")

	id := secutils.SanitizeForLog(c.Param("id"))
	if id == "" {
		logger.Error(ctx, "Knowledge ID is empty")
		c.Error(errors.NewBadRequestError("Knowledge ID cannot be empty"))
		return
	}

	// Editor permission — same gate as ReparseKnowledge / DeleteKnowledge.
	_, effCtx, err := h.resolveKnowledgeAndValidateKBAccess(c, id, types.OrgRoleEditor)
	if err != nil {
		c.Error(err)
		return
	}

	knowledge, err := h.kgService.CancelKnowledgeParse(effCtx, id)
	if err != nil {
		if appErr, ok := errors.IsAppError(err); ok {
			c.Error(appErr)
			return
		}
		logger.ErrorWithFields(ctx, err, map[string]interface{}{
			"knowledge_id": id,
		})
		c.Error(errors.NewInternalServerError(err.Error()))
		return
	}

	logger.Infof(ctx, "Knowledge parse cancelled successfully, knowledge ID: %s", id)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Knowledge parse cancelled",
		"data":    knowledge,
	})
}

// KnowledgeTagBatchRequest sets tags on documents. The editor sends updates;
// the assistant sends knowledge_ids and tag_ids for one knowledge base.
type KnowledgeTagBatchRequest struct {
	// Map of knowledge id to the tag ids that replace its current tags.
	Updates map[string][]string `json:"updates"`
	// Knowledge base the documents belong to.
	KBID string `json:"kb_id" extensions:"x-agent=knowledge_base_id,x-agent-required"`
	// Documents that receive the same tags. Mutually exclusive with updates.
	KnowledgeIDs []string `json:"knowledge_ids" extensions:"x-agent,x-agent-required,x-agent-maximum=20"`
	// Tags to set on every listed document. An empty list clears them.
	TagIDs []string `json:"tag_ids" extensions:"x-agent,x-agent-required,x-agent-maximum=50"`
}

const (
	maxKnowledgeTagBatchDocuments = 20
	maxKnowledgeTagBatchTags      = 50
)

// applyKnowledgeTagBatch turns the list form into the updates map the
// service already stores. An omitted tag_ids with knowledge_ids is refused
// so a partial body cannot clear tags by accident; an empty list still clears.
func applyKnowledgeTagBatch(req *KnowledgeTagBatchRequest) error {
	if len(req.KnowledgeIDs) == 0 {
		if len(req.Updates) == 0 {
			return errors.NewBadRequestError("updates is required")
		}
		return nil
	}
	if len(req.Updates) > 0 {
		return errors.NewBadRequestError("knowledge_ids and updates cannot both be set")
	}
	if req.TagIDs == nil {
		return errors.NewBadRequestError("tag_ids is required when knowledge_ids is set")
	}
	if len(req.KnowledgeIDs) > maxKnowledgeTagBatchDocuments {
		return errors.NewBadRequestError("at most 20 documents")
	}
	if len(req.TagIDs) > maxKnowledgeTagBatchTags {
		return errors.NewBadRequestError("at most 50 tags")
	}
	seen := make(map[string]struct{}, len(req.KnowledgeIDs))
	updates := make(map[string][]string, len(req.KnowledgeIDs))
	for _, id := range req.KnowledgeIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			return errors.NewBadRequestError("knowledge id cannot be empty")
		}
		if _, ok := seen[id]; ok {
			return errors.NewBadRequestError("duplicate knowledge id")
		}
		seen[id] = struct{}{}
		updates[id] = req.TagIDs
	}
	req.Updates = updates
	return nil
}

// UpdateKnowledgeTagBatch godoc
// @Summary      批量更新知识标签
// @Description  批量更新知识条目的标签。传 updates，或传 knowledge_ids 与 tag_ids。可选 kb_id：指定时按该知识库校验编辑权限并用于共享知识库的空间解析
// @Tags         知识管理
// @Accept       json
// @Produce      json
// @Param        request  body      handler.KnowledgeTagBatchRequest  true  "标签更新请求"
// @Success      200      {object}  handler.SuccessResponse  "更新成功"
// @Failure      400      {object}  errors.AppError         "请求参数错误"
// @Security     Bearer
// @Security     ApiKeyAuth
// @x-agent      {"id":"knowledge.set_tags","risk":"write","target":"knowledge_base.get","label":"name","items":{"param":"knowledge_ids","target":"knowledge.get","as":"knowledge_id","label":"title"}}
// @x-agent-hint "Sets the same tags on up to 20 documents in one knowledge base, replacing the tags they have now. To add or remove one tag, read each document's tags with knowledge.get or knowledge.list first and pass the full resulting list. tag_ids come from knowledge_base.list_tags; an empty tag_ids clears every tag. It does not delete documents."
// @Router       /knowledge/tags [put]
func (h *KnowledgeHandler) UpdateKnowledgeTagBatch(c *gin.Context) {
	ctx := c.Request.Context()

	// Ensure tenant ID is in context (service reads it; may be missing if request context was not set by auth)
	tenantID := c.GetUint64(types.TenantIDContextKey.String())
	if tenantID == 0 {
		c.Error(errors.NewUnauthorizedError("Unauthorized"))
		return
	}
	ctx = types.WithExecutionTenant(ctx, tenantID)

	var req KnowledgeTagBatchRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		logger.Error(ctx, "Failed to parse knowledge tag batch request", err)
		c.Error(errors.NewBadRequestError("请求参数不合法").WithDetails(err.Error()))
		return
	}
	if err := applyKnowledgeTagBatch(&req); err != nil {
		_ = c.Error(err)
		return
	}
	// Resolve effective tenant and the authorized KB scope.
	var authorizedKBID string
	if kbID := secutils.SanitizeForLog(req.KBID); kbID != "" {
		_, _, effID, permission, err := h.validateKnowledgeBaseWriteAccessWithKBID(c, kbID)
		if err != nil {
			c.Error(err)
			return
		}
		if permission != types.OrgRoleAdmin && permission != types.OrgRoleEditor {
			c.Error(errors.NewForbiddenError("No permission to update knowledge tags"))
			return
		}
		authorizedKBID = kbID
		ctx = types.WithExecutionTenant(c.Request.Context(), effID)
	} else if len(req.Updates) > 0 {
		// No kb_id: infer from first knowledge ID so shared-KB updates work without client sending kb_id
		var firstKnowledgeID string
		for id := range req.Updates {
			firstKnowledgeID = id
			break
		}
		if firstKnowledgeID != "" {
			knowledge, effCtx, err := h.resolveKnowledgeAndValidateKBAccess(c, firstKnowledgeID, types.OrgRoleEditor)
			if err != nil {
				c.Error(err)
				return
			}
			authorizedKBID = knowledge.KnowledgeBaseID
			ctx = effCtx
		}
	}
	if err := h.requireKBOwnershipOrAdmin(c, authorizedKBID); err != nil {
		_ = c.Error(err)
		return
	}

	if err := h.kgService.UpdateKnowledgeTagBatch(ctx, authorizedKBID, req.Updates); err != nil {
		logger.ErrorWithFields(ctx, err, nil)
		c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
	})
}

// UpdateImageInfo godoc
// @Summary      更新图像信息
// @Description  更新知识分块的图像信息
// @Tags         知识管理
// @Accept       json
// @Produce      json
// @Param        id        path      string  true  "知识ID"
// @Param        chunk_id  path      string  true  "分块ID"
// @Param        request   body      object{image_info=string}  true  "图像信息"
// @Success      200       {object}  handler.MessageResponse     "更新成功"
// @Failure      400       {object}  errors.AppError            "请求参数错误"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /knowledge/image/{id}/{chunk_id} [put]
func (h *KnowledgeHandler) UpdateImageInfo(c *gin.Context) {
	ctx := c.Request.Context()
	logger.Info(ctx, "Start updating image info")

	id := secutils.SanitizeForLog(c.Param("id"))
	if id == "" {
		logger.Error(ctx, "Knowledge ID is empty")
		c.Error(errors.NewBadRequestError("Knowledge ID cannot be empty"))
		return
	}
	chunkID := secutils.SanitizeForLog(c.Param("chunk_id"))
	if chunkID == "" {
		logger.Error(ctx, "Chunk ID is empty")
		c.Error(errors.NewBadRequestError("Chunk ID cannot be empty"))
		return
	}

	_, effCtx, err := h.resolveKnowledgeAndValidateKBAccess(c, id, types.OrgRoleEditor)
	if err != nil {
		c.Error(err)
		return
	}

	var request struct {
		ImageInfo string `json:"image_info"`
	}

	if err := c.ShouldBindJSON(&request); err != nil {
		logger.Error(ctx, "Failed to parse request parameters", err)
		c.Error(errors.NewBadRequestError(err.Error()))
		return
	}

	logger.Infof(ctx, "Updating knowledge chunk, knowledge ID: %s, chunk ID: %s", id, chunkID)
	err = h.kgService.UpdateImageInfo(effCtx, id, chunkID, secutils.SanitizeForLog(request.ImageInfo))
	if err != nil {
		logger.ErrorWithFields(ctx, err, nil)
		var appErr *errors.AppError
		if goerrors.As(err, &appErr) {
			_ = c.Error(appErr)
		} else {
			_ = c.Error(errors.NewInternalServerError(err.Error()))
		}
		return
	}

	logger.Infof(ctx, "Knowledge chunk updated successfully, knowledge ID: %s, chunk ID: %s", id, chunkID)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Knowledge chunk image updated successfully",
	})
}

// SearchKnowledge godoc
// @Summary      Search knowledge
// @Description  Search knowledge files by keyword. Pass recent=true without a keyword to browse recent files. When agent_id is set (shared agent), scope is the agent's configured knowledge bases.
// @Tags         Knowledge
// @Accept       json
// @Produce      json
// @Param        keyword    query     string  false "Keyword to search"
// @Param        offset     query     int     false "Offset for pagination (minimum 0)" minimum(0)
// @Param        limit      query     int     false "Limit for pagination (default 20, maximum 100)" minimum(1) maximum(100)
// @Param        file_types query     string  false "Comma-separated file extensions to filter (e.g., csv,xlsx)"
// @Param        agent_id   query     string  false "Shared agent ID (search within agent's KB scope)"
// @Param        recent     query     bool    false "Return recent files when keyword is empty"
// @Success      200         {object}  handler.KnowledgeSearchKnowledgeResponse     "Search results"
// @Failure      400         {object}  errors.AppError            "Invalid request"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /knowledge/search [get]
func (h *KnowledgeHandler) SearchKnowledge(c *gin.Context) {
	ctx := c.Request.Context()
	if userID, ok := c.Get(types.UserIDContextKey.String()); ok {
		ctx = context.WithValue(ctx, types.UserIDContextKey, userID)
	}
	// Accept both ?keyword= (legacy / upstream name) and ?query= (what most
	// MCP / agent integrations send). Empty input is only valid for an explicit
	// recent-file browse request; ordinary callers still get a clear 400 instead
	// of silently receiving the same newest cards for every missing query.
	keyword := c.Query("keyword")
	if keyword == "" {
		keyword = c.Query("query")
	}
	recent, _ := strconv.ParseBool(c.DefaultQuery("recent", "false"))
	if strings.TrimSpace(keyword) == "" && !recent {
		c.Error(errors.NewBadRequestError("missing search keyword: pass ?keyword=... or ?query=..."))
		return
	}
	keyword = strings.TrimSpace(keyword)
	offset, limit, ok := parseOffsetPagination(c)
	if !ok {
		return
	}

	var fileTypes []string
	if fileTypesStr := c.Query("file_types"); fileTypesStr != "" {
		for _, ft := range strings.Split(fileTypesStr, ",") {
			ft = strings.TrimSpace(ft)
			if ft != "" {
				fileTypes = append(fileTypes, ft)
			}
		}
	}

	agentID := c.Query("agent_id")
	if agentID != "" {
		agent, err := resolveSharedAgentForRequest(c, agentID, h.agentShareService)
		if err != nil {
			_ = c.Error(err)
			return
		}
		sourceTenantID := agent.TenantID
		ctx = access.WithSharedAgent(ctx, agent)
		scope := types.NewSharedAgentKBScope(agent)
		if scope.IsEmpty() {
			c.JSON(http.StatusOK, gin.H{
				"success":  true,
				"data":     []interface{}{},
				"has_more": false,
				"total":    0,
			})
			return
		}
		var scopes []types.KnowledgeSearchScope
		if !scope.IsAll() {
			for _, kbID := range scope.IDs() {
				if kbID != "" {
					scopes = append(scopes, types.KnowledgeSearchScope{TenantID: sourceTenantID, KBID: kbID})
				}
			}
		}
		if scope.IsAll() {
			kbs, err := h.kbService.ListKnowledgeBasesByTenantID(ctx, sourceTenantID)
			if err != nil {
				logger.ErrorWithFields(ctx, err, nil)
				c.Error(errors.NewInternalServerError("Failed to list knowledge bases").WithDetails(err.Error()))
				return
			}
			for _, kb := range filterKnowledgeBasesForSharedAgent(kbs, agent) {
				if kb.Type == types.KnowledgeBaseTypeDocument {
					scopes = append(scopes, types.KnowledgeSearchScope{TenantID: kb.TenantID, KBID: kb.ID})
				}
			}
		}
		scopes = filterKnowledgeSearchScopesForAPIKey(ctx, scopes)
		if len(scopes) == 0 {
			c.JSON(http.StatusOK, gin.H{
				"success":  true,
				"data":     []interface{}{},
				"has_more": false,
				"total":    0,
			})
			return
		}
		knowledges, hasMore, total, err := h.kgService.SearchKnowledgeForScopes(ctx, scopes, keyword, offset, limit, fileTypes)
		if err != nil {
			logger.ErrorWithFields(ctx, err, nil)
			c.Error(errors.NewInternalServerError("Failed to search knowledge").WithDetails(err.Error()))
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"success":  true,
			"data":     knowledges,
			"has_more": hasMore,
			"total":    total,
		})
		return
	}

	if scopes, restricted := tenantAPIKeySearchScopes(ctx); restricted {
		if len(scopes) == 0 {
			c.JSON(http.StatusOK, gin.H{
				"success":  true,
				"data":     []interface{}{},
				"has_more": false,
				"total":    0,
			})
			return
		}
		knowledges, hasMore, total, err := h.kgService.SearchKnowledgeForScopes(ctx, scopes, keyword, offset, limit, fileTypes)
		if err != nil {
			logger.ErrorWithFields(ctx, err, nil)
			c.Error(errors.NewInternalServerError("Failed to search knowledge").WithDetails(err.Error()))
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"success":  true,
			"data":     knowledges,
			"has_more": hasMore,
			"total":    total,
		})
		return
	}

	// Default: own + shared KBs
	knowledges, hasMore, total, err := h.kgService.SearchKnowledge(ctx, keyword, offset, limit, fileTypes)
	if err != nil {
		logger.ErrorWithFields(ctx, err, nil)
		c.Error(errors.NewInternalServerError("Failed to search knowledge").WithDetails(err.Error()))
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success":  true,
		"data":     knowledges,
		"has_more": hasMore,
		"total":    total,
	})
}

// MoveKnowledgeRequest defines the request for moving knowledge items
type MoveKnowledgeRequest struct {
	// Documents to move.
	KnowledgeIDs []string `json:"knowledge_ids" binding:"required,min=1" extensions:"x-agent,x-agent-maximum=20"`
	// Knowledge base the documents are in now.
	SourceKBID string `json:"source_kb_id"  binding:"required" extensions:"x-agent=source_knowledge_base_id"`
	// Knowledge base to move them to.
	TargetKBID string `json:"target_kb_id"  binding:"required" extensions:"x-agent=knowledge_base_id"`
	// reuse_vectors keeps the embeddings; reparse processes the documents again.
	Mode          string    `json:"mode"          binding:"required,oneof=reuse_vectors reparse" enums:"reuse_vectors,reparse" extensions:"x-agent"`
	RequestID     string    `json:"request_id,omitempty"`
	SourceVersion time.Time `json:"source_version,omitempty"`
}

// MoveKnowledgeResponse defines the response for move knowledge
type MoveKnowledgeResponse struct {
	TaskID         string `json:"task_id" extensions:"x-agent"`
	SourceKBID     string `json:"source_kb_id"`
	TargetKBID     string `json:"target_kb_id"`
	KnowledgeCount int    `json:"knowledge_count" extensions:"x-agent"`
	Message        string `json:"message"`
}

// MoveKnowledge moves knowledge items from one knowledge base to another (async task).
//
// MoveKnowledge godoc
// @Summary      移动知识到其他知识库
// @Description  将一条或多条知识从源知识库移动到目标知识库（异步），返回任务 ID 用于查询进度
// @Tags         知识
// @Accept       json
// @Produce      json
// @Param        request  body      handler.MoveKnowledgeRequest  true  "{source_kb_id, target_kb_id, knowledge_ids}"
// @Success      200      {object}  handler.DataResponse{data=handler.MoveKnowledgeResponse}  "任务信息"
// @Failure      400      {object}  errors.AppError                "请求参数错误"
// @Security     Bearer
// @Security     ApiKeyAuth
// @x-agent      {"id":"knowledge.move","risk":"write","target":"knowledge_base.get","label":"name","items":{"param":"knowledge_ids","target":"knowledge.get","as":"knowledge_id","label":"title"}}
// @x-agent-hint "Moves up to 20 documents to another knowledge base of the same workspace; knowledge_base_id is the destination, from knowledge_base.list_move_targets. Runs in the background; follow with knowledge.get_move_progress."
// @Router       /knowledge/move [post]
func (h *KnowledgeHandler) MoveKnowledge(c *gin.Context) {
	ctx := c.Request.Context()

	var req MoveKnowledgeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		logger.Error(ctx, "MoveKnowledge: failed to parse request", err)
		c.Error(errors.NewBadRequestError("Invalid request parameters: " + err.Error()))
		return
	}

	// Validate source != target
	if req.SourceKBID == req.TargetKBID {
		c.Error(errors.NewBadRequestError("Source and target knowledge base cannot be the same"))
		return
	}

	tenantID, exists := c.Get(types.TenantIDContextKey.String())
	if !exists {
		c.Error(errors.NewUnauthorizedError("Unauthorized"))
		return
	}
	if err := requireTenantAPIKeyKnowledgeBases(ctx, req.SourceKBID, req.TargetKBID); err != nil {
		c.Error(err)
		return
	}

	// Validate source KB
	sourceKB, err := h.kbService.GetKnowledgeBaseByID(ctx, req.SourceKBID)
	if err != nil {
		if goerrors.Is(err, repository.ErrKnowledgeBaseNotFound) {
			c.Error(errors.NewNotFoundError("Source knowledge base not found"))
			return
		}
		c.Error(errors.NewInternalServerError(err.Error()))
		return
	}
	if sourceKB.TenantID != tenantID.(uint64) {
		c.Error(errors.NewForbiddenError("No permission to access source knowledge base"))
		return
	}
	if err := h.requireKBOwnershipOrAdmin(c, req.SourceKBID); err != nil {
		c.Error(err)
		return
	}

	// Validate target KB
	targetKB, err := h.kbService.GetKnowledgeBaseByID(ctx, req.TargetKBID)
	if err != nil {
		if goerrors.Is(err, repository.ErrKnowledgeBaseNotFound) {
			c.Error(errors.NewNotFoundError("Target knowledge base not found"))
			return
		}
		c.Error(errors.NewInternalServerError(err.Error()))
		return
	}
	if targetKB.TenantID != tenantID.(uint64) {
		c.Error(errors.NewForbiddenError("No permission to access target knowledge base"))
		return
	}
	if err := h.requireKBOwnershipOrAdmin(c, req.TargetKBID); err != nil {
		c.Error(err)
		return
	}

	// Resolve explicit write grants independently for both body IDs.
	if _, _, _, _, err := h.validateKnowledgeBaseWriteAccessWithKBID(c, req.SourceKBID); err != nil {
		_ = c.Error(err)
		return
	}
	if _, _, _, _, err := h.validateKnowledgeBaseWriteAccessWithKBID(c, req.TargetKBID); err != nil {
		_ = c.Error(err)
		return
	}
	taskID, err := knowledgeMoveTaskID(tenantID.(uint64), req)
	if err != nil {
		c.Error(errors.NewBadRequestError(err.Error()))
		return
	}
	ctx, err = access.WithKBTransfer(c.Request.Context(), sourceKB, targetKB, access.KBTransferMove, taskID, false)
	if err != nil {
		_ = c.Error(kbAccessHTTPError(err))
		return
	}
	if req.RequestID != "" && h.readExistingMoveReceipt(c, ctx, taskID, req) {
		return
	}
	tenant, _ := ctx.Value(types.TenantInfoContextKey).(*types.Tenant)
	if err := access.ValidateKBTransferCompatibility(sourceKB,
		targetKB,
		access.KBTransferMove,
		req.Mode,
		tenant); err != nil {
		_ = c.Error(errors.NewBadRequestError(err.Error()))
		return
	}
	uniqueIDs := make([]string, 0, len(req.KnowledgeIDs))
	seen := make(map[string]bool, len(req.KnowledgeIDs))
	for _, id := range req.KnowledgeIDs {
		if strings.TrimSpace(id) == "" {
			_ = c.Error(errors.NewBadRequestError("Knowledge ID cannot be empty"))
			return
		}
		if !seen[id] {
			seen[id] = true
			uniqueIDs = append(uniqueIDs, id)
		}
	}
	req.KnowledgeIDs = uniqueIDs

	// Validate all knowledge IDs belong to source KB and are in completed status
	for _, kID := range req.KnowledgeIDs {
		knowledge, err := h.kgService.GetKnowledgeByID(ctx, kID)
		if err != nil {
			c.Error(errors.NewBadRequestError(fmt.Sprintf("Knowledge item %s not found", kID)))
			return
		}
		if req.RequestID != "" && knowledge != nil && knowledge.ID == kID && knowledge.TenantID == tenantID.(uint64) {
			if service.MatchesKnowledgeMove(ctx, knowledge, sourceKB, targetKB, req.Mode) {
				continue
			}
			if !knowledge.UpdatedAt.Equal(req.SourceVersion) {
				if !h.readExistingMoveReceipt(c, ctx, taskID, req) {
					c.Error(errors.NewConflictError("资料已变化，请重新打开后确认移动"))
				}
				return
			}
		}
		if knowledge == nil || knowledge.ID != kID || knowledge.TenantID != tenantID.(uint64) ||
			knowledge.KnowledgeBaseID != req.SourceKBID {
			_ = c.Error(
				errors.NewBadRequestError(
					fmt.Sprintf("Knowledge item %s does not belong to the source knowledge base", kID),
				),
			)
			return
		}
		if knowledge.ParseStatus != types.ParseStatusCompleted {
			c.Error(errors.NewBadRequestError(fmt.Sprintf("Knowledge item %s is not in completed status (current: %s)", kID, knowledge.ParseStatus)))
			return
		}
	}

	// Create move payload
	payload := types.KnowledgeMovePayload{
		TenantID:     tenantID.(uint64),
		TaskID:       taskID,
		KnowledgeIDs: req.KnowledgeIDs,
		SourceKBID:   req.SourceKBID,
		TargetKBID:   req.TargetKBID,
		Mode:         req.Mode,
		Initiator:    types.TaskInitiatorFromContext(ctx),
		Language:     types.LanguageFromContextOrDefault(ctx),
	}
	langfuse.InjectTracing(ctx, &payload)

	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		logger.Errorf(ctx, "MoveKnowledge: failed to marshal payload: %v", err)
		c.Error(errors.NewInternalServerError("Failed to create task"))
		return
	}

	// Enqueue move task
	options := []asynq.Option{asynq.TaskID(taskID), asynq.Queue(types.QueueMaintenance),
		asynq.MaxRetry(3), asynq.Timeout(2 * time.Hour)}
	if req.RequestID != "" {
		if h.readExistingMoveReceipt(c, ctx, taskID, req) {
			return
		}
		options = append(options, asynq.Retention(24*time.Hour))
	}
	task := asynq.NewTask(types.TypeKnowledgeMove, payloadBytes, options...)
	info, err := h.asynqClient.Enqueue(task)
	if err != nil && (req.RequestID == "" || !goerrors.Is(err, asynq.ErrTaskIDConflict)) {
		logger.Errorf(ctx, "MoveKnowledge: failed to enqueue task: %v", err)
		c.Error(errors.NewInternalServerError("Failed to enqueue task"))
		return
	}

	if info != nil {
		logger.Infof(ctx, "MoveKnowledge: task enqueued: %s, asynq_id: %s, source: %s, target: %s, count: %d",
			taskID, info.ID, secutils.SanitizeForLog(req.SourceKBID), secutils.SanitizeForLog(req.TargetKBID), len(req.KnowledgeIDs))
	}

	// Save initial progress
	initialProgress := &types.KnowledgeMoveProgress{
		TaskID:     taskID,
		SourceKBID: req.SourceKBID,
		TargetKBID: req.TargetKBID,
		Status:     types.KBCloneStatusPending,
		Total:      len(req.KnowledgeIDs),
		Progress:   0,
		Message:    "Task queued, waiting to start...",
		CreatedAt:  time.Now().Unix(),
		UpdatedAt:  time.Now().Unix(),
	}
	if err := h.kgService.SaveKnowledgeMoveProgress(ctx, initialProgress); err != nil {
		logger.Warnf(ctx, "MoveKnowledge: failed to save initial progress: %v", err)
	}

	writeMoveReceipt(c, taskID, req)
}

// GetKnowledgeMoveProgress retrieves the progress of a knowledge move task.
//
// GetKnowledgeMoveProgress godoc
// @Summary      获取知识移动进度
// @Description  按任务 ID 查询移动进度
// @Tags         知识
// @Produce      json
// @Param        task_id  path      string                       true  "移动任务 ID"  extensions(x-agent)
// @Success      200      {object}  handler.DataResponse{data=types.KnowledgeMoveProgress}  "进度信息"
// @Failure      404      {object}  errors.AppError              "任务不存在"
// @Security     Bearer
// @Security     ApiKeyAuth
// @x-agent      {"id":"knowledge.get_move_progress","risk":"read"}
// @Router       /knowledge/move/progress/{task_id} [get]
func (h *KnowledgeHandler) GetKnowledgeMoveProgress(c *gin.Context) {
	ctx := c.Request.Context()

	taskID := c.Param("task_id")
	if taskID == "" {
		c.Error(errors.NewBadRequestError("Task ID cannot be empty"))
		return
	}
	if err := requireTaskProgressTenant(ctx, taskID); err != nil {
		c.Error(err)
		return
	}

	progress, err := h.kgService.GetKnowledgeMoveProgress(ctx, taskID)
	if err != nil {
		logger.ErrorWithFields(ctx, err, nil)
		c.Error(err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    progress,
	})
}

// parseCommaSeparatedTagIDs splits a comma-separated string of tag IDs and
// filters out empty strings and the "__untagged__" sentinel value.
func parseCommaSeparatedTagIDs(raw string) []string {
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	result := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" || p == "__untagged__" {
			continue
		}
		result = append(result, p)
	}
	return result
}

// parseFilterTime parses a query-string timestamp accepted by knowledge list
// filters. It supports RFC3339, RFC3339 with milliseconds, and the date-only
// "2006-01-02" form (interpreted at start of day in the local timezone).
func parseFilterTime(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, nil
	}
	layouts := []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05", "2006-01-02"}
	var lastErr error
	for _, layout := range layouts {
		if t, err := time.ParseInLocation(layout, raw, time.Local); err == nil {
			return t, nil
		} else {
			lastErr = err
		}
	}
	return time.Time{}, lastErr
}

type batchReparseKnowledgeRequest struct {
	// Knowledge base the documents belong to.
	KBID string `json:"kb_id" binding:"required" extensions:"x-agent=knowledge_base_id"`
	// Documents to reparse.
	IDs           []string                         `json:"ids" binding:"required" extensions:"x-agent=knowledge_ids"`
	ProcessConfig *types.KnowledgeProcessOverrides `json:"process_config,omitempty"`
}

// BatchReparseKnowledge godoc
// @Summary      批量重新解析知识
// @Description  按 ID 列表批量重新解析单个知识库下的多个知识条目
// @Tags         知识管理
// @Accept       json
// @Produce      json
// @Param        request  body      batchReparseKnowledgeRequest  true  "批量重解析请求"
// @Success      200      {object}  handler.SubmittedTaskResponse  "任务已提交"
// @Failure      400      {object}  errors.AppError               "请求参数错误"
// @Failure      403      {object}  errors.AppError               "权限不足"
// @Security     Bearer
// @Security     ApiKeyAuth
// @x-agent      {"id":"knowledge.batch_reparse","risk":"write","target":"knowledge_base.get","label":"name"}
// @x-agent-hint "Reparses several documents of one knowledge base in the background; check them afterwards with knowledge.list parse_status. Search results change meanwhile."
// @Router       /knowledge/batch-reparse [post]
func (h *KnowledgeHandler) BatchReparseKnowledge(c *gin.Context) {
	ctx := c.Request.Context()
	// The scoped alias supplies the KB in the URL; the canonical route still
	// requires kb_id in the body. Keep binding validation for both forms.
	req := batchReparseKnowledgeRequest{KBID: c.Param("id")}

	if err := c.ShouldBindJSON(&req); err != nil {
		logger.Errorf(ctx, "failed to parse batch reparse knowledge request: %v", err)
		c.Error(errors.NewBadRequestError("invalid batch reparse knowledge request parameters"))
		return
	}
	if kbID := c.Param("id"); kbID != "" && req.KBID != kbID {
		_ = c.Error(errors.NewBadRequestError("kb_id does not match the URL knowledge base"))
		return
	}

	seen := make(map[string]struct{}, len(req.IDs))
	ids := make([]string, 0, len(req.IDs))
	for _, raw := range req.IDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}

	if len(ids) == 0 {
		c.Error(errors.NewBadRequestError("no knowledge IDs provided for batch reparse"))
		return
	}
	const maxBatch = 200
	if len(ids) > maxBatch {
		c.Error(errors.NewBadRequestError(fmt.Sprintf("too many ids (max %d per batch)", maxBatch)))
		return
	}

	_, kbID, effectiveTenantID, permission, err := h.validateKnowledgeBaseWriteAccessWithKBID(c, req.KBID)
	if err != nil {
		c.Error(err)
		return
	}
	if permission != types.OrgRoleAdmin && permission != types.OrgRoleEditor {
		c.Error(errors.NewForbiddenError("no permission to reparse knowledge in this kb"))
		return
	}
	if err := h.requireKBOwnershipOrAdmin(c, kbID); err != nil {
		_ = c.Error(err)
		return
	}
	ctx = types.WithExecutionTenant(c.Request.Context(), effectiveTenantID)

	knowledgeList, err := h.kgService.GetKnowledgeBatch(ctx, effectiveTenantID, ids)
	if err != nil {
		logger.Errorf(ctx, "failed to get knowledge batch, kb_id: %s, size: %d, err: %v", kbID, len(ids), err)
		c.Error(errors.NewInternalServerError("failed to get knowledge batch"))
		return
	}
	if len(knowledgeList) != len(ids) {
		c.Error(errors.NewBadRequestError("some knowledge entries were not found"))
		return
	}
	for _, k := range knowledgeList {
		if err := access.RejectMovingKnowledge(k); err != nil {
			_ = c.Error(err)
			return
		}
		if k.KnowledgeBaseID != kbID {
			c.Error(errors.NewBadRequestError(
				fmt.Sprintf("Knowledge %s does not belong to knowledge base %s",
					secutils.SanitizeForLog(k.ID), secutils.SanitizeForLog(kbID))))
			return
		}
	}

	taskID, err := h.enqueueKnowledgeListReparse(ctx, effectiveTenantID, kbID, ids, req.ProcessConfig)
	if err != nil {
		logger.Errorf(ctx, "Failed to enqueue batch knowledge reparse task: %v", err)
		c.Error(errors.NewInternalServerError("Failed to enqueue batch reparse task"))
		return
	}

	logger.Infof(ctx, "Batch knowledge reparse task enqueued: %s, kb_id: %s, count: %d",
		taskID, secutils.SanitizeForLog(kbID), len(ids))

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Batch reparse task submitted",
		"data": gin.H{
			"task_id":       taskID,
			"reparse_count": len(ids),
		},
	})
}

// RebuildIndexRequest is the optional body of
// POST /knowledge-bases/{id}/rebuild-index.
type RebuildIndexRequest struct {
	// Mode is "reparse" (the default) or "reembed".
	Mode string `json:"mode" enums:"reparse,reembed"`
}

// RebuildKnowledgeBaseIndex godoc
// @Summary      重建整个知识库的索引
// @Description  索引策略变更后，把知识库下全部文档提交重新解析。前端知识库设置弹窗
// @Description  (KnowledgeBaseEditorModal) 在保存新策略后调用此接口，此前该路由在后端缺失，调用返回 404。
// @Description  mode=reembed rebuilds the index entries from the stored chunks and generated
// @Description  questions instead, calling only the embedding model (no re-parse, no LLM or VLM calls).
// @Tags         知识管理
// @Accept       json
// @Produce      json
// @Param        id       path      string               true   "知识库ID"
// @Param        request  body      RebuildIndexRequest  false  "Rebuild mode, defaults to reparse"
// @Success      200  {object}  handler.DataResponse  "任务已提交"
// @Failure      400  {object}  errors.AppError       "请求参数错误"
// @Failure      403  {object}  errors.AppError       "权限不足"
// @Failure      404  {object}  errors.AppError       "知识库不存在"
// @Failure      409  {object}  errors.AppError       "有文档正在迁移中"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /knowledge-bases/{id}/rebuild-index [post]
func (h *KnowledgeHandler) RebuildKnowledgeBaseIndex(c *gin.Context) {
	kbID := strings.TrimSpace(c.Param("id"))
	if kbID == "" {
		_ = c.Error(errors.NewBadRequestError("knowledge base id is required"))
		return
	}

	_, _, effectiveTenantID, permission, err := h.validateKnowledgeBaseWriteAccessWithKBID(c, kbID)
	if err != nil {
		_ = c.Error(err)
		return
	}
	if permission != types.OrgRoleAdmin && permission != types.OrgRoleEditor {
		_ = c.Error(errors.NewForbiddenError("no permission to rebuild index of this knowledge base"))
		return
	}
	if err := h.requireKBOwnershipOrAdmin(c, kbID); err != nil {
		_ = c.Error(err)
		return
	}
	mode, err := rebuildIndexMode(c)
	if err != nil {
		_ = c.Error(err)
		return
	}
	ctx := types.WithExecutionTenant(c.Request.Context(), effectiveTenantID)

	knowledges, err := h.kgService.ListKnowledgeByKnowledgeBaseID(ctx, kbID)
	if err != nil {
		logger.Errorf(ctx, "failed to list knowledge for rebuild-index, kb_id: %s, err: %v",
			secutils.SanitizeForLog(kbID), err)
		_ = c.Error(errors.NewInternalServerError("failed to list knowledge of the knowledge base"))
		return
	}
	ids := make([]string, 0, len(knowledges))
	for _, k := range knowledges {
		if k == nil || strings.TrimSpace(k.ID) == "" {
			continue
		}
		// Same admission rule as /knowledge/batch-reparse: fail visibly
		// instead of silently dropping a document that is mid-move.
		if err := access.RejectMovingKnowledge(k); err != nil {
			_ = c.Error(err)
			return
		}
		ids = append(ids, k.ID)
	}
	if len(ids) == 0 {
		_ = c.Error(errors.NewBadRequestError("no documents to rebuild in this knowledge base"))
		return
	}

	// Keep the per-task admission cap of /knowledge/batch-reparse.
	const maxBatch = 200
	taskIDs := make([]string, 0, (len(ids)+maxBatch-1)/maxBatch)
	for start := 0; start < len(ids); start += maxBatch {
		end := start + maxBatch
		if end > len(ids) {
			end = len(ids)
		}
		var taskID string
		if mode == types.RebuildIndexModeReembed {
			taskID, err = h.enqueueKnowledgeListReembed(ctx, effectiveTenantID, kbID, ids[start:end])
		} else {
			taskID, err = h.enqueueKnowledgeListReparse(ctx, effectiveTenantID, kbID, ids[start:end], nil)
		}
		if err != nil {
			logger.Errorf(ctx, "failed to enqueue rebuild-index task, kb_id: %s, err: %v",
				secutils.SanitizeForLog(kbID), err)
			_ = c.Error(errors.NewInternalServerError("failed to enqueue rebuild index task"))
			return
		}
		taskIDs = append(taskIDs, taskID)
	}

	logger.Infof(ctx, "Rebuild index tasks enqueued: kb_id: %s, mode: %s, documents: %d, tasks: %d",
		secutils.SanitizeForLog(kbID), mode, len(ids), len(taskIDs))

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Rebuild index tasks submitted",
		"data": gin.H{
			"document_count": len(ids),
			"task_ids":       taskIDs,
			"mode":           mode,
		},
	})
}

// BackfillWikiIndex godoc
// @Summary      从已解析资料生成 Wiki 索引
// @Tags         Wiki
// @Produce      json
// @Param        id path string true "知识库 ID"
// @Success      202 {object} object{success=bool,data=object{document_count=int}}
// @Security     Bearer
// @Router       /knowledge-bases/{id}/wiki-index [post]
func (h *KnowledgeHandler) BackfillWikiIndex(c *gin.Context) {
	kbID := c.Param("id")
	kb, _, tenantID, _, err := h.validateKnowledgeBaseWriteAccessWithKBID(c, kbID)
	if err != nil {
		_ = c.Error(err)
		return
	}
	if err := h.requireKBOwnershipOrAdmin(c, kbID); err != nil {
		_ = c.Error(err)
		return
	}
	ctx := types.WithExecutionTenant(c.Request.Context(), tenantID)
	count, err := h.kgService.BackfillWikiIndex(ctx, kb)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"success": true, "data": gin.H{"document_count": count}})
}

func requireTenantAPIKeyKnowledgeBase(ctx context.Context, kbID string) error {
	return requireTenantAPIKeyKnowledgeBases(ctx, kbID)
}

func requireTenantAPIKeyKnowledgeBases(ctx context.Context, kbIDs ...string) error {
	return types.AuthorizeTenantAPIKeyKnowledgeBases(ctx, kbIDs...)
}

func tenantAPIKeyAllowedKBSet(ctx context.Context) map[string]bool {
	scope, ok := types.TenantAPIKeyScopeFromContext(ctx)
	if !ok || !scope.IsKnowledgeBaseRestricted() {
		return nil
	}
	allowed := make(map[string]bool, len(scope.KnowledgeBaseIDs))
	for _, id := range scope.KnowledgeBaseIDs {
		allowed[id] = true
	}
	return allowed
}

func intersectKBAllowSet(base, restrict map[string]bool) map[string]bool {
	if restrict == nil {
		return base
	}
	if base == nil {
		return restrict
	}
	out := make(map[string]bool)
	for id := range base {
		if restrict[id] {
			out[id] = true
		}
	}
	return out
}

func filterKnowledgesByKBAllowSet(knowledges []*types.Knowledge, allowed map[string]bool) []*types.Knowledge {
	if allowed == nil {
		return knowledges
	}
	filtered := make([]*types.Knowledge, 0, len(knowledges))
	for _, k := range knowledges {
		if k != nil && allowed[k.KnowledgeBaseID] {
			filtered = append(filtered, k)
		}
	}
	return filtered
}

func filterKnowledgeSearchScopesForAPIKey(ctx context.Context, scopes []types.KnowledgeSearchScope) []types.KnowledgeSearchScope {
	allowed := tenantAPIKeyAllowedKBSet(ctx)
	if allowed == nil {
		return scopes
	}
	filtered := make([]types.KnowledgeSearchScope, 0, len(scopes))
	for _, scope := range scopes {
		if allowed[scope.KBID] {
			filtered = append(filtered, scope)
		}
	}
	return filtered
}

func tenantAPIKeySearchScopes(ctx context.Context) ([]types.KnowledgeSearchScope, bool) {
	scope, ok := types.TenantAPIKeyScopeFromContext(ctx)
	if !ok || !scope.IsKnowledgeBaseRestricted() {
		return nil, false
	}
	tenantID, ok := types.TenantIDFromContext(ctx)
	if !ok || tenantID == 0 {
		return nil, true
	}
	scopes := make([]types.KnowledgeSearchScope, 0, len(scope.KnowledgeBaseIDs))
	for _, kbID := range scope.KnowledgeBaseIDs {
		scopes = append(scopes, types.KnowledgeSearchScope{TenantID: tenantID, KBID: kbID})
	}
	return scopes, true
}
