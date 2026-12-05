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

// purgeArtifactBlob keeps legacy paths and resources whose ownership cannot be
// verified. Physical reclamation requires both the artifact-row and catalog
// guards; neither alone covers forks and knowledge-base attachments.
func (h *Handler) purgeArtifactBlob(
	ctx context.Context, tenantID uint64, candidate types.ArtifactPurgeCandidate,
) string {
	if _, ok := types.ParseResourcePath(candidate.URL); !ok || h.resourceCatalog == nil {
		return "retained"
	}
	path, resource, err := h.resourceCatalog.ResolvePath(ctx, candidate.URL)
	if err != nil && !stderrors.Is(err, service.ErrResourceNotFound) {
		logger.Warnf(ctx, "artifact cleanup: catalog lookup failed: %v", err)
		return "failed"
	}
	if err != nil || resource == nil || resource.TenantID != tenantID {
		// This also covers resources a previous pass already removed. Never
		// guess a provider path or delete under an unverified tenant.
		logger.Warnf(ctx, "artifact cleanup: unresolved resource retained: %v", err)
		return "retained"
	}
	if candidate.CanDelete {
		aliases := []string{path}
		if resource.StorageBackendID != "" {
			aliases = append(aliases, types.BuildStorageBackendPath(resource.StorageBackendID, path))
		}
		if h.messageService == nil {
			return "failed"
		}
		live, err := h.messageService.HasLiveArtifactReferences(ctx, aliases...)
		if err != nil {
			logger.Warnf(ctx, "artifact cleanup: legacy reference check failed: %v", err)
			return "failed"
		}
		candidate.CanDelete = !live
	}
	remaining := int64(-1)
	for _, messageID := range candidate.MessageIDs {
		remaining, err = h.resourceCatalog.Release(ctx, candidate.URL, types.ResourceOwnerMessage, messageID)
		if err != nil {
			logger.Warnf(ctx, "artifact cleanup: binding release failed: %v", err)
			return "failed"
		}
	}
	if remaining != 0 || !candidate.CanDelete {
		return "retained"
	}
	fileService, blobCtx, ok := h.resolveArtifactFileService(
		ctx, tenantID, path, resource.StorageBackendID, "artifact cleanup",
	)
	if !ok {
		return "failed"
	}
	if err := fileService.DeleteFile(blobCtx, candidate.URL); err != nil {
		logger.Warnf(ctx, "artifact cleanup: storage delete failed: %v", err)
		return "failed"
	}
	return "removed"
}
