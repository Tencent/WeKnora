package handler

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

const iterationDocumentLimit = 16 << 20

// ponytail: bound local Git analysis to one request per process; move to a queue if needed.
var iterationSlot = make(chan struct{}, 1)

func (h *RequirementImpactHandler) GenerateIterationCases(c *gin.Context) {
	_, kbID, _, _, err := h.knowledge.validateKnowledgeBaseWriteAccessWithKBID(c, c.Param("id"))
	if err != nil {
		_ = c.Error(err)
		return
	}
	doc, ctx, err := h.knowledge.resolveKnowledgeAndValidateKBAccess(c, c.Param("knowledge_id"), types.OrgRoleEditor)
	if err != nil {
		_ = c.Error(err)
		return
	}
	if doc.KnowledgeBaseID != kbID {
		_ = c.Error(errors.NewNotFoundError("需求文档不在当前知识库"))
		return
	}
	registry, root := os.Getenv("WEKNORA_ITERATION_REGISTRY"), os.Getenv("WEKNORA_ITERATION_REPOS_ROOT")
	if !filepath.IsAbs(registry) || !filepath.IsAbs(root) {
		_ = c.Error(errors.NewBadRequestError("此部署尚未登记迭代分析来源"))
		return
	}
	select {
	case iterationSlot <- struct{}{}:
		defer func() { <-iterationSlot }()
	default:
		c.JSON(http.StatusTooManyRequests, gin.H{"success": false, "message": "已有分析运行，请稍后重试"})
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	reader, _, err := h.knowledge.kgService.GetKnowledgeFile(ctx, doc.ID)
	if err != nil {
		_ = c.Error(errors.NewBadRequestError("无法读取需求原件"))
		return
	}
	defer reader.Close()
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(reader, iterationDocumentLimit+1))
	if err != nil || n > iterationDocumentLimit || n == 0 {
		_ = c.Error(errors.NewBadRequestError("需求原件为空、不可读或超过 16 MiB"))
		return
	}
	result, err := runIterationWorkbench(ctx, registry, root, kbID, fmt.Sprintf("%x", hash.Sum(nil)), "scripts/iteration_workbench.py")
	if err != nil {
		_ = c.Error(errors.NewInternalServerError("无法完成迭代分析，请检查工作台部署或重试"))
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": result})
}

func runIterationWorkbench(ctx context.Context, registry, root, kbID, digest, script string) (json.RawMessage, error) {
	// All filesystem paths come from the deployment; no shell and no caller-supplied Git arguments.
	cmd := exec.CommandContext(ctx, "python3", script, registry, root, kbID, digest)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "GIT_TERMINAL_PROMPT=0"}
	output, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	if !json.Valid(output) {
		return nil, fmt.Errorf("invalid iteration workbench response")
	}
	return json.RawMessage(output), nil
}
