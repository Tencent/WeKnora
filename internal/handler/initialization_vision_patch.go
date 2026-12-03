package handler

import (
	"context"
	"strings"

	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
)

// mergeKBVisionConfig preserves omitted settings and local explicit-model
// rejection. Only validated merged values are assigned to the knowledge base.
func (h *InitializationHandler) mergeKBVisionConfig(
	ctx context.Context, kb *types.KnowledgeBase, req *KBModelConfigRequest,
) error {
	next := kb.VLMConfig
	if req.Multimodal.Enabled != nil {
		next.Enabled = *req.Multimodal.Enabled
	}
	if patch := req.VLMConfig; patch != nil {
		if patch.Enabled != nil {
			next.Enabled = *patch.Enabled
		}
		if patch.ModelID != nil {
			next.ModelID = *patch.ModelID
		}
		if patch.DescriptionLanguage != nil {
			next.DescriptionLanguage = strings.TrimSpace(*patch.DescriptionLanguage)
		}
		if patch.CustomInstructions != nil {
			next.CustomInstructions = strings.TrimSpace(*patch.CustomInstructions)
		}
		if patch.ModelName != nil {
			next.ModelName = *patch.ModelName
		}
		if patch.BaseURL != nil {
			next.BaseURL = *patch.BaseURL
		}
		if patch.APIKey != nil {
			next.APIKey = *patch.APIKey
		}
		if patch.InterfaceType != nil {
			next.InterfaceType = *patch.InterfaceType
		}
	}
	disabled := req.Multimodal.Enabled != nil && !*req.Multimodal.Enabled ||
		req.VLMConfig != nil && req.VLMConfig.Enabled != nil && !*req.VLMConfig.Enabled
	if disabled {
		// Legacy model name/URL pairs also enable VLM independently of Enabled.
		next.Enabled = false
		next.ModelID, next.ModelName, next.BaseURL = "", "", ""
	} else if next.Enabled && (req.Multimodal.Enabled != nil ||
		req.VLMConfig != nil && (req.VLMConfig.Enabled != nil || req.VLMConfig.ModelID != nil)) {
		if next.ModelID == "" {
			return errors.NewBadRequestError("A vision model is required when image processing is enabled")
		}
		model, err := h.modelService.GetModelByID(ctx, next.ModelID)
		if err != nil || model == nil {
			return errors.NewBadRequestError("The selected vision model is unavailable")
		}
	}
	kb.VLMConfig = next
	return nil
}
