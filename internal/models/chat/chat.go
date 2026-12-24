// Package chat exposes the Chat interface used by the application layer and
// builds the right protocol client for a configured model. Every vendor fact
// comes from internal/models/catalog; every wire protocol lives under
// internal/models/api. This package only glues the two together and wraps
// the client with debug / tracing / concurrency decorators.
package chat

import (
	"context"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/api/anthropicmessages"
	"github.com/Tencent/WeKnora/internal/models/api/googlegenai"
	"github.com/Tencent/WeKnora/internal/models/api/openaicompletions"
	"github.com/Tencent/WeKnora/internal/models/api/openairesponses"
	modelruntime "github.com/Tencent/WeKnora/internal/models/runtime"
	"github.com/Tencent/WeKnora/internal/models/utils/ollama"
	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
)

// Message and the other aliases below re-export the request model defined
// in internal/models/api so historical chat.* names keep working.
//
//nolint:revive // ChatOptions is the historical name every caller uses.
type (
	Message            = api.Message
	MessageContentPart = api.MessageContentPart
	ImageURL           = api.ImageURL
	MessageKind        = api.MessageKind
	ToolCall           = api.ToolCall
	FunctionCall       = api.FunctionCall
	Tool               = api.Tool
	FunctionDef        = api.FunctionDef
	ChatOptions        = api.Options
	CacheRetention     = api.CacheRetention
	ReasoningEffort    = api.ReasoningEffort
)

// Re-exported constants of the request model.
const (
	MessageKindCompactionSummary = api.MessageKindCompactionSummary
	CacheRetentionNone           = api.CacheRetentionNone
	CacheRetentionShort          = api.CacheRetentionShort
	CacheRetentionLong           = api.CacheRetentionLong
)

// SanitizeReasoningEffort is re-exported for the callers that build
// ChatOptions from stored strings (agent config, session SummaryConfig).
var SanitizeReasoningEffort = api.SanitizeReasoningEffort

// Prompt-cache helpers re-exported for the application layer.
var (
	FingerprintPromptPrefix = api.FingerprintPromptPrefix
	PromptPrefixFingerprint = api.PromptPrefixFingerprint
	BuildPromptCacheKey     = api.BuildPromptCacheKey
)

// Chat 定义了聊天接口
type Chat interface {
	// Chat 进行非流式聊天
	Chat(ctx context.Context, messages []Message, opts *ChatOptions) (*types.ChatResponse, error)

	// ChatStream 进行流式聊天
	ChatStream(ctx context.Context, messages []Message, opts *ChatOptions) (<-chan types.StreamResponse, error)

	// GetModelName 获取模型名称
	GetModelName() string

	// GetModelID 获取模型ID
	GetModelID() string
}

// OutputLimit resolves protocol-specific output caps through the same
// client used for dispatch. Zero means the provider chooses its default.
func OutputLimit(c Chat, opts *ChatOptions) int {
	for {
		switch v := c.(type) {
		case *concurrencyChat:
			c = v.inner
		case *langfuseChat:
			c = v.inner
		case *debugChat:
			c = v.inner
		case interface{ OutputLimit(*ChatOptions) int }:
			return v.OutputLimit(opts)
		default:
			return opts.CompletionBudget()
		}
	}
}

// ChatConfig is the operator-facing configuration of one chat model.
type ChatConfig struct {
	Source    types.ModelSource
	ModelType types.ModelType
	BaseURL   string
	ModelName string
	APIKey    string
	ModelID   string
	Provider  string
	// MaxConcurrency caps concurrent background calls to this model; 0 falls
	// back to the process-wide default (see limiter.GateN).
	MaxConcurrency int
	ExtraConfig    map[string]string
	// CustomHeaders 允许在调用远程 API 时附加自定义 HTTP 请求头（类似 OpenAI Python SDK 的 extra_headers）。
	CustomHeaders map[string]string
	AppID         string
	AppSecret     string // 加密值，由工厂函数调用方传入，在使用前已解密
	// Spec carries per-row catalog overrides (protocol, compat, levels).
	Spec *types.ModelSpecOverride
}

// ConfigFromModel 根据 types.Model 构造 ChatConfig。
// 保证生产路径（service 层根据 DB 中的模型配置拉起实例）和测试路径
// （handler 层根据前端表单临时拉起实例）走完全相同的字段映射。
// appID / appSecret 是已经解密/解析好的 WeKnoraCloud 凭证，调用方负责传入。
func ConfigFromModel(m *types.Model, appID, appSecret string) *ChatConfig {
	if m == nil {
		return nil
	}
	return &ChatConfig{
		ModelID:        m.ID,
		ModelType:      m.Type,
		APIKey:         m.Parameters.APIKey,
		BaseURL:        m.Parameters.BaseURL,
		ModelName:      m.Name,
		Source:         m.Source,
		Provider:       m.Parameters.Provider,
		MaxConcurrency: m.Parameters.MaxConcurrency,
		ExtraConfig:    m.Parameters.ExtraConfig,
		CustomHeaders:  m.Parameters.CustomHeaders,
		AppID:          appID,
		AppSecret:      appSecret,
		Spec:           m.Parameters.Spec,
	}
}

// NewChat 创建聊天实例
func NewChat(config *ChatConfig, ollamaService *ollama.OllamaService) (Chat, error) {
	var c Chat
	var err error
	switch strings.ToLower(string(config.Source)) {
	case string(types.ModelSourceLocal):
		c, err = NewOllamaChat(config, ollamaService)
	case string(types.ModelSourceRemote):
		c, err = NewRemoteChat(config)
	default:
		return nil, fmt.Errorf("unsupported chat model source: %s", config.Source)
	}
	c, err = wrapChatDebug(c, err)
	c, err = wrapChatLangfuse(c, err)
	// Outermost: hold the per-model concurrency slot only around the real
	// provider round-trip, so the wait is excluded from debug/langfuse timing.
	return wrapChatConcurrency(c, config.MaxConcurrency, err)
}

func (c *ChatConfig) modelType() types.ModelType {
	if c != nil && c.ModelType != "" {
		return c.ModelType
	}
	return types.ModelTypeKnowledgeQA
}

// Resolve looks the configuration up in the catalog. It is exposed so the
// handler layer can report the effective protocol and capabilities.
func Resolve(config *ChatConfig) (*modelruntime.Resolved, error) {
	if config == nil {
		return nil, fmt.Errorf("chat config is nil")
	}
	return modelruntime.Resolve(modelruntime.Ref{
		Provider:  config.Provider,
		Model:     config.ModelName,
		BaseURL:   config.BaseURL,
		ModelType: config.modelType(),
		Extra:     config.ExtraConfig,
		Override:  config.Spec,
	})
}

// EffectiveThinkingControl reports how the resolved model encodes thinking
// ("none" when it cannot be asked to think). Kept for the model debug view.
func EffectiveThinkingControl(config *ChatConfig) string {
	resolved, err := Resolve(config)
	if err != nil {
		return "none"
	}
	caps := resolved.Capabilities()
	if len(caps.ThinkingLevels) == 0 {
		return "none"
	}
	return caps.ThinkingFormat
}

// NewRemoteChat builds the protocol client for a remote model.
func NewRemoteChat(config *ChatConfig) (Chat, error) {
	resolved, err := Resolve(config)
	if err != nil {
		return nil, err
	}
	vendor := resolved.Vendor
	if resolved.BaseURL != "" {
		if err := secutils.ValidateURLForSSRF(resolved.BaseURL); err != nil {
			return nil, fmt.Errorf("baseURL SSRF check failed: %w", err)
		}
	}

	endpoint, err := resolved.Endpoint(config.modelType(), modelruntime.Connection{
		ModelID:     config.ModelID,
		Credentials: api.Credentials{APIKey: config.APIKey, AppID: config.AppID, AppSecret: config.AppSecret},
		Headers:     config.CustomHeaders,
		Extra:       config.ExtraConfig,
	})
	if err != nil {
		return nil, err
	}

	switch resolved.API {
	case api.APIOpenAICompletions:
		return openaicompletions.New(openaicompletions.Config{
			Endpoint:       endpoint,
			Settings:       resolved.OpenAICompletions,
			ThinkingLevels: resolved.ThinkingLevels,
			Reasoning:      resolved.Spec.Reasoning,
		}), nil
	case api.APIOpenAIResponses:
		return openairesponses.New(openairesponses.Config{
			Endpoint:       endpoint,
			Settings:       resolved.OpenAIResponses,
			ThinkingLevels: resolved.ThinkingLevels,
			Reasoning:      resolved.Spec.Reasoning,
		}), nil
	case api.APIAnthropicMessages:
		return anthropicmessages.New(anthropicmessages.Config{
			Endpoint:       endpoint,
			Settings:       resolved.AnthropicMessages,
			ThinkingLevels: resolved.ThinkingLevels,
			Reasoning:      resolved.Spec.Reasoning,
		}), nil
	case api.APIGoogleGenerativeAI:
		return googlegenai.New(googlegenai.Config{
			Endpoint:       endpoint,
			Settings:       resolved.GoogleGenerativeAI,
			ThinkingLevels: resolved.ThinkingLevels,
			Reasoning:      resolved.Spec.Reasoning,
		}), nil
	default:
		return nil, fmt.Errorf("unsupported chat api %q for provider %s", resolved.API, vendor.ID)
	}
}
