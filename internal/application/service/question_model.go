package service

import (
	"context"
	"strings"

	werrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// ValidateQuestionGenerationModel checks an explicit binding through the existing
// workspace model authorizer. Empty bindings inherit the enterprise/KB summary model.
func ValidateQuestionGenerationModel(
	ctx context.Context, models interfaces.ModelService, id string,
) (string, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return "", nil
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if models == nil {
		return "", werrors.NewBadRequestError("question model service is unavailable")
	}
	model, err := models.GetModelByID(ctx, id)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil || model == nil || model.Type != types.ModelTypeKnowledgeQA ||
		model.Status != types.ModelStatusActive {
		return "", werrors.NewBadRequestError("question model must be an active chat model in this workspace")
	}
	return id, nil
}

func resolveQuestionGenerationModel(
	ctx context.Context, models interfaces.ModelService,
	kb *types.KnowledgeBase, overrides *types.KnowledgeProcessOverrides,
) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if kb == nil {
		return "", werrors.NewBadRequestError("knowledge base is required for question generation")
	}
	if err := validateQuestionModelOverride(kb, overrides); err != nil {
		return "", err
	}
	id := ResolveProcessConfig(kb, overrides).QuestionGenerationConfig.ModelID
	explicit := kb.QuestionGenerationConfig != nil && strings.TrimSpace(kb.QuestionGenerationConfig.ModelID) != ""
	if overrides != nil && overrides.QuestionGenerationConfig != nil {
		explicit = explicit || strings.TrimSpace(overrides.QuestionGenerationConfig.ModelID) != ""
	}
	if !explicit {
		return id, nil
	}
	return ValidateQuestionGenerationModel(ctx, models, id)
}

// Per-document controls may tune questions, but may not select an arbitrary
// provider through a worker executing under the knowledge base owner's scope.
func validateQuestionModelOverride(kb *types.KnowledgeBase, overrides *types.KnowledgeProcessOverrides) error {
	if overrides == nil || overrides.QuestionGenerationConfig == nil {
		return nil
	}
	id := strings.TrimSpace(overrides.QuestionGenerationConfig.ModelID)
	if id != "" && id != defaultQuestionGenerationConfig(kb).ModelID {
		return werrors.NewBadRequestError("question model must be configured through knowledge-base model settings")
	}
	return nil
}
