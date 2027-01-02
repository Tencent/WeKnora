package types

// KnowledgeProcessOverrides stores per-upload parse config overrides in knowledge metadata.
type KnowledgeProcessOverrides struct {
	// SummaryEnabled defaults to true when omitted for backward compatibility.
	SummaryEnabled           *bool                             `json:"summary_enabled,omitempty"`
	ParserEngineRules        []ParserEngineRule                `json:"parser_engine_rules,omitzero"`
	ChunkingConfig           *ChunkingConfigOverride           `json:"chunking_config,omitempty"`
	EnableMultimodel         *bool                             `json:"enable_multimodel,omitempty"`
	VLMConfig                *VLMConfigOverride                `json:"vlm_config,omitempty"`
	ASRConfig                *ASRConfigOverride                `json:"asr_config,omitempty"`
	QuestionGenerationConfig *QuestionGenerationConfigOverride `json:"question_generation_config,omitempty"`
	GraphEnabled             *bool                             `json:"graph_enabled,omitempty"`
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
	ImageActions  *ImageActionsConfig    `json:"image_actions,omitempty"`
	ExtractConfig *ExtractConfigOverride `json:"extract_config,omitempty"`
	// ParserEngineOverrides passes key-value configuration to docreader parsers
	// (e.g. pdf_force_scanned=true). Merged with workspace-level overrides in the
	// parse pipeline. Only document processing options are accepted here.
	ParserEngineOverrides map[string]string `json:"parser_engine_overrides,omitempty"`
}

// ChunkingConfigOverride preserves explicit zero values and empty lists across metadata writes.
type ChunkingConfigOverride struct {
	// Chunk size in characters. Empty on create uses the server default.
	ChunkSize int `json:"chunk_size,omitempty" minimum:"100" maximum:"10000" extensions:"x-agent"`
	// Chunk overlap in characters.
	ChunkOverlap *int `json:"chunk_overlap,omitempty" minimum:"0" maximum:"5000" extensions:"x-agent"`
	// Separators, in the order they are tried.
	Separators []string `json:"separators,omitzero" extensions:"x-agent,x-agent-maximum=20"`
	// ParserEngineRules configures which parser engine to use for each file type.
	// An empty list selects the default engine.
	ParserEngineRules []ParserEngineRule `json:"parser_engine_rules,omitzero" extensions:"x-agent,x-agent-response"`
	// EnableParentChild splits into large parent chunks and small child chunks.
	// Search matches a child and returns its parent.
	EnableParentChild *bool `json:"enable_parent_child,omitempty" extensions:"x-agent"`
	// ParentChunkSize is the size of parent chunks (default: 4096).
	// Only used when EnableParentChild is true.
	ParentChunkSize int `json:"parent_chunk_size,omitempty" minimum:"1" maximum:"20000" extensions:"x-agent"`
	// ChildChunkSize is the size of child chunks used for embedding (default: 384).
	// Only used when EnableParentChild is true.
	ChildChunkSize int `json:"child_chunk_size,omitempty" minimum:"1" maximum:"10000" extensions:"x-agent"`
	// Strategy selects how documents are split: auto, heading, heuristic,
	// recursive, legacy or custom_separator (pre-chunked documents: split
	// on CustomSeparator only). Empty keeps the server default.
	Strategy string `json:"strategy,omitempty" enums:"auto,heading,heuristic,recursive,legacy,custom_separator" extensions:"x-agent"`
	// CustomSeparator holds the pre-chunked document marker: chunk
	// boundaries were decided upstream (AI pipeline / engineering tooling)
	// and segments are joined by this literal marker (e.g. "======" or
	// "<|chunk|>"). Only honored with the custom_separator strategy; the
	// marker is removed from chunk content so it never reaches embeddings
	// or RAG output. Empty keeps the KB-level marker.
	CustomSeparator string `json:"custom_separator,omitempty" extensions:"x-agent"`
	// CustomSeparatorOnly selects "marker only" mode of the
	// custom_separator strategy: one marker-delimited segment = one chunk.
	CustomSeparatorOnly bool `json:"custom_separator_only,omitempty" extensions:"x-agent"`
	// TokenLimit caps chunk size in approximate tokens. 0 uses ChunkSize as a character count.
	TokenLimit *int `json:"token_limit,omitempty" minimum:"0" maximum:"100000" extensions:"x-agent"`
	// Languages hints the splitter, for example de or zh. Empty detects the language from the document.
	Languages []string `json:"languages,omitzero" extensions:"x-agent,x-agent-maximum=20"`
	// TableMetadataInstructions is extra guidance for CSV and Excel summaries. The output format stays fixed.
	TableMetadataInstructions string `json:"table_metadata_instructions,omitempty" extensions:"x-agent,x-agent-detail,x-agent-max-bytes=4000"`
}

// VLMConfigOverride selects a model or customizes its output independently.
type VLMConfigOverride struct {
	// Enabled turns image captions on. Also send vlm_model_id.
	Enabled *bool `json:"enabled,omitempty" extensions:"x-agent=vlm_enabled"`
	// Model that writes image captions. model.list returns the ids.
	ModelID string `json:"model_id,omitempty" extensions:"x-agent=vlm_model_id"`
	// DescriptionLanguage is the language of generated image captions. Empty follows the document language.
	DescriptionLanguage string `json:"description_language,omitempty" extensions:"x-agent=vlm_language"`
	// CustomInstructions adds image-reading guidance. The OCR and Markdown format stay fixed.
	CustomInstructions string `json:"custom_instructions,omitempty" extensions:"x-agent=vlm_instructions,x-agent-detail,x-agent-max-bytes=4000"`

	// Legacy inline connections are replaced as a unit.
	ModelName     string `json:"model_name,omitempty"`
	BaseURL       string `json:"base_url,omitempty"`
	APIKey        string `json:"api_key,omitempty"`
	InterfaceType string `json:"interface_type,omitempty"`
}

// ASRConfigOverride contains per-document transcription settings.
type ASRConfigOverride struct {
	// Enabled turns speech transcription on. Also send asr_model_id.
	Enabled *bool `json:"enabled,omitempty" extensions:"x-agent=asr_enabled"`
	// Model that transcribes audio. model.list returns the ids.
	ModelID string `json:"model_id,omitempty" extensions:"x-agent=asr_model_id"`
	// Language is an optional hint for transcription, such as zh or en.
	Language string `json:"language,omitempty" extensions:"x-agent=asr_language"`
}

// QuestionGenerationConfigOverride contains per-document question settings.
type QuestionGenerationConfigOverride struct {
	// Enabled turns question generation on. Generated questions are indexed beside the chunk.
	Enabled *bool `json:"enabled,omitempty" extensions:"x-agent=question_generation_enabled"`
	// ModelID selects a chat model for questions. Empty inherits the summary model.
	ModelID string `json:"model_id,omitempty" extensions:"x-agent=question_model_id"`
	// QuestionCount is how many questions to write per chunk, from 1 to 10.
	QuestionCount int `json:"question_count,omitempty" minimum:"1" maximum:"10" extensions:"x-agent=question_count"`
	// CustomInstructions describes who the questions are for. The question format stays fixed.
	CustomInstructions string `json:"custom_instructions,omitempty" extensions:"x-agent=question_instructions,x-agent-detail,x-agent-max-bytes=4000"`
}

// ExtractConfigOverride preserves explicit zero values and empty lists across metadata writes.
type ExtractConfigOverride struct {
	// Enabled turns graph extraction on. Node and relation types are edited in the knowledge base editor.
	Enabled *bool `json:"enabled,omitempty" extensions:"x-agent=extract_enabled"`
	// Text is the extraction prompt. Required when extraction is on and no text is saved yet.
	Text string `json:"text,omitempty" extensions:"x-agent=extract_text,x-agent-detail,x-agent-max-bytes=8000"`
	// Tags are the entity labels extraction may use.
	Tags      []string         `json:"tags,omitzero" extensions:"x-agent=extract_tags,x-agent-maximum=50"`
	Nodes     []*GraphNode     `json:"nodes,omitzero"`
	Relations []*GraphRelation `json:"relations,omitzero"`
	// CustomInstructions adds domain guidance. The graph output format stays fixed.
	CustomInstructions string `json:"custom_instructions,omitempty" extensions:"x-agent=extract_instructions,x-agent-detail,x-agent-max-bytes=4000"`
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
