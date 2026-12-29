package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/Tencent/WeKnora/internal/config"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/modelgov"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

// ModelGovernanceHandler exposes workspace policy and usage to administrators.
type ModelGovernanceHandler struct {
	service *modelgov.Service
	members interfaces.TenantMemberService
	cfg     *config.Config
}

// NewModelGovernanceHandler binds the ledger to workspace membership checks.
func NewModelGovernanceHandler(
	service *modelgov.Service, members interfaces.TenantMemberService, cfg *config.Config,
) *ModelGovernanceHandler {
	return &ModelGovernanceHandler{service, members, cfg}
}

// Require an actual admin even when legacy role enforcement is log-only.
// An API key must never be able to change its own budget.
func (h *ModelGovernanceHandler) governanceTenant(c *gin.Context) (uint64, bool) {
	ctx := c.Request.Context()
	caller := types.CallerFromContext(ctx)
	tenant, _ := types.TenantIDFromContext(ctx)
	_, key := types.TenantAPIKeyScopeFromContext(ctx)
	if key || tenant == 0 || caller.TenantID != tenant || !caller.Role.HasPermission(types.TenantRoleAdmin) {
		_ = c.Error(apperrors.NewForbiddenError("workspace administrator required"))
		return 0, false
	}
	if !middleware.IsCrossTenantSuperuser(ctx, h.cfg) {
		member, err := h.members.GetMembership(ctx, caller.UserID, tenant)
		if err != nil || member == nil || member.Status != types.TenantMemberStatusActive ||
			!member.Role.HasPermission(types.TenantRoleAdmin) {
			_ = c.Error(apperrors.NewForbiddenError("active workspace administrator required"))
			return 0, false
		}
	}
	return tenant, true
}

func governanceResult(c *gin.Context, data any, err error) {
	switch {
	case err == nil:
		c.JSON(http.StatusOK, gin.H{"success": true, "data": data})
	case errors.Is(err, modelgov.ErrConflict):
		_ = c.Error(apperrors.NewConflictError(err.Error()))
	case errors.Is(err, modelgov.ErrInvalid):
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
	default:
		logger.Errorf(c.Request.Context(), "model governance: %v", err)
		_ = c.Error(apperrors.NewInternalServerError("model governance unavailable"))
	}
}

// Policy godoc
// @Summary Read workspace model budgets, prices and failover routes
// @Tags Model governance
// @Produce json
// @Security Bearer
// @Success 200 {object} handler.DataResponse{data=modelgov.Policy}
// @Failure 403 {object} apperrors.AppError
// @Router /model-governance/policy [get]
func (h *ModelGovernanceHandler) Policy(c *gin.Context) {
	tenant, ok := h.governanceTenant(c)
	if !ok {
		return
	}
	p, err := h.service.Policy(c.Request.Context(), tenant)
	governanceResult(c, p, err)
}

// Save godoc
// @Summary Replace workspace model policies at the supplied revision
// @Tags Model governance
// @Security Bearer
// @Accept json
// @Produce json
// @Param policy body modelgov.Policy true "Current tenant, revision and full policy"
// @Success 200 {object} handler.DataResponse{data=modelgov.Policy}
// @Failure 400,403,409 {object} apperrors.AppError
// @Router /model-governance/policy [put]
func (h *ModelGovernanceHandler) Save(c *gin.Context) {
	tenant, ok := h.governanceTenant(c)
	if !ok {
		return
	}
	var p modelgov.Policy
	dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 512<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(&p) != nil || dec.Decode(&struct{}{}) != io.EOF {
		_ = c.Error(apperrors.NewBadRequestError("invalid model policy"))
		return
	}
	if p.TenantID != tenant {
		_ = c.Error(apperrors.NewForbiddenError("workspace changed"))
		return
	}
	saved, err := h.service.Save(c.Request.Context(), p)
	governanceResult(c, saved, err)
}

// Usage godoc
// @Summary Workspace model usage, budget alerts and recent attempts
// @Tags Model governance
// @Security Bearer
// @Produce json
// @Param from query string false "UTC date, inclusive"
// @Param until query string false "UTC date, exclusive"
// @Param group query string false "Group by model, kind, purpose, source, principal, agent, channel, task or kb"
// @Param model query string false "Model ID"
// @Success 200 {object} handler.DataResponse{data=modelgov.Report}
// @Failure 400,403 {object} apperrors.AppError
// @Router /model-governance/usage [get]
func (h *ModelGovernanceHandler) Usage(c *gin.Context) {
	tenant, ok := h.governanceTenant(c)
	if !ok {
		return
	}
	var f modelgov.Filter
	if c.ShouldBindQuery(&f) != nil {
		_ = c.Error(apperrors.NewBadRequestError("invalid filter"))
		return
	}
	report, err := h.service.Usage(c.Request.Context(), tenant, f)
	governanceResult(c, report, err)
}

// Platform godoc
// @Summary Cross-workspace model totals without individual activity
// @Tags Model governance
// @Security Bearer
// @Produce json
// @Param from query string false "UTC date, inclusive"
// @Param until query string false "UTC date, exclusive"
// @Success 200 {object} handler.DataResponse{data=modelgov.Report}
// @Failure 400,403 {object} apperrors.AppError
// @Router /system/admin/model-usage [get]
func (h *ModelGovernanceHandler) Platform(c *gin.Context) {
	ctx := c.Request.Context()
	if _, key := types.TenantAPIKeyScopeFromContext(ctx); key || !types.IsSystemAdminFromContext(ctx) {
		_ = c.Error(apperrors.NewForbiddenError("system administrator required"))
		return
	}
	report, err := h.service.Platform(ctx, modelgov.Filter{From: c.Query("from"), Until: c.Query("until")})
	governanceResult(c, report, err)
}
