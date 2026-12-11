package service

import (
	"context"
	"strconv"
	"strings"

	werrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

const xlsxFirstRowAsHeaderOverride = "xlsx_first_row_as_header"

func applyParserRuleOverrides(
	overrides map[string]string,
	config types.ChunkingConfig,
	fileType string,
) {
	fileType = normalizeParserFileType(fileType)
	if fileType != "xlsx" && fileType != "xls" && fileType != "et" {
		return
	}
	rule := config.ResolveParserEngineRule(fileType)
	if rule == nil || rule.XLSXFirstRowAsHeader == nil {
		return
	}
	engine := strings.TrimSpace(rule.Engine)
	if engine != "" && engine != "builtin" {
		return
	}
	overrides[xlsxFirstRowAsHeaderOverride] = strconv.FormatBool(*rule.XLSXFirstRowAsHeader)
}

func normalizeParserFileType(fileType string) string {
	return strings.TrimPrefix(strings.ToLower(strings.TrimSpace(fileType)), ".")
}

// ResolveProcessConfig merges KB defaults with per-upload overrides for the parse pipeline.
func ResolveProcessConfig(kb *types.KnowledgeBase, overrides *types.KnowledgeProcessOverrides) types.EffectiveProcessConfig {
	imageCfg := kb.ImageProcessingConfig
	eff := types.EffectiveProcessConfig{
		SummaryEnabled:           true,
		ChunkingConfig:           kb.ChunkingConfig,
		EnableMultimodel:         kb.IsMultimodalEnabled(),
		VLMConfig:                kb.VLMConfig,
		ASRConfig:                kb.ASRConfig,
		QuestionGenerationConfig: defaultQuestionGenerationConfig(kb),
		GraphEnabled:             kb.IsGraphEnabled(),
		ExtractConfig:            derefExtractConfig(kb.ExtractConfig),
		ImageAttrsEnabled:        imageCfg.ImageAttrsEnabled,
		ImageVectorEnabled:       imageCfg.ImageVectorEnabled,
		ImageActions:             types.ResolveImageActions(imageCfg.ImageActions),
		ImagePipelineID:          types.ResolveImagePipelineID(&imageCfg),
		ImagePipelineParams:      imageCfg.ImagePipelineParams,
	}
	if overrides == nil {
		return eff
	}
	if overrides.SummaryEnabled != nil {
		eff.SummaryEnabled = *overrides.SummaryEnabled
	}

	if overrides.ChunkingConfig != nil {
		eff.ChunkingConfig = mergeChunkingConfig(eff.ChunkingConfig, overrides.ChunkingConfig)
	}
	if overrides.ParserEngineRules != nil {
		eff.ChunkingConfig.ParserEngineRules = overrides.ParserEngineRules
	}
	if overrides.EnableMultimodel != nil {
		eff.EnableMultimodel = *overrides.EnableMultimodel
	}
	if overrides.VLMConfig != nil {
		base := eff.VLMConfig
		eff.VLMConfig = *overrides.VLMConfig
		if eff.VLMConfig.DescriptionLanguage == "" {
			eff.VLMConfig.DescriptionLanguage = base.DescriptionLanguage
		}
		if eff.VLMConfig.CustomInstructions == "" {
			eff.VLMConfig.CustomInstructions = base.CustomInstructions
		}
	}
	if overrides.ASRConfig != nil {
		eff.ASRConfig = *overrides.ASRConfig
	}
	if overrides.QuestionGenerationConfig != nil {
		base := eff.QuestionGenerationConfig
		eff.QuestionGenerationConfig = *overrides.QuestionGenerationConfig
		if strings.TrimSpace(eff.QuestionGenerationConfig.ModelID) == "" {
			eff.QuestionGenerationConfig.ModelID = base.ModelID
		} else {
			eff.QuestionGenerationConfig.ModelID = strings.TrimSpace(eff.QuestionGenerationConfig.ModelID)
		}
		if eff.QuestionGenerationConfig.CustomInstructions == "" {
			eff.QuestionGenerationConfig.CustomInstructions = base.CustomInstructions
		}
	}
	if overrides.GraphEnabled != nil {
		eff.GraphEnabled = *overrides.GraphEnabled
	}
	if overrides.ImageAttrsEnabled != nil {
		eff.ImageAttrsEnabled = *overrides.ImageAttrsEnabled
		if overrides.ImagePipelineID == nil {
			// Legacy document overrides still select a pipeline. Parameters
			// belong to the selected pipeline and cannot follow a switch.
			id := types.ImagePipelineIDFor(eff.ImageAttrsEnabled)
			if id != eff.ImagePipelineID {
				eff.ImagePipelineParams = nil
			}
			eff.ImagePipelineID = id
		}
	}
	if overrides.ImagePipelineID != nil {
		// The pick and its params travel as one unit: params keyed for one
		// pipeline say nothing to another, so an id without its params would
		// silently run the new pipeline on the old pipeline's switches — and
		// the params are also where every setting of that pipeline lives,
		// including the ones the run reads from this layer.
		eff.ImagePipelineID = types.NormalizeImagePipelineID(*overrides.ImagePipelineID)
		eff.ImagePipelineParams = overrides.ImagePipelineParams
		// The explicit pick also decides the legacy switch, so the fallback
		// path and the run agree on which pipeline this document asked for.
		eff.ImageAttrsEnabled = eff.ImagePipelineID == types.ImagePipelineSmartOCR
	}
	if overrides.ImageVectorEnabled != nil {
		eff.ImageVectorEnabled = *overrides.ImageVectorEnabled
	}
	if overrides.ImageActions != nil {
		base := eff.ImageActions
		// Same rule as types.MergeImageActions: the OCR clause is a unit keyed
		// on a non-empty On. OnUnobserved is a plain bool, so an override that
		// omits On cannot tell "false" from "unset" and is ignored rather than
		// flipping the conservative default.
		if len(overrides.ImageActions.OCR.On) > 0 {
			base.OCR = overrides.ImageActions.OCR
		}
		eff.ImageActions = base
	}
	if overrides.ExtractConfig != nil {
		eff.ExtractConfig = mergeExtractConfig(eff.ExtractConfig, overrides.ExtractConfig)
	}

	// Match KnowledgeBase.IsGraphEnabled: graph fan-out requires extract to be on.
	eff.GraphEnabled = eff.GraphEnabled && eff.ExtractConfig.Enabled

	return eff
}

// validateDefaultFileImportRequirements enforces the VLM/ASR prerequisites that
// ValidateProcessOverrides would otherwise cover, for imports that ship no
// per-import overrides and therefore fall back to the KB defaults.
func validateDefaultFileImportRequirements(
	ctx context.Context,
	kb *types.KnowledgeBase,
	eff types.EffectiveProcessConfig,
	fileType string,
) error {
	fileType = normalizeFileExtension(fileType)
	if IsImageType(fileType) && !eff.VLMConfig.IsEnabled() {
		logger.Error(ctx, "VLM model is not configured")
		return werrors.NewImportPrerequisiteError("上传图片文件需要设置VLM模型")
	}
	if IsAudioType(fileType) && !kb.ASRConfig.IsASREnabled() {
		logger.Error(ctx, "ASR model is not configured")
		return werrors.NewImportPrerequisiteError("上传音频文件需要设置ASR语音识别模型")
	}
	// A video is only readable through its narration and/or its frames, so it
	// has the model prerequisites the selected mode implies; the switch itself
	// was already checked. The requirement message names the missing model so a
	// keyframes-only knowledge base is not told to configure ASR.
	if IsVideoType(fileType) && !videoParseReady(kb) {
		logger.Error(ctx, "Video parsing model is not configured")
		return werrors.NewBadRequestError(videoParseRequirementMessage(kb))
	}
	return nil
}

// validateImportFileTypeForConfig is validateImportFileType plus the one
// exception the video switch introduces: a video is a valid import only for a
// knowledge base that opted in. Keeping this next to the shared gate means the
// generic upload path still rejects video with the same message as before.
func validateImportFileTypeForConfig(kb *types.KnowledgeBase, fileType string) error {
	if IsVideoType(normalizeFileExtension(fileType)) && kb != nil && kb.VideoConfig.Enabled {
		return nil
	}
	return validateImportFileType(fileType)
}

// resolveFileImportProcessConfig is the single gate every file import passes
// through: it rejects unsupported extensions, enforces the VLM/ASR
// prerequisites for the resolved type, and returns the effective processing
// config for task enqueue. Persisting overrides onto the knowledge record stays
// with the caller, which owns the record's lifecycle.
func resolveFileImportProcessConfig(
	ctx context.Context,
	kb *types.KnowledgeBase,
	fileType string,
	processOverrides *types.KnowledgeProcessOverrides,
	enableMultimodel *bool,
) (types.EffectiveProcessConfig, error) {
	if err := validateImportFileTypeForConfig(kb, fileType); err != nil {
		return types.EffectiveProcessConfig{}, err
	}

	eff := ResolveProcessConfig(kb, processOverrides)
	if enableMultimodel != nil && (processOverrides == nil || processOverrides.EnableMultimodel == nil) {
		eff.EnableMultimodel = *enableMultimodel
	}

	if processOverrides != nil {
		if err := validateUploadParserOptions(processOverrides.ParserEngineOverrides); err != nil {
			return eff, err
		}
		if err := validateEffectiveProcessOverrides(eff, kb, []string{fileType}); err != nil {
			return eff, err
		}
	} else if err := validateDefaultFileImportRequirements(ctx, kb, eff, fileType); err != nil {
		return eff, err
	}

	return eff, nil
}

// ValidateProcessOverrides validates batch overrides against file types in the upload.
func ValidateProcessOverrides(
	ctx context.Context,
	kb *types.KnowledgeBase,
	overrides *types.KnowledgeProcessOverrides,
	fileTypes []string,
) error {
	if overrides == nil {
		return nil
	}
	if err := validateUploadParserOptions(overrides.ParserEngineOverrides); err != nil {
		return err
	}
	return validateEffectiveProcessOverrides(ResolveProcessConfig(kb, overrides), kb, fileTypes)
}

// Validate the final config, including the legacy enableMultimodel argument
// applied by upload and reparse callers, before persisting or enqueueing it.
func validateEffectiveProcessOverrides(
	eff types.EffectiveProcessConfig, kb *types.KnowledgeBase, fileTypes []string,
) error {
	hasImage := false
	hasAudio := false
	hasVideo := false
	for _, ft := range fileTypes {
		if IsImageType(ft) {
			hasImage = true
		}
		if IsAudioType(ft) {
			hasAudio = true
		}
		if IsVideoType(ft) {
			hasVideo = true
		}
	}

	if hasImage {
		if !eff.VLMConfig.IsEnabled() {
			return werrors.NewImportPrerequisiteError("上传图片文件需要设置VLM模型")
		}
	}

	if hasAudio && !eff.ASRConfig.IsASREnabled() {
		return werrors.NewImportPrerequisiteError("上传音频文件需要设置ASR语音识别模型")
	}

	// Video parsing reads the narration and/or the frames, so the mode decides
	// which model is required. Rejecting here beats discovering it in the
	// worker, which would archive the file instead of indexing it.
	if hasVideo && !videoParseReady(kb) {
		return werrors.NewBadRequestError(videoParseRequirementMessage(kb))
	}

	if err := types.ValidateEffectiveProcessPromptInstructions(eff); err != nil {
		return werrors.NewBadRequestError(err.Error())
	}
	if eff.EnableMultimodel {
		if err := ValidateImagePipelineParams(eff.ImagePipelineID, eff.ImagePipelineParams); err != nil {
			return werrors.NewBadRequestError(err.Error())
		}
	}

	return nil
}

// ApplyKnowledgeProcessOverrides validates optional overrides, persists them on the
// knowledge record, and returns the effective config for task enqueue.
func ApplyKnowledgeProcessOverrides(
	ctx context.Context,
	kb *types.KnowledgeBase,
	knowledge *types.Knowledge,
	processOverrides *types.KnowledgeProcessOverrides,
	fileTypes []string,
	enableMultimodel *bool,
) (types.EffectiveProcessConfig, error) {
	eff := ResolveProcessConfig(kb, processOverrides)
	if enableMultimodel != nil && (processOverrides == nil || processOverrides.EnableMultimodel == nil) {
		eff.EnableMultimodel = *enableMultimodel
	}
	if processOverrides == nil {
		return eff, nil
	}
	if err := validateUploadParserOptions(processOverrides.ParserEngineOverrides); err != nil {
		return eff, err
	}
	if err := validateEffectiveProcessOverrides(eff, kb, fileTypes); err != nil {
		return eff, err
	}
	if err := knowledge.SetProcessOverrides(processOverrides); err != nil {
		return eff, err
	}
	return eff, nil
}

// reparseFileTypes derives the file types used to validate overrides on reparse.
// Manual knowledge has no file; URL imports validate as html.
func reparseFileTypes(k *types.Knowledge) []string {
	if k == nil || k.IsManual() {
		return nil
	}
	if k.Type == "url" {
		return []string{"html"}
	}
	ft := k.FileType
	if ft == "" && k.FileName != "" {
		ft = getFileType(k.FileName)
	}
	if ft == "" {
		return nil
	}
	return []string{ft}
}

func defaultQuestionGenerationConfig(kb *types.KnowledgeBase) types.QuestionGenerationConfig {
	var config types.QuestionGenerationConfig
	if kb == nil {
		return config
	}
	if kb.QuestionGenerationConfig != nil {
		config = *kb.QuestionGenerationConfig
	}
	config.ModelID = strings.TrimSpace(config.ModelID)
	if config.ModelID == "" {
		config.ModelID = strings.TrimSpace(kb.SummaryModelID)
	}
	return config
}

func derefExtractConfig(cfg *types.ExtractConfig) types.ExtractConfig {
	if cfg == nil {
		return types.ExtractConfig{}
	}
	return *cfg
}

func mergeChunkingConfig(base types.ChunkingConfig, override *types.ChunkingConfigOverride) types.ChunkingConfig {
	if override == nil {
		return base
	}
	result := base
	if override.ChunkSize != 0 {
		result.ChunkSize = override.ChunkSize
	}
	if override.ChunkOverlap != 0 {
		result.ChunkOverlap = override.ChunkOverlap
	}
	if len(override.Separators) > 0 {
		result.Separators = override.Separators
	}
	if len(override.ParserEngineRules) > 0 {
		result.ParserEngineRules = override.ParserEngineRules
	}
	// EnableParentChild is authoritative: callers send a full chunking snapshot,
	// so an explicit false must be able to turn parent-child off (not just on).
	result.EnableParentChild = override.EnableParentChild
	if override.ParentChunkSize != 0 {
		result.ParentChunkSize = override.ParentChunkSize
	}
	if override.ChildChunkSize != 0 {
		result.ChildChunkSize = override.ChildChunkSize
	}
	if override.Strategy != "" {
		result.Strategy = override.Strategy
	}
	if override.TokenLimit != nil {
		result.TokenLimit = *override.TokenLimit
	}
	if len(override.Languages) > 0 {
		result.Languages = override.Languages
	}
	if override.TableMetadataInstructions != "" {
		result.TableMetadataInstructions = override.TableMetadataInstructions
	}
	return result
}

func mergeExtractConfig(base types.ExtractConfig, override *types.ExtractConfig) types.ExtractConfig {
	if override == nil {
		return base
	}
	result := base
	result.Enabled = override.Enabled
	if override.Text != "" {
		result.Text = override.Text
	}
	if len(override.Tags) > 0 {
		result.Tags = override.Tags
	}
	if len(override.Nodes) > 0 {
		result.Nodes = override.Nodes
	}
	if len(override.Relations) > 0 {
		result.Relations = override.Relations
	}
	if override.CustomInstructions != "" {
		result.CustomInstructions = override.CustomInstructions
	}
	return result
}

// Uploads may tune document formatting. Connection details, secrets and any
// newly introduced parser options stay under workspace control by default.
func validateUploadParserOptions(options map[string]string) error {
	for key := range options {
		switch key {
		case "pdf_force_scanned", xlsxFirstRowAsHeaderOverride, "xlsx_percent_as_text",
			"mineru_enable_formula", "mineru_enable_table", "mineru_enable_ocr",
			"mineru_parse_method", "mineru_language",
			"mineru_cloud_enable_formula", "mineru_cloud_enable_table", "mineru_cloud_enable_ocr",
			"mineru_cloud_language",
			"odl_markdown_with_html", "paddleocr_vl_use_seal_recognition", "paddleocr_vl_use_chart_recognition",
			"paddleocr_vl_cloud_use_seal_recognition", "paddleocr_vl_cloud_use_chart_recognition":
		default:
			return werrors.NewBadRequestError(
				"Unsupported per-document parser option. Configure connections and credentials in workspace settings.",
			)
		}
	}
	return nil
}

// MergeParserEngineOverrides checks again at execution time. Old records,
// imported metadata and queued retries may predate upload validation.
func MergeParserEngineOverrides(tenantOverrides, uploadOverrides map[string]string) (map[string]string, error) {
	if err := validateUploadParserOptions(uploadOverrides); err != nil {
		return nil, err
	}
	merged := make(map[string]string, len(tenantOverrides)+len(uploadOverrides))
	for k, v := range tenantOverrides {
		merged[k] = v
	}
	for k, v := range uploadOverrides {
		merged[k] = v
	}
	return merged, nil
}
