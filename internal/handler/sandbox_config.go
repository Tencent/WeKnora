package handler

import (
	"context"
	stderrors "errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/sandbox"
	"github.com/Tencent/WeKnora/internal/types"
)

type sandboxConfigService interface {
	Create(context.Context, uint64, service.CreateSandboxConfigInput) (*types.TenantSandboxConfigEntity, error)
	List(context.Context, uint64) ([]*types.TenantSandboxConfigEntity, error)
	Get(context.Context, uint64, string) (*types.TenantSandboxConfigEntity, error)
	Update(context.Context, uint64, string, service.UpdateSandboxConfigInput) (*types.TenantSandboxConfigEntity, error)
	Delete(context.Context, uint64, string, bool) error
	Inventory(context.Context, uint64, string) (service.SandboxInventory, error)
	ListUserMachines(context.Context, uint64, string) ([]service.UserMachineView, error)
	ReleaseUserMachine(context.Context, uint64, string, string) error
	WorkspaceScriptsDisabled(context.Context, uint64) (bool, error)
	SetWorkspaceScriptsDisabled(context.Context, uint64, bool) error
	QueryTemplates(context.Context, uint64, service.SandboxTemplateQueryInput) (*service.SandboxTemplateCatalog, error)
}

type sandboxTemplateQueryRequest struct {
	Config          *types.TenantSandboxConfig `json:"config"`
	ConfigID        string                     `json:"config_id,omitempty"`
	EnsureStandard  bool                       `json:"ensure_standard"`
	ReplaceStandard bool                       `json:"replace_standard"`
	EnsureDesktop   bool                       `json:"ensure_desktop"`
	ReplaceDesktop  bool                       `json:"replace_desktop"`
}

// QueryTemplates returns the templates visible through an unsaved workspace
// connection. ensure_standard / ensure_desktop start a build only when that
// WeKnora template is missing and the catalog does not already show a failed
// first-party template: a terminally failed build waits for the explicit
// replace action so queries cannot trigger one build after another (issue
// #7028).
// replace_standard / replace_desktop rebuild it so a new spec (DNS, image)
// can take effect. Replace requires config_id or the unsaved config payload.
func (h *SandboxConfigHandler) QueryTemplates(c *gin.Context) {
	if h.liteHidden(c, false) {
		return
	}
	var req sandboxTemplateQueryRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	result, err := h.service.QueryTemplates(c.Request.Context(), sandboxConfigTenantID(c),
		service.SandboxTemplateQueryInput{
			Config:          req.Config,
			ConfigID:        req.ConfigID,
			EnsureStandard:  req.EnsureStandard,
			ReplaceStandard: req.ReplaceStandard,
			EnsureDesktop:   req.EnsureDesktop,
			ReplaceDesktop:  req.ReplaceDesktop,
		})
	if err != nil {
		if respondSandboxConfigRefusal(c, err) {
			return
		}
		respondSandboxConfigServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": result})
}

type SandboxConfigHandler struct {
	service sandboxConfigService
	desktop bool
}

func NewSandboxConfigHandler(
	service *service.TenantSandboxConfigService,
	host service.HostSandboxManager,
) *SandboxConfigHandler {
	return &SandboxConfigHandler{service: service, desktop: host.Desktop}
}

// liteHidden answers every sandbox-config route on Lite: the desktop build has
// no remote sandboxes. Listing succeeds empty so shared pages still load, and
// still reports the workspace script policy, which Lite's host sandbox obeys.
func (h *SandboxConfigHandler) liteHidden(c *gin.Context, list bool) bool {
	if !h.desktop {
		return false
	}
	if list {
		disabled, err := h.service.WorkspaceScriptsDisabled(c.Request.Context(), sandboxConfigTenantID(c))
		if err != nil {
			_ = c.Error(err)
			return true
		}
		c.JSON(http.StatusOK, gin.H{"success": true, "data": []any{}, "workspace_scripts_disabled": disabled})
		return true
	}
	_ = c.Error(apperrors.NewNotFoundError("sandbox configs are not available in Lite"))
	return true
}

type sandboxConfigRequest struct {
	Name        string                     `json:"name" binding:"required"`
	Description string                     `json:"description,omitempty"`
	Config      *types.TenantSandboxConfig `json:"config"`
}

// sandboxConfigResponse is the only outward projection of stored configs, so a
// new read path cannot accidentally return decrypted credentials.
type sandboxConfigResponse struct {
	ID          string                     `json:"id"`
	Name        string                     `json:"name"`
	Description string                     `json:"description,omitempty"`
	SandboxType string                     `json:"sandbox_type"`
	Config      *types.TenantSandboxConfig `json:"config"`
	CreatedAt   time.Time                  `json:"created_at"`
	UpdatedAt   time.Time                  `json:"updated_at"`
}

func sandboxConfigTenantID(c *gin.Context) uint64 {
	return c.GetUint64(types.TenantIDContextKey.String())
}

func toSandboxConfigResponse(e *types.TenantSandboxConfigEntity) sandboxConfigResponse {
	if e == nil {
		return sandboxConfigResponse{}
	}
	return sandboxConfigResponse{
		ID:          e.ID,
		Name:        e.Name,
		Description: e.Description,
		SandboxType: e.SandboxType,
		Config:      types.SandboxConfigForResponse(e.Config, true),
		CreatedAt:   e.CreatedAt,
		UpdatedAt:   e.UpdatedAt,
	}
}

// respondSandboxesStillLive carries the exact inventory that refused the write;
// recomputing it could race and show the admin a different reason.
func respondSandboxesStillLive(c *gin.Context, inv service.SandboxInventory) {
	c.JSON(http.StatusConflict, gin.H{
		"success": false,
		"error": gin.H{
			"code":    "sandboxes_still_live",
			"message": "该配置仍有运行中或已暂停的沙箱，请先结束或删除相关会话，或新建一份配置",
			"data":    inv,
		},
	})
}

func respondSandboxInventoryUnverifiable(c *gin.Context) {
	c.JSON(http.StatusConflict, gin.H{
		"success": false,
		"error": gin.H{
			"code":    "sandbox_inventory_unverifiable",
			"message": "无法连接该后端核实是否仍有沙箱",
		},
	})
}

func respondSkillSnapshotReleaseFailed(c *gin.Context, remaining []string) {
	c.JSON(http.StatusConflict, gin.H{
		"success": false,
		"error": gin.H{
			"code":    "skill_snapshot_release_failed",
			"message": "无法销毁该配置下的技能快照，已中止删除以免快照继续计费",
			"data":    gin.H{"snapshot_ids": remaining},
		},
	})
}

func respondSkillSnapshotBlocksTemplate(c *gin.Context) {
	c.JSON(http.StatusConflict, gin.H{
		"success": false,
		"error": gin.H{
			"code":    "skill_snapshot_blocks_template",
			"message": "该配置已安装 Skill，不能更换连接、DNS 或重建运行模板。请新建一份沙箱后再装 Skill。",
		},
	})
}

func respondSkillSnapshotBlocksNetwork(c *gin.Context) {
	c.JSON(http.StatusConflict, gin.H{
		"success": false,
		"error": gin.H{
			"code": "skill_snapshot_blocks_network",
			"message": "该 Cube 配置已安装 Skill，快照可能保留原有出站拒绝规则；" +
				"由于系统未记录快照当时的规则列表，当前配置上的所有出站拒绝条目（含 0.0.0.0/0）均已冻结、无法直接移除。" +
				"请新建沙箱配置并从基础模板重新安装 Skill。",
		},
	})
}

func respondSandboxConfigCordoned(c *gin.Context) {
	c.JSON(http.StatusLocked, gin.H{
		"success": false,
		"error": gin.H{
			"code":    "sandbox_config_cordoned",
			"message": "该配置正在被其他人修改，请稍后重试",
		},
	})
}

func respondSandboxConfigRefusal(c *gin.Context, err error) bool {
	var liveErr *service.SandboxesStillLiveError
	if stderrors.As(err, &liveErr) {
		respondSandboxesStillLive(c, liveErr.Inventory)
		return true
	}
	if stderrors.Is(err, service.ErrSandboxInventoryUnverifiable) {
		respondSandboxInventoryUnverifiable(c)
		return true
	}
	var releaseErr *service.SkillSnapshotReleaseFailedError
	if stderrors.As(err, &releaseErr) {
		respondSkillSnapshotReleaseFailed(c, releaseErr.Remaining)
		return true
	}
	if stderrors.Is(err, service.ErrSkillSnapshotReleaseFailed) {
		respondSkillSnapshotReleaseFailed(c, nil)
		return true
	}
	if stderrors.Is(err, service.ErrSkillSnapshotBlocksTemplateChange) {
		respondSkillSnapshotBlocksTemplate(c)
		return true
	}
	if stderrors.Is(err, service.ErrSkillSnapshotBlocksNetworkChange) {
		respondSkillSnapshotBlocksNetwork(c)
		return true
	}
	if stderrors.Is(err, repository.ErrSandboxConfigCordoned) ||
		stderrors.Is(err, service.ErrSandboxConfigCreatesInFlight) {
		respondSandboxConfigCordoned(c)
		return true
	}
	return false
}

// respondSandboxConfigServiceError promotes the service's input-validation
// sentinels to 400 and surfaces normalized upstream provider errors with
// provider status/message instead of falling back to an opaque 500.
func respondSandboxConfigServiceError(c *gin.Context, err error) {
	switch {
	case stderrors.Is(err, service.ErrSandboxConfigNameRequired),
		stderrors.Is(err, service.ErrNamedSandboxBackendUnsupported),
		stderrors.Is(err, sandbox.ErrUnsupportedSandboxType),
		stderrors.Is(err, sandbox.ErrUnsafeOutboundURL),
		stderrors.Is(err, sandbox.ErrSandboxConfigIncomplete),
		stderrors.Is(err, sandbox.ErrDockerBackendDisabled):
		c.Error(apperrors.NewBadRequestError(err.Error()))
	default:
		var remoteErr *sandbox.RemoteError
		if stderrors.As(err, &remoteErr) {
			_ = c.Error(sandboxRemoteAppError(remoteErr))
			return
		}
		c.Error(err)
	}
}

func sandboxRemoteAppError(remoteErr *sandbox.RemoteError) *apperrors.AppError {
	msg := formatSandboxRemoteErrorMessage(remoteErr)
	details := gin.H{
		"provider": string(remoteErr.Provider),
		"kind":     string(remoteErr.Kind),
	}
	if remoteErr.Op != "" {
		details["op"] = remoteErr.Op
	}
	if remoteErr.StatusCode != 0 {
		details["status_code"] = remoteErr.StatusCode
	}

	var appErr *apperrors.AppError
	switch remoteErr.Kind {
	case sandbox.RemoteErrorKindInvalidRequest, sandbox.RemoteErrorKindUnsupported:
		appErr = apperrors.NewBadRequestError(msg)
	case sandbox.RemoteErrorKindConflict:
		appErr = apperrors.NewConflictError(msg)
	case sandbox.RemoteErrorKindCapacity:
		appErr = apperrors.NewTooManyRequestsError(msg)
	case sandbox.RemoteErrorKindTimeout:
		appErr = &apperrors.AppError{
			Code:     apperrors.ErrTimeout,
			Message:  msg,
			HTTPCode: http.StatusGatewayTimeout,
		}
	default:
		// Upstream auth, 404 protocol mismatch, 5xx, and transport failures
		// originate in the external sandbox provider; return 502 instead of
		// 401 (which looks like an expired WeKnora session) or an opaque 500.
		appErr = &apperrors.AppError{
			Code:     apperrors.ErrServiceUnavailable,
			Message:  msg,
			HTTPCode: http.StatusBadGateway,
		}
	}
	return appErr.WithDetails(details)
}

var (
	sandboxRemoteBearerRE = regexp.MustCompile(`(?i)\bBearer\s+\S+`)
	// Provider diagnostics can include quoted JSON fields, HTTP headers or
	// query parameters. Consume the whole authorization value, including its scheme.
	sandboxRemoteKVSecretRE = regexp.MustCompile(
		`(?i)\b(api[_-]?key|x-api-key|(?:access|auth|next|refresh)[_-]?token|token|secret|password|authorization)` +
			`["']?\s*([:=])\s*(?:"(?:\\.|[^"\\])*"|'[^']*'|(?:(?:Basic|Bearer)\s+)?\S+)`,
	)
	sandboxRemoteURLCredRE = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)([^/\s:@]+:[^/\s@]+)@`)
)

func redactSandboxRemoteErrorText(s string) string {
	s = sandboxRemoteKVSecretRE.ReplaceAllString(s, "$1$2[REDACTED]")
	s = sandboxRemoteBearerRE.ReplaceAllString(s, "Bearer [REDACTED]")
	s = sandboxRemoteURLCredRE.ReplaceAllString(s, "${1}[REDACTED]@")
	return s
}

func formatSandboxRemoteErrorMessage(remoteErr *sandbox.RemoteError) string {
	prov := strings.TrimSpace(string(remoteErr.Provider))
	if prov == "" {
		prov = "sandbox"
	}
	op := strings.TrimSpace(remoteErr.Op)
	prefix := prov
	if op != "" {
		prefix += " " + op
	}
	if remoteErr.StatusCode != 0 {
		prefix = fmt.Sprintf("%s failed (HTTP %d)", prefix, remoteErr.StatusCode)
	} else if remoteErr.Kind != "" {
		prefix = fmt.Sprintf("%s failed (%s)", prefix, remoteErr.Kind)
	} else {
		prefix += " failed"
	}

	detail := strings.Join(strings.Fields(remoteErr.Message), " ")
	detail = redactSandboxRemoteErrorText(detail)
	const maxDetailLen = 256
	if runes := []rune(detail); len(runes) > maxDetailLen {
		detail = string(runes[:maxDetailLen]) + "..."
	}
	if detail == "" {
		return prefix
	}
	return prefix + ": " + detail
}

// List godoc
// @Summary      List sandbox configs
// @Description  List workspace sandbox backend configs with credentials masked.
// @Tags         SandboxConfig
// @Produce      json
// @Success      200  {object}  map[string]interface{}   "Sandbox configs and defaults"
// @Failure      401  {object}  map[string]interface{}   "Unauthorized"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /sandbox-configs [get]
func (h *SandboxConfigHandler) List(c *gin.Context) {
	if h.liteHidden(c, true) {
		return
	}
	ctx := c.Request.Context()
	tenantID := sandboxConfigTenantID(c)
	configs, err := h.service.List(ctx, tenantID)
	if err != nil {
		c.Error(err)
		return
	}
	disabled, err := h.service.WorkspaceScriptsDisabled(ctx, tenantID)
	if err != nil {
		c.Error(err)
		return
	}
	data := make([]sandboxConfigResponse, 0, len(configs))
	for _, cfg := range configs {
		data = append(data, toSandboxConfigResponse(cfg))
	}
	c.JSON(http.StatusOK, gin.H{
		"success":                    true,
		"data":                       data,
		"workspace_scripts_disabled": disabled,
	})
}

type workspacePolicyRequest struct {
	ScriptsDisabled bool `json:"scripts_disabled"`
}

// SetWorkspacePolicy toggles script execution for the whole workspace.
// It stays open on Lite: the host sandbox honours the same switch.
func (h *SandboxConfigHandler) SetWorkspacePolicy(c *gin.Context) {
	var req workspacePolicyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	tenantID := sandboxConfigTenantID(c)
	if err := h.service.SetWorkspaceScriptsDisabled(c.Request.Context(), tenantID, req.ScriptsDisabled); err != nil {
		c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "workspace_scripts_disabled": req.ScriptsDisabled})
}

// Create godoc
// @Summary      Create sandbox config
// @Description  Create a named workspace sandbox backend config. Credentials are masked in the response.
// @Tags         SandboxConfig
// @Accept       json
// @Produce      json
// @Param        request  body      sandboxConfigRequest    true  "Sandbox backend config"
// @Success      201      {object}  handler.DataResponse{data=handler.sandboxConfigResponse}  "Created sandbox config"
// @Failure      400      {object}  apperrors.AppError      "Invalid request or validation failure"
// @Failure      401      {object}  map[string]interface{}  "Unauthorized"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /sandbox-configs [post]
func (h *SandboxConfigHandler) Create(c *gin.Context) {
	if h.liteHidden(c, false) {
		return
	}
	var req sandboxConfigRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	created, err := h.service.Create(c.Request.Context(), sandboxConfigTenantID(c),
		service.CreateSandboxConfigInput{
			Name:        req.Name,
			Description: req.Description,
			Config:      req.Config,
		})
	if err != nil {
		respondSandboxConfigServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "data": toSandboxConfigResponse(created)})
}

// Get godoc
// @Summary      Get sandbox config
// @Description  Retrieve a workspace sandbox backend config with credentials masked.
// @Tags         SandboxConfig
// @Produce      json
// @Param        id   path      string  true  "Sandbox config ID"
// @Success      200  {object}  handler.DataResponse{data=handler.sandboxConfigResponse}   "Sandbox config"
// @Failure      401  {object}  map[string]interface{}   "Unauthorized"
// @Failure      404  {object}  apperrors.AppError       "Sandbox config not found"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /sandbox-configs/{id} [get]
func (h *SandboxConfigHandler) Get(c *gin.Context) {
	if h.liteHidden(c, false) {
		return
	}
	cfg, err := h.service.Get(c.Request.Context(), sandboxConfigTenantID(c), c.Param("id"))
	if err != nil {
		c.Error(err)
		return
	}
	if cfg == nil {
		c.Error(apperrors.NewNotFoundError("sandbox config not found"))
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": toSandboxConfigResponse(cfg)})
}

// Update godoc
// @Summary      Update sandbox config
// @Description  Update a sandbox backend config. Identity-field changes are refused while the config owns live or paused sandboxes.
// @Tags         SandboxConfig
// @Accept       json
// @Produce      json
// @Param        id       path      string                true  "Sandbox config ID"
// @Param        request  body      sandboxConfigRequest  true  "Updated sandbox config"
// @Success      200      {object}  handler.DataResponse{data=handler.sandboxConfigResponse}  "Updated sandbox config"
// @Failure      400      {object}  apperrors.AppError      "Invalid request or validation failure"
// @Failure      401      {object}  map[string]interface{}  "Unauthorized"
// @Failure      404      {object}  apperrors.AppError      "Sandbox config not found"
// @Failure      409      {object}  map[string]interface{}  "Live sandboxes or unverifiable inventory"
// @Failure      423      {object}  map[string]interface{}  "Sandbox config is being modified by another request"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /sandbox-configs/{id} [put]
func (h *SandboxConfigHandler) Update(c *gin.Context) {
	if h.liteHidden(c, false) {
		return
	}
	var req sandboxConfigRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	updated, err := h.service.Update(c.Request.Context(), sandboxConfigTenantID(c), c.Param("id"),
		service.UpdateSandboxConfigInput{
			Name:        req.Name,
			Description: req.Description,
			Config:      req.Config,
		})
	if err != nil {
		if respondSandboxConfigRefusal(c, err) {
			return
		}
		respondSandboxConfigServiceError(c, err)
		return
	}
	if updated == nil {
		c.Error(apperrors.NewNotFoundError("sandbox config not found"))
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": toSandboxConfigResponse(updated)})
}

// Delete godoc
// @Summary      Delete sandbox config
// @Description  Soft-delete a sandbox backend config. force=true only overrides unverifiable provider inventory, never confirmed live sandboxes.
// @Tags         SandboxConfig
// @Produce      json
// @Param        id     path   string  true   "Sandbox config ID"
// @Param        force  query  bool    false  "Force delete when inventory is unverifiable"
// @Success      200    {object}  handler.SuccessResponse  "Deletion success"
// @Failure      401    {object}  map[string]interface{}  "Unauthorized"
// @Failure      409    {object}  map[string]interface{}  "Live sandboxes or unverifiable inventory"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /sandbox-configs/{id} [delete]
func (h *SandboxConfigHandler) Delete(c *gin.Context) {
	if h.liteHidden(c, false) {
		return
	}
	force := c.Query("force") == "true"
	if err := h.service.Delete(c.Request.Context(), sandboxConfigTenantID(c), c.Param("id"), force); err != nil {
		if respondSandboxConfigRefusal(c, err) {
			return
		}
		c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// Inventory godoc
// @Summary      Inspect sandbox config inventory
// @Description  Return live/paused sandbox inventory and affected agent names for one config.
// @Tags         SandboxConfig
// @Produce      json
// @Param        id   path      string  true  "Sandbox config ID"
// @Success      200  {object}  handler.DataResponse{data=service.SandboxInventory}  "Sandbox inventory"
// @Failure      401  {object}  map[string]interface{}  "Unauthorized"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /sandbox-configs/{id}/sandboxes [get]
func (h *SandboxConfigHandler) Inventory(c *gin.Context) {
	if h.liteHidden(c, false) {
		return
	}
	inv, err := h.service.Inventory(c.Request.Context(), sandboxConfigTenantID(c), c.Param("id"))
	if err != nil {
		c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": inv})
}

// ListUserSandboxes godoc
// @Summary      List shared user sandboxes
// @Description  List the config's shared user machines with live session counts and the empty-retention clock.
// @Tags         SandboxConfig
// @Produce      json
// @Param        id   path      string  true  "Sandbox config ID"
// @Success      200  {object}  map[string]interface{}  "Shared user sandboxes"
// @Failure      401  {object}  map[string]interface{}  "Unauthorized"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /sandbox-configs/{id}/user-sandboxes [get]
func (h *SandboxConfigHandler) ListUserSandboxes(c *gin.Context) {
	if h.liteHidden(c, false) {
		return
	}
	rows, err := h.service.ListUserMachines(c.Request.Context(), sandboxConfigTenantID(c), c.Param("id"))
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": rows})
}

// ReleaseUserSandbox godoc
// @Summary      Release a shared user sandbox
// @Description  Delete one shared user machine now; each session gets a fresh machine on next use. Refused while busy.
// @Tags         SandboxConfig
// @Produce      json
// @Param        id      path      string  true  "Sandbox config ID"
// @Param        digest  path      string  true  "User machine digest"
// @Success      200     {object}  map[string]interface{}  "Released"
// @Failure      401     {object}  map[string]interface{}  "Unauthorized"
// @Failure      409     {object}  map[string]interface{}  "User sandbox is busy"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /sandbox-configs/{id}/user-sandboxes/{digest}/release [post]
func (h *SandboxConfigHandler) ReleaseUserSandbox(c *gin.Context) {
	if h.liteHidden(c, false) {
		return
	}
	err := h.service.ReleaseUserMachine(c.Request.Context(), sandboxConfigTenantID(c), c.Param("id"), c.Param("digest"))
	if stderrors.Is(err, service.ErrUserSandboxBusy) {
		c.JSON(http.StatusConflict, gin.H{"success": false, "error": "USER_SANDBOX_BUSY"})
		return
	}
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}
