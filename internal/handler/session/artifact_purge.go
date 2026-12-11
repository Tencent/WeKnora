package session

import (
	"context"
	"encoding/base64"
	"encoding/json"
	stderrors "errors"
	"net/http"

	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

// PurgeDeletedSessionArtifacts explicitly reclaims generated files after an embed
// session's soft deletion. The route requires workspace Admin+ or a full-access
// API key; embed session signatures and chat-only keys cannot reach it.
// @Summary 清理已删除 Embed 会话的生成文件
// @Description 仅本空间管理员或 full-access key 可调用。分页回收无其他引用的文件，返回保留、失败数量及继续/重试游标。
// @Tags 会话
// @Produce json
// @Param id path string true "已删除的 Embed 会话 ID"
// @Param after query string false "上一批返回的 next_cursor，失败批使用 retry_cursor"
// @Success 200 {object} map[string]interface{}
// @Failure 400 {object} errors.AppError
// @Failure 403 {object} errors.AppError
// @Failure 404 {object} errors.AppError
// @Security Bearer
// @Security ApiKeyAuth
// @Router /sessions/{id}/artifacts [delete]
func (h *Handler) PurgeDeletedSessionArtifacts(c *gin.Context) {
	ctx := c.Request.Context()
	scope, machine := types.TenantAPIKeyScopeFromContext(ctx)
	admin := types.TenantRoleIsTrusted(ctx) && types.CallerFromContext(ctx).Role.HasPermission(types.TenantRoleAdmin)
	if (machine && !scope.FullAccess) ||
		(!machine && !admin) {
		_ = c.Error(errors.NewForbiddenError("workspace administrator required"))
		return
	}
	rawCursor := c.Query("after")
	var after types.ArtifactPurgeCursor
	if rawCursor != "" {
		if len(rawCursor) > 512 {
			_ = c.Error(errors.NewBadRequestError("invalid artifact cleanup cursor"))
			return
		}
		decoded, err := base64.RawURLEncoding.DecodeString(rawCursor)
		if err != nil || json.Unmarshal(decoded, &after) != nil ||
			after.MessageID == "" || len(after.MessageID) > 36 || after.Position < 0 {
			_ = c.Error(errors.NewBadRequestError("invalid artifact cleanup cursor"))
			return
		}
	}
	page, err := h.messageService.PrepareDeletedEmbedArtifacts(ctx, paramSessionID(c), after)
	if err != nil {
		if stderrors.Is(err, errors.ErrSessionNotFound) {
			_ = c.Error(errors.NewNotFoundError("deleted embed session not found"))
		} else {
			logger.Errorf(ctx, "artifact cleanup preparation failed: %v", err)
			_ = c.Error(errors.NewInternalServerError("artifact cleanup unavailable"))
		}
		return
	}
	removed, retained, failed := 0, 0, 0
	for _, candidate := range page.Candidates {
		outcome := h.purgeArtifactBlob(ctx, types.MustTenantIDFromContext(ctx), candidate)
		switch outcome {
		case "removed":
			removed++
		case "failed":
			failed++
		default:
			retained++
		}
	}
	next := ""
	if page.Next != nil {
		encoded, _ := json.Marshal(page.Next)
		next = base64.RawURLEncoding.EncodeToString(encoded)
	}
	data := gin.H{
		"scanned": page.Scanned, "removed": removed, "retained": retained, "failed": failed,
		"has_more": page.Next != nil, "next_cursor": next,
	}
	if failed > 0 {
		// The current cursor (including the empty first-page cursor) retries
		// this page. Tombstones and idempotent binding releases survive failure.
		data["retry_cursor"] = rawCursor
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": data})
}

func (h *Handler) purgeArtifactBlob(
	ctx context.Context, tenantID uint64, candidate types.ArtifactPurgeCandidate,
) string {
	cleaner := service.NewDeletedEmbedStorageCleaner(nil, h.messageService,
		h.resourceCatalog, h.fileService, h.tenantService, h.storageResolver)
	return cleaner.PurgeArtifactBlob(ctx, tenantID, candidate)
}
