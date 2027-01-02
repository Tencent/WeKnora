package types

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
)

// BuiltinAgentID constants for built-in agents
const (
	// BuiltinQuickAnswerID is the ID for the built-in quick answer (RAG) agent
	BuiltinQuickAnswerID = "builtin-quick-answer"
	// BuiltinSmartReasoningID is the ID for the built-in smart reasoning (ReAct) agent
	BuiltinSmartReasoningID = "builtin-smart-reasoning"
	// BuiltinDeepResearcherID is the ID for the built-in deep researcher agent
	BuiltinDeepResearcherID = "builtin-deep-researcher"
	// BuiltinDataAnalystID is the ID for the built-in data analyst agent
	BuiltinDataAnalystID = "builtin-data-analyst"
	// BuiltinKnowledgeGraphExpertID is the ID for the built-in knowledge graph expert agent
	BuiltinKnowledgeGraphExpertID = "builtin-knowledge-graph-expert"
	// BuiltinDocumentAssistantID is the ID for the built-in document assistant agent
	BuiltinDocumentAssistantID = "builtin-document-assistant"
	// BuiltinWikiResearcherID is the ID for the built-in wiki researcher agent
	BuiltinWikiResearcherID = "builtin-wiki-researcher"
	// BuiltinWikiFixerID is the ID for the built-in wiki fixer agent
	BuiltinWikiFixerID = "builtin-wiki-fixer"
	// BuiltinSkillInstallerID is the ID for the built-in skill installer agent
	BuiltinSkillInstallerID = "builtin-skill-installer"
	// BuiltinWeKnoraAssistantID is the built-in assistant that manages
	// WeKnora itself (documents, parsing, Wiki health) for the signed-in user.
	BuiltinWeKnoraAssistantID = "builtin-weknora-assistant"
)

// GrantsOperationCatalog reports whether agent may run WeKnora management
// operations. Only the built-in assistant does; the ID alone is not enough,
// since it must come from the built-in registry rather than a stored record.
func GrantsOperationCatalog(agent *CustomAgent) bool {
	return agent != nil && agent.IsBuiltin && agent.ID == BuiltinWeKnoraAssistantID
}

// GrantsProductDocs reports whether agent may read the WeKnora documentation
// bundled with the server. The docs are public, so unlike operations this
// needs no signed-in user; it is still limited to the built-in assistant.
func GrantsProductDocs(agent *CustomAgent) bool {
	return agent != nil && agent.IsBuiltin && agent.ID == BuiltinWeKnoraAssistantID
}

// UsesWorkspaceModelFallback reports whether a built-in agent runs without
// its own model_id and rerank_model_id. These agents are hidden from agent
// management, so a user cannot configure them; the run resolves the chat
// model from its knowledge base or the system KnowledgeQA default, and the
// rerank model from the workspace.
func UsesWorkspaceModelFallback(agent *CustomAgent) bool {
	return agent != nil && agent.IsBuiltin &&
		(agent.ID == BuiltinWikiFixerID || agent.ID == BuiltinWeKnoraAssistantID)
}

// RunsInSharedKBWorkspace reports whether a built-in agent opened on one
// shared knowledge base runs in that KB's source workspace when the caller
// may edit it, so KB-scoped models and Wiki tools resolve there.
func RunsInSharedKBWorkspace(agent *CustomAgent) bool {
	return agent != nil && agent.IsBuiltin &&
		(agent.ID == BuiltinWikiFixerID || agent.ID == BuiltinWeKnoraAssistantID)
}

// AgentMode constants for agent running mode
const (
	// AgentModeQuickAnswer is the RAG mode for quick Q&A
	AgentModeQuickAnswer = "quick-answer"
	// AgentModeSmartReasoning is the ReAct mode for multi-step reasoning
	AgentModeSmartReasoning = "smart-reasoning"
)

// AgentType constants for Smart-Reasoning agent presets.
// These presets bundle a recommended system prompt template,
// tool allowlist, KB compatibility hint, and other defaults so users
// don't have to configure everything from scratch.
// AgentTypeCustom means the user wants full control and we won't
// auto-fill anything based on the preset.
const (
	// AgentTypeRAGQA prefers vector/keyword chunk retrieval on document KBs.
	AgentTypeRAGQA = "rag-qa"
	// AgentTypeWikiQA prefers wiki-page navigation on wiki-enabled KBs.
	AgentTypeWikiQA = "wiki-qa"
	// AgentTypeHybridRAGWiki orchestrates Wiki + RAG on KBs where both are enabled.
	AgentTypeHybridRAGWiki = "hybrid-rag-wiki"
	// AgentTypeDataAnalysis runs structured queries and statistics over tabular files (CSV, Excel)
	// uploaded into the KB. Retrieval semantics (vector/wiki/…) are largely
	// irrelevant — this type is about data_schema + query_table tools.
	AgentTypeDataAnalysis = "data-analysis"
	// AgentTypeCustom is the "no preset" option; user-configured end to end.
	AgentTypeCustom = "custom"
)

// AgentUsageSummary counts completed answers, sessions and identified users in the reporting window.
type AgentUsageSummary struct {
	Answers  int64 `json:"answers"`
	Sessions int64 `json:"sessions"`
	Users    int64 `json:"users"`
}

// AgentUsageRow associates activity with the workspace that owns the agent.
type AgentUsageRow struct {
	AgentID           string
	AgentTenantID     uint64
	AgentUsageSummary `gorm:"embedded"`
}

// CustomAgent represents a configurable AI agent (similar to GPTs)
type CustomAgent struct {
	UsageSummary *AgentUsageSummary `yaml:"-" json:"usage_summary,omitempty" gorm:"-"`
	// Unique identifier of the agent (composite primary key with TenantID)
	// For built-in agents, this is 'builtin-quick-answer' or 'builtin-smart-reasoning'
	// For custom agents, this is a UUID
	ID string `yaml:"id" json:"id" gorm:"type:varchar(36);primaryKey" extensions:"x-agent=agent_id"`
	// Name of the agent
	Name string `yaml:"name" json:"name" gorm:"type:varchar(255);not null" extensions:"x-agent"`
	// Description of the agent
	Description string `yaml:"description" json:"description" gorm:"type:text" extensions:"x-agent"`
	// Avatar/Icon of the agent (emoji or icon name)
	Avatar string `yaml:"avatar" json:"avatar" gorm:"type:varchar(64)"`
	// Whether this is a built-in agent (normal mode / agent mode)
	IsBuiltin bool `yaml:"is_builtin" json:"is_builtin" gorm:"default:false" extensions:"x-agent"`
	// Tenant ID (composite primary key with ID)
	TenantID uint64 `yaml:"tenant_id" json:"tenant_id" gorm:"primaryKey"`
	// Created by user ID
	CreatedBy string `yaml:"created_by" json:"created_by" gorm:"type:varchar(36)"`

	// Agent configuration
	Config CustomAgentConfig `yaml:"config" json:"config" gorm:"type:json" extensions:"x-agent"`

	// Timestamps
	CreatedAt time.Time      `yaml:"created_at" json:"created_at"`
	UpdatedAt time.Time      `yaml:"updated_at" json:"updated_at" extensions:"x-agent"`
	DeletedAt gorm.DeletedAt `yaml:"deleted_at" json:"deleted_at" gorm:"index"`

	// CreatorName 由 list handler 在返回前批量回填，作用同 KnowledgeBase.CreatorName：
	// 让前端列表卡片区分「我创建」与「同空间其他成员创建」。不落库，内建 agent / 老数据
	// 仍可能为空。
	CreatorName string `yaml:"-" json:"creator_name,omitempty" gorm:"-" extensions:"x-agent"`
}

// maxAgentAvatarLength mirrors the custom_agents.avatar column limit
// (varchar(64)). See ValidateAvatar for why this is checked at the API
// boundary instead of being left to the database.
const maxAgentAvatarLength = 64

// ValidateAvatar rejects an avatar value the DB column cannot store.
//
// Without it, an oversized avatar (a data-URI icon, say) reaches postgres
// unchecked and comes back as a raw driver error — "ERROR: value too long for
// type character varying(64) (SQLSTATE 22001)" — which is then forwarded to
// the client as a 500. That is two problems at once: the caller only learns
// the real limit from a crash, and internal database details leak into a
// public API. Checking here turns it into an ordinary 400 that names the
// limit, like the other request validations.
func (a *CustomAgent) ValidateAvatar() error {
	if a == nil {
		return nil
	}
	if n := len([]rune(a.Avatar)); n > maxAgentAvatarLength {
		return fmt.Errorf("avatar must not exceed %d characters, got %d", maxAgentAvatarLength, n)
	}
	return nil
}

// CustomAgentConfig represents the configuration of a custom agent
type CustomAgentConfig struct {
	// ===== Basic Settings =====
	// Agent mode: "quick-answer" for RAG mode, "smart-reasoning" for ReAct agent mode
	AgentMode string `yaml:"agent_mode" json:"agent_mode" extensions:"x-agent"`
	// AgentType is a preset category under smart-reasoning mode that pre-fills
	// system prompt, allowed tools and recommended KB compatibility.
	// Valid values: "rag-qa", "wiki-qa", "hybrid-rag-wiki", "custom".
	// Empty / unknown values are treated as "custom" (no preset applied).
	// Ignored for quick-answer mode.
	AgentType string `yaml:"agent_type" json:"agent_type,omitempty" extensions:"x-agent"`
	// System prompt for the agent (unified prompt, uses web_search_status placeholder for dynamic behavior)
	SystemPrompt string `yaml:"system_prompt" json:"system_prompt" extensions:"x-agent,x-agent-detail,x-agent-max-runes=8000"`
	// SystemPromptID references a template ID in prompt_templates/ YAML files.
	// If set and SystemPrompt is empty, the template content is resolved at request time for saved agents.
	SystemPromptID string `yaml:"system_prompt_id" json:"system_prompt_id,omitempty"`
	// Context template for normal mode (how to format retrieved chunks)
	ContextTemplate string `yaml:"context_template" json:"context_template"`
	// ContextTemplateID references a template ID in prompt_templates/ YAML files.
	// If set and ContextTemplate is empty, the template content is resolved at request time for saved agents.
	ContextTemplateID string `yaml:"context_template_id" json:"context_template_id,omitempty"`

	// ===== Model Settings =====
	// Model ID to use for conversations
	ModelID string `yaml:"model_id" json:"model_id" extensions:"x-agent"`
	// ReRank model ID for retrieval
	RerankModelID string `yaml:"rerank_model_id" json:"rerank_model_id" extensions:"x-agent"`
	// Temperature for LLM (0-1)
	Temperature float64 `yaml:"temperature" json:"temperature"`
	// Maximum completion tokens. Quick-answer uses this for the RAG answer.
	// Smart-reasoning ReAct rounds send this value as-is (zero becomes
	// DefaultMaxCompletionTokens at call time: 24576 for smart reasoning).
	MaxCompletionTokens int `yaml:"max_completion_tokens" json:"max_completion_tokens"`
	// MaxToolOutputChars caps one tool result of the agent, in characters.
	// Zero derives it from the model's context window
	// (tools.MaxToolOutputForRun): 24000 up to a 200,000-token window, more above.
	MaxToolOutputChars int `yaml:"max_tool_output_chars" json:"max_tool_output_chars,omitempty"`
	// Whether to enable thinking mode (for models that support extended thinking)
	Thinking *bool `yaml:"thinking" json:"thinking"`
	// ReasoningEffort selects the thinking intensity (off | auto | minimal |
	// low | medium | high | xhigh | max). Empty keeps the boolean Thinking
	// semantics: true means "auto". See internal/models/api.ReasoningEffort.
	ReasoningEffort string `yaml:"reasoning_effort,omitempty" json:"reasoning_effort,omitempty"`
	// Whether final answers include knowledge/web source citations. Nil defaults to true
	// so agents saved before this option was introduced keep their existing behavior.
	CitationEnabled *bool `yaml:"citation_enabled" json:"citation_enabled"`

	// ===== Agent Mode Settings =====
	// Maximum iterations for the ReAct loop. Zero is unset (filled with a
	// default). A negative value is unlimited: the loop runs until the model
	// stops, the user cancels, or another guard fires.
	MaxIterations int `yaml:"max_iterations" json:"max_iterations"`
	// Timeout for a single LLM call in seconds (0 = use global default)
	LLMCallTimeout int `yaml:"llm_call_timeout" json:"llm_call_timeout,omitempty"`
	// Allowed tools (only for agent type)
	AllowedTools []string `yaml:"allowed_tools" json:"allowed_tools" extensions:"x-agent,x-agent-detail"`
	// MCP service selection mode: "all" = all enabled MCP services, "selected" = specific services, "none" = no MCP
	MCPSelectionMode string `yaml:"mcp_selection_mode" json:"mcp_selection_mode" extensions:"x-agent,x-agent-detail"`
	// Selected MCP service IDs (only used when MCPSelectionMode is "selected")
	MCPServices []string `yaml:"mcp_services" json:"mcp_services" extensions:"x-agent=mcp_service_ids,x-agent-detail"`
	// MCPAuthWaitTimeout is how many seconds to wait for in-conversation OAuth
	// authorization before skipping. <=0 uses the gate's configured timeout.
	MCPAuthWaitTimeout int `yaml:"mcp_auth_wait_timeout,omitempty" json:"mcp_auth_wait_timeout,omitempty"`
	// AccessLevel is the highest access level a run of this agent gets: how
	// far it may change data (MCP tools, Wiki writes) without asking. Empty
	// means auto_write. The WeKnora assistant uses the workspace's assistant
	// ceiling instead.
	AccessLevel AssistantAccessLevel `yaml:"access_level,omitempty" json:"access_level,omitempty"`

	// ===== Skills Settings (only for smart-reasoning mode) =====
	// Skills selection mode: "all" = all installed skills, "selected" = specific skills, "none" = no skills
	SkillsSelectionMode string `yaml:"skills_selection_mode" json:"skills_selection_mode" extensions:"x-agent,x-agent-detail"`
	// Selected skill names (only used when SkillsSelectionMode is "selected")
	SelectedSkills []string `yaml:"selected_skills" json:"selected_skills" extensions:"x-agent,x-agent-detail"`

	// ===== Sandbox Settings =====
	// SandboxConfigID selects which workspace sandbox config this agent's
	// skill scripts run on. Empty means sandbox execution is disabled.
	//
	// This references the LOGICAL config, never a specific revision: keeping
	// the indirection here is what would let credential rotation happen
	// without re-pointing every agent (see the spec's §4.8).
	SandboxConfigID string `yaml:"sandbox_config_id" json:"sandbox_config_id,omitempty" extensions:"x-agent,x-agent-detail"`

	// ===== Knowledge Base Settings =====
	// Knowledge base selection mode: "all" = all KBs, "selected" = specific KBs, "none" = no KB
	KBSelectionMode string `yaml:"kb_selection_mode" json:"kb_selection_mode" extensions:"x-agent"`
	// Associated knowledge base IDs (only used when KBSelectionMode is "selected")
	KnowledgeBases []string `yaml:"knowledge_bases" json:"knowledge_bases" extensions:"x-agent=knowledge_base_ids"`
	// Whether to retrieve knowledge base only when explicitly mentioned with @ (default: false)
	// When true, knowledge base retrieval only happens if user explicitly mentions KB/files with @
	// When false, knowledge base retrieval happens according to KBSelectionMode
	RetrieveKBOnlyWhenMentioned bool `yaml:"retrieve_kb_only_when_mentioned" json:"retrieve_kb_only_when_mentioned"`

	// Whether to retain retrieval history across turns
	RetainRetrievalHistory bool `yaml:"retain_retrieval_history" json:"retain_retrieval_history"`

	// ===== Image Upload / Multimodal Settings =====
	// Whether image upload is enabled for this agent (default: false)
	ImageUploadEnabled bool `yaml:"image_upload_enabled" json:"image_upload_enabled"`
	// VLM model ID for image analysis (optional, falls back to workspace-level VLM)
	VLMModelID string `yaml:"vlm_model_id" json:"vlm_model_id"`
	// Whether audio upload (ASR transcription) is enabled for this agent (default: false)
	AudioUploadEnabled bool `yaml:"audio_upload_enabled" json:"audio_upload_enabled"`
	// ASR model ID for audio transcription (optional)
	ASRModelID string `yaml:"asr_model_id" json:"asr_model_id"`
	// Storage provider for image uploads: "local", "minio", "cos", "tos", "s3", "oss", "ks3".
	// Empty means use the global/workspace default provider.
	ImageStorageProvider string `yaml:"image_storage_provider" json:"image_storage_provider"`

	// ===== File Type Restriction Settings =====
	// Supported file types for this agent (e.g., ["csv", "xlsx", "xls"])
	// Empty means all file types are supported
	// When set, only files with matching extensions can be used with this agent
	SupportedFileTypes []string `yaml:"supported_file_types" json:"supported_file_types"`

	// ===== Chat Attachment Parsing Settings =====
	// ChatParserEngineRules selects parser engines for session-scoped chat
	// attachments by file type. Takes precedence over the tenant-level
	// ParserEngineConfig.ChatParserEngineRules; an explicit per-request
	// parser_engine still overrides both.
	ChatParserEngineRules []ParserEngineRule `yaml:"chat_parser_engine_rules" json:"chat_parser_engine_rules,omitempty"`
	// AttachmentImageUnderstanding enables VLM OCR fallback for image-only /
	// scanned documents (PDF/PPT whose pages are images). Disabled by default
	// because it materially increases parse latency; only triggers when the
	// extracted text is below a threshold and a VLM model is configured.
	AttachmentImageUnderstanding bool `yaml:"attachment_image_understanding" json:"attachment_image_understanding"`
	// AttachmentOCRMaxPages caps how many pages of a scanned / image-only
	// document this agent sends to the VLM for OCR. 0 falls back to the global
	// default (WEKNORA_CHAT_ATTACHMENT_OCR_MAX_PAGES). More pages means higher
	// coverage but slower parsing and more VLM cost.
	AttachmentOCRMaxPages int `yaml:"attachment_ocr_max_pages" json:"attachment_ocr_max_pages,omitempty"`
	// AttachmentParseWaitTimeoutSec bounds, in seconds, how long a chat turn
	// waits for this agent's still-parsing attachments before proceeding with
	// only the finished ones. 0 falls back to the global default
	// (WEKNORA_CHAT_ATTACHMENT_WAIT_TIMEOUT_SEC).
	AttachmentParseWaitTimeoutSec int `yaml:"attachment_parse_wait_timeout_sec" json:"attachment_parse_wait_timeout_sec,omitempty"`

	// ===== Data Analysis Settings =====
	// Whether to run the in-pipeline structured data-analysis stage when
	// the retrieved chunks include CSV/Excel files. This issues an extra LLM
	// call to plan a table query and is disabled by default because most
	// quick-answer / RAG-style agents do not want the added latency.
	DataAnalysisEnabled bool `yaml:"data_analysis_enabled" json:"data_analysis_enabled"`

	// ===== FAQ Strategy Settings =====
	// Whether FAQ priority strategy is enabled (FAQ answers prioritized over document chunks)
	FAQPriorityEnabled bool `yaml:"faq_priority_enabled" json:"faq_priority_enabled"`
	// FAQ direct answer threshold - if similarity > this value, use FAQ answer directly
	FAQDirectAnswerThreshold float64 `yaml:"faq_direct_answer_threshold" json:"faq_direct_answer_threshold"`
	// FAQ score boost multiplier - FAQ results score multiplied by this factor
	FAQScoreBoost float64 `yaml:"faq_score_boost" json:"faq_score_boost"`

	// ===== Web Search Settings =====
	// Whether web search is enabled
	WebSearchEnabled bool `yaml:"web_search_enabled" json:"web_search_enabled" extensions:"x-agent,x-agent-detail"`
	// Maximum web search results
	WebSearchMaxResults int `yaml:"web_search_max_results" json:"web_search_max_results"`
	// WebSearchProviderID references a specific WebSearchProviderEntity.
	// If empty, the workspace's default provider (is_default=true) is used.
	WebSearchProviderID string `yaml:"web_search_provider_id" json:"web_search_provider_id,omitempty" extensions:"x-agent,x-agent-detail,x-agent-response"`
	// Whether to auto-fetch full page content for reranked web search results
	WebFetchEnabled bool `yaml:"web_fetch_enabled" json:"web_fetch_enabled"`
	// Max number of pages to fetch after rerank (default: 3)
	WebFetchTopN int `yaml:"web_fetch_top_n" json:"web_fetch_top_n,omitempty"`

	// ===== Multi-turn Conversation Settings =====
	// Whether multi-turn conversation is enabled
	MultiTurnEnabled bool `yaml:"multi_turn_enabled" json:"multi_turn_enabled" extensions:"x-agent,x-agent-detail"`
	// Number of history turns to keep in context. Quick-answer only; smart-reasoning sizes history by context window
	HistoryTurns int `yaml:"history_turns" json:"history_turns"`
	// Whether this agent may read the user's long-term memory. Nil inherits
	// the workspace setting; false opts a single agent out of memory even when
	// the workspace has it on. There is no "on" that overrides the workspace.
	MemoryEnabled *bool `yaml:"memory_enabled" json:"memory_enabled,omitempty"`

	// ===== Retrieval Strategy Settings (for both modes) =====
	// Embedding/Vector retrieval top K
	EmbeddingTopK int `yaml:"embedding_top_k" json:"embedding_top_k"`
	// Keyword retrieval threshold
	KeywordThreshold float64 `yaml:"keyword_threshold" json:"keyword_threshold"`
	// Vector retrieval threshold
	VectorThreshold float64 `yaml:"vector_threshold" json:"vector_threshold"`
	// Rerank top K
	RerankTopK int `yaml:"rerank_top_k" json:"rerank_top_k"`
	// Rerank threshold
	RerankThreshold float64 `yaml:"rerank_threshold" json:"rerank_threshold"`

	// ===== Advanced Settings (mainly for normal mode) =====
	// Whether to enable query expansion
	EnableQueryExpansion bool `yaml:"enable_query_expansion" json:"enable_query_expansion"`
	// Whether to enable query rewrite for multi-turn conversations
	EnableRewrite bool `yaml:"enable_rewrite" json:"enable_rewrite"`
	// Rewrite prompt system message
	RewritePromptSystem string `yaml:"rewrite_prompt_system" json:"rewrite_prompt_system"`
	// Rewrite prompt user message template
	RewritePromptUser string `yaml:"rewrite_prompt_user" json:"rewrite_prompt_user"`
	// Dedicated chat model ID for the query-understanding (rewrite + intent) step.
	// When empty, the main conversation ModelID is used as a fallback.
	QueryUnderstandModelID string `yaml:"query_understand_model_id" json:"query_understand_model_id,omitempty"`
	// Fallback strategy: "fixed" for fixed response, "model" for model generation
	FallbackStrategy string `yaml:"fallback_strategy" json:"fallback_strategy"`
	// Fixed fallback response (when FallbackStrategy is "fixed")
	FallbackResponse string `yaml:"fallback_response" json:"fallback_response"`
	// Fallback prompt (when FallbackStrategy is "model")
	FallbackPrompt string `yaml:"fallback_prompt" json:"fallback_prompt"`
	// IntentPrompts holds per-intent system prompt overrides for non-retrieval
	// intents (greeting, chitchat, etc.). Empty values fall back to templates
	// under config/prompt_templates/intent_prompts.yaml.
	IntentPrompts map[string]string `yaml:"intent_prompts" json:"intent_prompts,omitempty"`

	// ===== Conversation Question Suggestions =====
	// QuestionSuggestions owns both the static/knowledge-backed prompts shown
	// before the first user turn and the contextual follow-up questions shown
	// after a completed assistant answer.
	QuestionSuggestions *QuestionSuggestionConfig `yaml:"question_suggestions,omitempty" json:"question_suggestions,omitempty"`
}

const (
	SuggestionModeCurated   = "curated"
	SuggestionModeKnowledge = "knowledge"
	SuggestionModeGenerated = "generated"
	SuggestionModeHybrid    = "hybrid"

	SuggestionCategoryClarify = "clarify"
	SuggestionCategoryDeepen  = "deepen"
	SuggestionCategoryAction  = "action"
)

// QuestionSuggestionConfig is the agent-owned configuration for question
// suggestions. Channel settings may suppress rendering, but never override
// this content/generation policy.
type QuestionSuggestionConfig struct {
	Starters  StarterSuggestionConfig  `yaml:"starters" json:"starters"`
	FollowUps FollowUpSuggestionConfig `yaml:"follow_ups" json:"follow_ups"`
}

// StarterSuggestionConfig controls prompts shown before the first user turn.
type StarterSuggestionConfig struct {
	Enabled bool     `yaml:"enabled" json:"enabled"`
	Mode    string   `yaml:"mode" json:"mode"`
	Items   []string `yaml:"items" json:"items"`
	Count   int      `yaml:"count" json:"count"`
}

// FollowUpSuggestionConfig controls contextual questions generated after a
// completed assistant answer.
type FollowUpSuggestionConfig struct {
	Enabled                        bool     `yaml:"enabled" json:"enabled"`
	Mode                           string   `yaml:"mode" json:"mode"`
	Count                          int      `yaml:"count" json:"count"`
	ModelID                        string   `yaml:"model_id,omitempty" json:"model_id,omitempty"`
	AdditionalInstruction          string   `yaml:"additional_instruction,omitempty" json:"additional_instruction,omitempty"`
	Categories                     []string `yaml:"categories,omitempty" json:"categories,omitempty"`
	MaxContextTurns                int      `yaml:"max_context_turns" json:"max_context_turns"`
	SuppressOnFallback             bool     `yaml:"suppress_on_fallback" json:"suppress_on_fallback"`
	SuppressWhenAnswerAsksQuestion bool     `yaml:"suppress_when_answer_asks_question" json:"suppress_when_answer_asks_question"`
	KnowledgeFallback              bool     `yaml:"knowledge_fallback" json:"knowledge_fallback"`
	AllowRegenerate                bool     `yaml:"allow_regenerate" json:"allow_regenerate"`
}

// EnsureDefaults normalizes suggestion configuration without overriding
// explicit enable/disable choices.
func (c *QuestionSuggestionConfig) EnsureDefaults() {
	if c.Starters.Mode == "" {
		c.Starters.Mode = SuggestionModeHybrid
	}
	if c.Starters.Count <= 0 {
		c.Starters.Count = 6
	}
	if c.Starters.Items == nil {
		c.Starters.Items = []string{}
	}
	if c.FollowUps.Mode == "" {
		c.FollowUps.Mode = SuggestionModeHybrid
	}
	if c.FollowUps.Count <= 0 {
		c.FollowUps.Count = 3
	}
	if c.FollowUps.MaxContextTurns <= 0 {
		c.FollowUps.MaxContextTurns = 2
	}
	if len(c.FollowUps.Categories) == 0 {
		c.FollowUps.Categories = []string{
			SuggestionCategoryClarify,
			SuggestionCategoryDeepen,
			SuggestionCategoryAction,
		}
	}
}

// Validate rejects invalid agent-authored suggestion settings before they are
// persisted or used to incur a model call.
func (c *QuestionSuggestionConfig) Validate() error {
	if c == nil {
		return nil
	}
	if c.Starters.Count < 1 || c.Starters.Count > 8 {
		return fmt.Errorf("starter suggestion count must be between 1 and 8")
	}
	if c.FollowUps.Count < 1 || c.FollowUps.Count > 5 {
		return fmt.Errorf("follow-up suggestion count must be between 1 and 5")
	}
	if c.FollowUps.MaxContextTurns < 1 || c.FollowUps.MaxContextTurns > 5 {
		return fmt.Errorf("follow-up max_context_turns must be between 1 and 5")
	}
	if !oneOf(c.Starters.Mode, SuggestionModeCurated, SuggestionModeKnowledge, SuggestionModeHybrid) {
		return fmt.Errorf("invalid starter suggestion mode %q", c.Starters.Mode)
	}
	if !oneOf(c.FollowUps.Mode, SuggestionModeGenerated, SuggestionModeKnowledge, SuggestionModeHybrid) {
		return fmt.Errorf("invalid follow-up suggestion mode %q", c.FollowUps.Mode)
	}
	for i, item := range c.Starters.Items {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" {
			return fmt.Errorf("starter suggestion %d cannot be empty", i+1)
		}
		if len([]rune(trimmed)) > 200 {
			return fmt.Errorf("starter suggestion %d exceeds 200 characters", i+1)
		}
	}
	if len([]rune(strings.TrimSpace(c.FollowUps.AdditionalInstruction))) > 2000 {
		return fmt.Errorf("follow-up additional_instruction exceeds 2000 characters")
	}
	for _, category := range c.FollowUps.Categories {
		if !oneOf(category, SuggestionCategoryClarify, SuggestionCategoryDeepen, SuggestionCategoryAction) {
			return fmt.Errorf("invalid follow-up suggestion category %q", category)
		}
	}
	return nil
}

func oneOf(value string, allowed ...string) bool {
	for _, candidate := range allowed {
		if value == candidate {
			return true
		}
	}
	return false
}

// ResolveChatParserEngine returns the agent-configured parser engine for a
// chat attachment file type, or the type-level default when no rule matches.
// Mirrors ParserEngineConfig.ResolveChatParserEngine.
func (c *CustomAgentConfig) ResolveChatParserEngine(fileType string) string {
	if c != nil {
		normalized := normalizeParserFileType(fileType)
		for _, rule := range c.ChatParserEngineRules {
			for _, candidate := range rule.FileTypes {
				if normalizeParserFileType(candidate) == normalized {
					return strings.TrimSpace(rule.Engine)
				}
			}
		}
	}
	return DefaultParserEngine(fileType)
}

// ValidateKBSelectionMode allows omission for clients using the legacy KB list.
func (c *CustomAgentConfig) ValidateKBSelectionMode() error {
	switch c.KBSelectionMode {
	case "", "all", "selected", "none":
		return nil
	default:
		return fmt.Errorf("kb_selection_mode must be all, selected, or none")
	}
}

// Value implements driver.Valuer interface for CustomAgentConfig
func (c CustomAgentConfig) Value() (driver.Value, error) {
	return json.Marshal(c)
}

// Scan implements sql.Scanner interface for CustomAgentConfig
func (c *CustomAgentConfig) Scan(value interface{}) error {
	if value == nil {
		return nil
	}
	var b []byte
	switch v := value.(type) {
	case []byte:
		b = v
	case string:
		b = []byte(v)
	default:
		return nil
	}
	return json.Unmarshal(b, c)
}

// TableName returns the table name for CustomAgent
func (CustomAgent) TableName() string {
	return "custom_agents"
}

// reasoningEffortEnablesThinking mirrors api.ParseReasoningEffort followed by
// api.ReasoningEffort.Enabled(), for the strings this package can see.
// internal/types cannot import internal/models/api (api imports types), so the
// whole vocabulary — api.AllReasoningEfforts plus the aliases
// api.ParseReasoningEffort accepts — is restated here. Keep the two in sync:
// the cases below are exactly that function's, in the same order, and like it
// they neither trim nor lowercase, so a spelling it rejects is rejected here
// too.
//
// known is false for anything outside that vocabulary. Reporting it separately
// is what keeps a typo from meaning "thinking on": the runtime drops such a
// level (api.SanitizeReasoningEffort) and falls back to the Thinking boolean,
// so deriving true from it here would enable thinking at the provider default
// for a value the write path answers with a 400.
func reasoningEffortEnablesThinking(level string) (enabled, known bool) {
	switch level {
	case "off":
		return false, true
	case "auto", "minimal", "low", "medium", "high", "xhigh", "max":
		return true, true
	// Aliases the legacy boolean UI and provider docs use.
	case "none", "false", "disabled":
		return false, true
	case "true", "enabled", "default", "on":
		return true, true
	}
	return false, false
}

// EnsureCreationDefaults applies new-agent preferences without changing the
// iteration fallback used when reading existing configurations.
func (a *CustomAgent) EnsureCreationDefaults() {
	if a.Config.AgentMode == "" {
		a.Config.AgentMode = AgentModeSmartReasoning
	}
	if a.Config.AgentMode == AgentModeSmartReasoning && a.Config.MaxIterations == 0 {
		a.Config.MaxIterations = UnlimitedMaxIterations
	}
	a.EnsureDefaults()
}

// EnsureDefaults sets default values for the agent.
func (a *CustomAgent) EnsureDefaults() {
	if a == nil {
		return
	}
	if a.Config.QuestionSuggestions == nil {
		a.Config.QuestionSuggestions = &QuestionSuggestionConfig{
			Starters: StarterSuggestionConfig{
				Enabled: true,
				Mode:    SuggestionModeHybrid,
				Items:   []string{},
				Count:   6,
			},
			FollowUps: FollowUpSuggestionConfig{
				Enabled:                        false,
				Mode:                           SuggestionModeHybrid,
				Count:                          3,
				MaxContextTurns:                2,
				SuppressOnFallback:             true,
				SuppressWhenAnswerAsksQuestion: true,
				KnowledgeFallback:              true,
				Categories: []string{
					SuggestionCategoryClarify,
					SuggestionCategoryDeepen,
					SuggestionCategoryAction,
				},
			},
		}
	} else {
		a.Config.QuestionSuggestions.EnsureDefaults()
	}
	if a.Config.Temperature < 0 {
		a.Config.Temperature = 0.7
	}
	if a.Config.MaxIterations == 0 {
		a.Config.MaxIterations = 10
	}
	if a.Config.MaxIterations < 0 {
		a.Config.MaxIterations = UnlimitedMaxIterations
	}
	if a.Config.WebSearchMaxResults == 0 {
		a.Config.WebSearchMaxResults = 5
	}
	if a.Config.HistoryTurns == 0 {
		a.Config.HistoryTurns = 5
	}
	// Retrieval strategy defaults
	if a.Config.EmbeddingTopK == 0 {
		a.Config.EmbeddingTopK = 10
	}
	if a.Config.KeywordThreshold == 0 {
		a.Config.KeywordThreshold = 0.3
	}
	if a.Config.VectorThreshold == 0 {
		a.Config.VectorThreshold = 0.5
	}
	if a.Config.RerankTopK == 0 {
		a.Config.RerankTopK = 5
	}
	// Advanced settings defaults
	if a.Config.FallbackStrategy == "" {
		a.Config.FallbackStrategy = "model"
	}
	// MaxCompletionTokens 0 means "use DefaultMaxCompletionTokens at call
	// time". Do not materialize a number here — that would make the editor
	// treat a chosen default as a custom cap.
	// Agent mode should always enable multi-turn conversation
	if a.Config.AgentMode == AgentModeSmartReasoning {
		a.Config.MultiTurnEnabled = true
	}
	// Keep the legacy boolean consistent with the graded level. ReasoningEffort
	// wins wherever both are read (api.Options.Reasoning), but everything that
	// still reads only Thinking — the agent editor, the pipeline logs, the
	// "thinking is off" warning in applyAgentOverridesToChatManage — would
	// otherwise report an agent configured for `high` as thinking-off.
	//
	// A level outside that vocabulary is left alone rather than read as "on":
	// it is dropped at call time, so the boolean derived here would be the
	// only thing left deciding, and a typo would silently buy thinking at the
	// provider default.
	if a.Config.ReasoningEffort != "" {
		if enabled, known := reasoningEffortEnablesThinking(a.Config.ReasoningEffort); known {
			a.Config.Thinking = &enabled
		}
	}
	// Pin thinking to an explicit false when unset so provider-specific wire
	// formats (e.g. thinking_control=thinking_type) always receive a value.
	if a.Config.Thinking == nil {
		disabled := false
		a.Config.Thinking = &disabled
	}
	// Keep citations enabled for existing agents whose persisted config predates
	// this field. An explicit false is always preserved.
	if a.Config.CitationEnabled == nil {
		enabled := true
		a.Config.CitationEnabled = &enabled
	}
}

// IsAgentMode returns true if this agent uses ReAct agent mode
func (a *CustomAgent) IsAgentMode() bool {
	return a.Config.AgentMode == AgentModeSmartReasoning
}

// SuggestedQuestion 推荐问题
type SuggestedQuestion struct {
	// 问题文本
	Question string `json:"question"`
	// 来源类型: "agent_config", "faq", "document", "wiki"
	Source string `json:"source"`
	// 来源知识库ID（仅 faq/document/wiki 来源时有值）
	KnowledgeBaseID string `json:"knowledge_base_id,omitempty"`
	// 来源文档ID（仅 faq/document 来源时有值）
	KnowledgeID string `json:"knowledge_id,omitempty"`
}

// BuiltinAgentRegistry provides a registry of all built-in agents.
// It is initialised empty and populated by LoadBuiltinAgentsConfig from
// config/builtin_agents.yaml at startup via rebuildRegistryFromConfig.
var BuiltinAgentRegistry = map[string]func(uint64) *CustomAgent{}

// builtinAgentIDsOrdered defines the fixed display order of built-in agents
// that are exposed in the user-facing agent list (ListAgents).
//
// NOTE: BuiltinWikiFixerID, BuiltinSkillInstallerID and
// BuiltinWeKnoraAssistantID are intentionally excluded here. They are internal
// agents opened from a specific surface — the wiki fixer from the Wiki editor,
// the skill installer from the sandbox-config skill upload flow, the assistant
// from its global drawer — and should not clutter the tenant's agent picker. They remain
// fully usable via GetAgentByID because the YAML entries still register them in
// BuiltinAgentRegistry.
var builtinAgentIDsOrdered = []string{
	BuiltinQuickAnswerID,
	BuiltinSmartReasoningID,
	BuiltinWikiResearcherID,
	BuiltinDeepResearcherID,
	BuiltinDataAnalystID,
	BuiltinKnowledgeGraphExpertID,
	BuiltinDocumentAssistantID,
}

// GetBuiltinAgentIDs returns all built-in agent IDs in fixed order
func GetBuiltinAgentIDs() []string {
	return builtinAgentIDsOrdered
}

// IsBuiltinAgentID checks if the given ID is a built-in agent ID
func IsBuiltinAgentID(id string) bool {
	_, exists := BuiltinAgentRegistry[id]
	return exists
}

// GetBuiltinAgent returns a built-in agent by ID, or nil if not found
func GetBuiltinAgent(id string, tenantID uint64) *CustomAgent {
	if factory, exists := BuiltinAgentRegistry[id]; exists {
		return factory(tenantID)
	}
	return nil
}
