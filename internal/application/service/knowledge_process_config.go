package service

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	werrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/infrastructure/chunker"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

const (
	xlsxFirstRowAsHeaderOverride = "xlsx_first_row_as_header"
	minChunkSize                 = 100
	maxChunkSize                 = 10000
)

// ValidateChunkSize enforces the KB API's character range. Zero inherits the
// KB setting on upload and selects the splitter default on KB creation.
func ValidateChunkSize(size int) error {
	if size != 0 && (size < minChunkSize || size > maxChunkSize) {
		msg := fmt.Sprintf("chunk_size must be between %d and %d", minChunkSize, maxChunkSize)
		return werrors.NewBadRequestError(msg)
	}
	return nil
}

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
	if o := overrides.VLMConfig; o != nil {
		cfg := &eff.VLMConfig
		if o.ModelID != "" || o.ModelName != "" || o.BaseURL != "" {
			// Never combine a supplied endpoint with credentials inherited from the KB.
			// A legacy inline KB can be enabled by its endpoint alone.
			// Keep its effective switch when moving to a model ID.
			cfg.Enabled = eff.EnableMultimodel
			cfg.ModelID = o.ModelID
			cfg.ModelName, cfg.BaseURL = o.ModelName, o.BaseURL
			cfg.APIKey, cfg.InterfaceType = o.APIKey, o.InterfaceType
		}
		if o.Enabled != nil {
			cfg.Enabled = *o.Enabled
			eff.EnableMultimodel = cfg.Enabled
		}
		if o.DescriptionLanguage != "" {
			cfg.DescriptionLanguage = o.DescriptionLanguage
		}
		if o.CustomInstructions != "" {
			cfg.CustomInstructions = o.CustomInstructions
		}
	}
	if overrides.EnableMultimodel != nil {
		eff.EnableMultimodel = *overrides.EnableMultimodel
		eff.VLMConfig.Enabled = eff.EnableMultimodel
	}
	if o := overrides.ASRConfig; o != nil {
		if o.Enabled != nil {
			eff.ASRConfig.Enabled = *o.Enabled
		}
		if o.ModelID != "" {
			eff.ASRConfig.ModelID = o.ModelID
		}
		if o.Language != "" {
			eff.ASRConfig.Language = o.Language
		}
	}
	if o := overrides.QuestionGenerationConfig; o != nil {
		if o.Enabled != nil {
			eff.QuestionGenerationConfig.Enabled = *o.Enabled
		}
		if id := strings.TrimSpace(o.ModelID); id != "" {
			eff.QuestionGenerationConfig.ModelID = id
		}
		if o.QuestionCount != 0 {
			eff.QuestionGenerationConfig.QuestionCount = o.QuestionCount
		}
		if o.CustomInstructions != "" {
			eff.QuestionGenerationConfig.CustomInstructions = o.CustomInstructions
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
	return nil
}

// withMultimodalFlag keeps the old top-level upload flag on the document too.
// Workers re-read the document on every attempt instead of trusting a queued default.
func withMultimodalFlag(o *types.KnowledgeProcessOverrides, enabled *bool) *types.KnowledgeProcessOverrides {
	if enabled == nil || (o != nil && o.EnableMultimodel != nil) {
		return o
	}
	var result types.KnowledgeProcessOverrides
	if o != nil {
		result = *o
	}
	result.EnableMultimodel = enabled
	return &result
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
) (types.EffectiveProcessConfig, error) {
	if err := validateImportFileType(fileType); err != nil {
		return types.EffectiveProcessConfig{}, err
	}

	eff := ResolveProcessConfig(kb, processOverrides)

	if processOverrides != nil {
		if err := validateUploadOptions(processOverrides); err != nil {
			return eff, err
		}
		if err := validateEffectiveProcessOverrides(eff, []string{fileType}); err != nil {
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
	if err := validateUploadOptions(overrides); err != nil {
		return err
	}
	return validateEffectiveProcessOverrides(ResolveProcessConfig(kb, overrides), fileTypes)
}

// Validate the final config, including the legacy enableMultimodel argument
// applied by upload and reparse callers, before persisting or enqueueing it.
func validateEffectiveProcessOverrides(eff types.EffectiveProcessConfig, fileTypes []string) error {
	hasImage := false
	hasAudio := false
	for _, ft := range fileTypes {
		if IsImageType(ft) {
			hasImage = true
		}
		if IsAudioType(ft) {
			hasAudio = true
		}
	}

	if hasImage {
		if !eff.EnableMultimodel || !eff.VLMConfig.IsEnabled() {
			return werrors.NewImportPrerequisiteError("上传图片文件需要设置VLM模型")
		}
	}

	if hasAudio && !eff.ASRConfig.IsASREnabled() {
		return werrors.NewImportPrerequisiteError("上传音频文件需要设置ASR语音识别模型")
	}

	if err := types.ValidateEffectiveProcessPromptInstructions(eff); err != nil {
		return werrors.NewBadRequestError(err.Error())
	}
	if eff.EnableMultimodel {
		if err := ValidateImagePipelineParams(eff.ImagePipelineID, eff.ImagePipelineParams); err != nil {
			return werrors.NewBadRequestError(err.Error())
		}
		if !eff.VLMConfig.IsEnabled() {
			return werrors.NewImportPrerequisiteError("启用多模态处理需要设置VLM模型")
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
	processOverrides = withMultimodalFlag(processOverrides, enableMultimodel)
	eff := ResolveProcessConfig(kb, processOverrides)
	if processOverrides == nil {
		return eff, nil
	}
	if err := validateUploadOptions(processOverrides); err != nil {
		return eff, err
	}
	if err := validateEffectiveProcessOverrides(eff, fileTypes); err != nil {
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
	if override.ChunkOverlap != nil {
		result.ChunkOverlap = *override.ChunkOverlap
		// The splitter treats a pair of zeroes as unset.
		if result.ChunkSize == 0 && result.ChunkOverlap == 0 {
			result.ChunkSize = chunker.DefaultChunkSize
		}
	}
	if override.Separators != nil {
		result.Separators = override.Separators
	}
	if override.ParserEngineRules != nil {
		result.ParserEngineRules = override.ParserEngineRules
	}
	if override.EnableParentChild != nil {
		result.EnableParentChild = *override.EnableParentChild
	}
	if override.ParentChunkSize != 0 {
		result.ParentChunkSize = override.ParentChunkSize
	}
	if override.ChildChunkSize != 0 {
		result.ChildChunkSize = override.ChildChunkSize
	}
	// Strategy is authoritative for the custom-separator marker: the marker
	// fields are only meaningful under the "custom_separator" strategy, so
	// selecting any other strategy during upload must clear a marker
	// inherited from the KB (otherwise it would silently re-activate after
	// the chunker-side migration of marker-without-strategy configs).
	if override.Strategy != "" {
		result.Strategy = override.Strategy
		if override.Strategy != chunker.StrategyCustomSeparator {
			result.CustomSeparator = ""
			result.CustomSeparatorOnly = false
		} else {
			// Explicitly re-selecting the strategy lets the override steer
			// the mode flag even when it inherits the KB marker.
			result.CustomSeparatorOnly = override.CustomSeparatorOnly
		}
	}
	if override.TokenLimit != nil {
		result.TokenLimit = *override.TokenLimit
	}
	if override.Languages != nil {
		result.Languages = override.Languages
	}
	if override.TableMetadataInstructions != "" {
		result.TableMetadataInstructions = override.TableMetadataInstructions
	}
	// Pre-chunked document marker: a non-empty override marker replaces the
	// inherited one and carries its mode flag. An empty marker keeps the
	// KB-level setting (omitempty on the wire).
	if override.CustomSeparator != "" {
		result.CustomSeparator = override.CustomSeparator
		result.CustomSeparatorOnly = override.CustomSeparatorOnly
	}
	return result
}

func mergeExtractConfig(base types.ExtractConfig, override *types.ExtractConfigOverride) types.ExtractConfig {
	if override == nil {
		return base
	}
	result := base
	if override.Enabled != nil {
		result.Enabled = *override.Enabled
	}
	if override.Text != "" {
		result.Text = override.Text
	}
	if override.Tags != nil {
		result.Tags = override.Tags
	}
	if override.Nodes != nil {
		result.Nodes = override.Nodes
	}
	if override.Relations != nil {
		result.Relations = override.Relations
	}
	if override.CustomInstructions != "" {
		result.CustomInstructions = override.CustomInstructions
	}
	return result
}

// Validate only submitted options so an unrelated override can still inherit
// an older KB setting. Workers bound legacy sizes when building the splitter.
func validateUploadOptions(overrides *types.KnowledgeProcessOverrides) error {
	if overrides.ChunkingConfig != nil {
		if err := ValidateChunkSize(overrides.ChunkingConfig.ChunkSize); err != nil {
			return err
		}
	}
	return validateUploadParserOptions(overrides.ParserEngineOverrides)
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

func documentParserOptions(
	tenant, document map[string]string, config types.ChunkingConfig, fileType string,
) (map[string]string, error) {
	// Apply the effective engine rule above workspace defaults, then give
	// explicit document options (including a false Excel header switch) priority.
	rules := make(map[string]string)
	applyParserRuleOverrides(rules, config, fileType)
	for key, value := range document {
		rules[key] = value
	}
	return MergeParserEngineOverrides(tenant, rules)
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
