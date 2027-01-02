package handler

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

// IMDirectMessagePolicyHandler exposes the per-tenant direct-message policy.
//
// The tenant always comes from the authenticated context, never from a request
// parameter: an admin cannot read or change another workspace's policy by
// guessing a tenant_id. There is no UI by design — the operator entry point is
// this API, and a write takes effect on the next message without a restart.
type IMDirectMessagePolicyHandler struct {
	policies *repository.IMDirectMessagePolicyRepository
}

// NewIMDirectMessagePolicyHandler constructs the handler.
func NewIMDirectMessagePolicyHandler(
	policies *repository.IMDirectMessagePolicyRepository,
) *IMDirectMessagePolicyHandler {
	return &IMDirectMessagePolicyHandler{policies: policies}
}

type imDirectMessagePolicyView struct {
	Enabled        bool      `json:"enabled"`
	AllowedOpenIDs []string  `json:"allowed_open_ids"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type imDirectMessagePolicyUpsertRequest struct {
	Enabled        bool     `json:"enabled"`
	AllowedOpenIDs []string `json:"allowed_open_ids"`
}

// List returns the current workspace's direct-message policy, if configured.
//
// List godoc
// @Summary      查询飞书私聊准入策略
// @Tags         即时通讯
// @Produce      json
// @Success      200  {object}  map[string]interface{}
// @Router       /im-direct-message-policies [get]
func (h *IMDirectMessagePolicyHandler) List(c *gin.Context) {
	ctx := c.Request.Context()
	tenantID := c.GetUint64(types.TenantIDContextKey.String())
	if tenantID == 0 {
		c.Error(errors.NewBadRequestError("Workspace ID cannot be empty"))
		return
	}

	rows, err := h.policies.ListByTenant(ctx, tenantID)
	if err != nil {
		logger.ErrorWithFields(ctx, err, nil)
		c.Error(errors.NewInternalServerError("Failed to list direct message policy"))
		return
	}
	views := make([]imDirectMessagePolicyView, 0, len(rows))
	for _, row := range rows {
		views = append(views, toDirectMessagePolicyView(ctx, row))
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": views})
}

// Upsert creates or replaces the current workspace's policy. An empty
// allowlist with enabled=true denies every direct message (fail-closed).
//
// Upsert godoc
// @Summary      设置飞书私聊准入策略
// @Description  enabled=false 拒绝全部私聊；enabled=true 时仅 allowed_open_ids 内的飞书 open_id 或 union_id 可私聊
// @Tags         即时通讯
// @Accept       json
// @Produce      json
// @Success      200  {object}  map[string]interface{}
// @Router       /im-direct-message-policies [put]
func (h *IMDirectMessagePolicyHandler) Upsert(c *gin.Context) {
	ctx := c.Request.Context()
	tenantID := c.GetUint64(types.TenantIDContextKey.String())
	if tenantID == 0 {
		c.Error(errors.NewBadRequestError("Workspace ID cannot be empty"))
		return
	}

	var req imDirectMessagePolicyUpsertRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.Error(errors.NewBadRequestError("Invalid request body: " + err.Error()))
		return
	}

	ids := normalizeOpenIDs(req.AllowedOpenIDs)
	raw, err := types.MarshalAllowedOpenIDs(ids)
	if err != nil {
		c.Error(errors.NewInternalServerError("Failed to encode direct message policy"))
		return
	}
	if err := h.policies.Upsert(ctx, tenantID, req.Enabled, raw); err != nil {
		logger.ErrorWithFields(ctx, err, nil)
		c.Error(errors.NewInternalServerError("Failed to save direct message policy"))
		return
	}

	logger.Infof(ctx, "[IM-DM-POLICY] saved tenant=%d enabled=%t entries=%d", tenantID, req.Enabled, len(ids))
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": imDirectMessagePolicyView{
			Enabled:        req.Enabled,
			AllowedOpenIDs: ids,
			UpdatedAt:      time.Now(),
		},
	})
}

// Delete removes the current workspace's policy, returning it to the
// fail-closed default (no direct messages allowed).
//
// Delete godoc
// @Summary      删除飞书私聊准入策略
// @Tags         即时通讯
// @Produce      json
// @Success      200  {object}  map[string]interface{}
// @Router       /im-direct-message-policies [delete]
func (h *IMDirectMessagePolicyHandler) Delete(c *gin.Context) {
	ctx := c.Request.Context()
	tenantID := c.GetUint64(types.TenantIDContextKey.String())
	if tenantID == 0 {
		c.Error(errors.NewBadRequestError("Workspace ID cannot be empty"))
		return
	}
	if err := h.policies.Delete(ctx, tenantID); err != nil {
		logger.ErrorWithFields(ctx, err, nil)
		c.Error(errors.NewInternalServerError("Failed to delete direct message policy"))
		return
	}
	logger.Infof(ctx, "[IM-DM-POLICY] removed tenant=%d", tenantID)
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func toDirectMessagePolicyView(ctx context.Context, row types.IMDirectMessagePolicy) imDirectMessagePolicyView {
	ids, err := types.ParseAllowedOpenIDs(row.AllowedOpenIDs)
	if err != nil {
		// Surface the broken row rather than hiding it: an operator who sees an
		// empty list would not know every direct message is currently denied.
		logger.Warnf(ctx, "[IM-DM-POLICY] unreadable allowlist tenant=%d err=%v", row.TenantID, err)
		ids = []string{}
	}
	return imDirectMessagePolicyView{
		Enabled:        row.Enabled,
		AllowedOpenIDs: ids,
		UpdatedAt:      row.UpdatedAt,
	}
}

// normalizeOpenIDs trims whitespace and drops blanks so a trailing comma in a
// pasted list cannot create an entry that matches nobody but looks configured.
func normalizeOpenIDs(ids []string) []string {
	normalized := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id != "" {
			normalized = append(normalized, id)
		}
	}
	return normalized
}
