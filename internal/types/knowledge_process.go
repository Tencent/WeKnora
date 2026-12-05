package types

// KnowledgeProcessOverrides stores per-upload parse config overrides in knowledge metadata.
type KnowledgeProcessOverrides struct {
	// SummaryEnabled defaults to true when omitted for backward compatibility.
	SummaryEnabled           *bool                     `json:"summary_enabled,omitempty"`
	ParserEngineRules        []ParserEngineRule        `json:"parser_engine_rules,omitzero"`
	ChunkingConfig           *ChunkingConfigOverride   `json:"chunking_config,omitempty"`
	EnableMultimodel         *bool                     `json:"enable_multimodel,omitempty"`
	VLMConfig                *VLMConfig                `json:"vlm_config,omitempty"`
	ASRConfig                *ASRConfig                `json:"asr_config,omitempty"`
	QuestionGenerationConfig *QuestionGenerationConfig `json:"question_generation_config,omitempty"`
	GraphEnabled             *bool                     `json:"graph_enabled,omitempty"`
	// ImageAttrsEnabled overrides the knowledge base's attribute-observed image
	// pipeline switch for this one document. nil keeps the knowledge base's
	// setting.
	ImageAttrsEnabled *bool `json:"image_attrs_enabled,omitempty"`
	// ImagePipelineID overrides which image pipeline runs for this one
	// document. nil keeps the knowledge base's resolved pipeline. When set,
	// ImagePipelineParams travels with it: the params of one pipeline are
	// meaningless to another, so the pair is replaced as a unit.
	ImagePipelineID *ImagePipelineID `json:"image_pipeline,omitempty"`
	// ImagePipelineParams are the overridden pipeline's private tunables. They
	// are only applied together with ImagePipelineID.
	ImagePipelineParams map[string]any `json:"image_pipeline_params,omitempty"`
	// ImageVectorEnabled overrides image vector indexing for this document.
	// It does not change the KB-wide retrieval setting or embedding model.
	ImageVectorEnabled *bool `json:"image_vector_enabled,omitempty"`
	// ImageActions overrides rows of the attribute->work table for this document
	// (merged per action key on top of the knowledge base's table).
	// nil keeps the knowledge base's setting.
	ImageActions  *ImageActionsConfig `json:"image_actions,omitempty"`
	ExtractConfig *ExtractConfig      `json:"extract_config,omitempty"`
	// ParserEngineOverrides passes key-value configuration to docreader parsers
	// (e.g. pdf_force_scanned=true). Merged with workspace-level overrides in the
	// parse pipeline. Only document processing options are accepted here.
	ParserEngineOverrides map[string]string `json:"parser_engine_overrides,omitempty"`
}

// ChunkingConfigOverride records whether a document supplied a token budget
// or an explicit chunk overlap. Pointer fields distinguish "not set"
// (inherit the knowledge base value) from an explicit zero (disable it).
type ChunkingConfigOverride struct {
	ChunkingConfig
	// TokenLimit inherits the knowledge base budget when nil and disables it when zero.
	TokenLimit *int `json:"token_limit,omitempty" minimum:"0" maximum:"100000" extensions:"x-agent"`
	// ChunkOverlap inherits the knowledge base overlap when nil and disables it when zero.
	ChunkOverlap *int `json:"chunk_overlap,omitempty" minimum:"0" maximum:"5000" extensions:"x-agent"`
}

// EffectiveProcessConfig is the merged view used by the parse pipeline.
type EffectiveProcessConfig struct {
	SummaryEnabled           bool
	ChunkingConfig           ChunkingConfig
	EnableMultimodel         bool
	VLMConfig                VLMConfig
	ASRConfig                ASRConfig
	QuestionGenerationConfig QuestionGenerationConfig
	GraphEnabled             bool
	ImageAttrsEnabled        bool
	ImageVectorEnabled       bool
	ImageActions             ImageActionsConfig
	ImagePipelineID          ImagePipelineID
	// ImagePipelineParams carries every setting that pipeline declares, each
	// under that pipeline's slot — including the ones this layer needs to read
	// (the page-straightening mode, the OCR fallback clause). There is no second
	// copy of them above: a run reads this map for them, and the trace echoes
	// the same map, so what ran and what was recorded cannot disagree.
	ImagePipelineParams map[string]any
	ExtractConfig       ExtractConfig
}
