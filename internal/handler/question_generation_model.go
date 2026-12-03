package handler

import (
	"context"
	"strings"

	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
)

func (h *InitializationHandler) resolveQuestionGenerationModel(
	ctx context.Context, requested *string, kb *types.KnowledgeBase, ownWorkspace bool,
) (string, error) {
	previous := ""
	if kb.QuestionGenerationConfig != nil {
		previous = strings.TrimSpace(kb.QuestionGenerationConfig.ModelID)
	}
	if requested == nil {
		return previous, nil
	}
	id := strings.TrimSpace(*requested)
	if id == previous {
		return previous, nil
	}
	if !ownWorkspace {
		return "", errors.NewForbiddenError("只有知识库所属空间可以修改问题生成模型")
	}
	return service.ValidateQuestionGenerationModel(ctx, h.modelService, id)
}
