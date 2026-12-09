package handler

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
)

func knowledgeMoveTaskID(tenantID uint64, request MoveKnowledgeRequest) (string, error) {
	if request.RequestID == "" {
		return utils.GenerateTaskID("kg_move", tenantID, request.SourceKBID), nil
	}
	stamp, nonce, ok := strings.Cut(request.RequestID, "-")
	ms, err := strconv.ParseInt(stamp, 10, 64)
	if !ok || len(stamp) != 13 || err != nil || ms < 1_000_000_000_000 ||
		len(nonce) < 8 || len(nonce) > 40 || utils.ValidateTaskID(nonce) != nil ||
		len(request.KnowledgeIDs) != 1 || request.SourceVersion.IsZero() {
		return "", fmt.Errorf("移动回执必须绑定一份资料及其版本")
	}
	request.SourceVersion = request.SourceVersion.UTC()
	identity, err := json.Marshal(request)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(identity)
	return fmt.Sprintf("kg_move_%d_%d_%x", tenantID, ms, digest[:16]), nil
}

func (h *KnowledgeHandler) readExistingMoveReceipt(c *gin.Context, ctx context.Context, taskID string, req MoveKnowledgeRequest) bool {
	progress, err := h.kgService.GetKnowledgeMoveProgress(ctx, taskID)
	if err != nil {
		var domainErr *errors.AppError
		if stderrors.As(err, &domainErr) && domainErr.HTTPCode == http.StatusNotFound {
			return false
		}
		_ = c.Error(errors.NewInternalServerError("暂时无法确认移动回执"))
		return true
	}
	if progress == nil || progress.SourceKBID != req.SourceKBID || progress.TargetKBID != req.TargetKBID {
		_ = c.Error(errors.NewInternalServerError("移动回执与资料不匹配"))
		return true
	}
	writeMoveReceipt(c, taskID, req)
	return true
}

func writeMoveReceipt(c *gin.Context, taskID string, req MoveKnowledgeRequest) {
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": MoveKnowledgeResponse{
			TaskID: taskID, SourceKBID: req.SourceKBID, TargetKBID: req.TargetKBID,
			KnowledgeCount: len(req.KnowledgeIDs), Message: "Knowledge move task started",
		},
	})
}
