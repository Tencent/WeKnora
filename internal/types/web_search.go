package types

import (
	"database/sql/driver"
	"encoding/json"
	"time"
)

// WebSearchConfig represents the web search configuration for a tenant
type WebSearchConfig struct {
	// Deprecated: Use WebSearchProviderEntity.Parameters.APIKey instead.
	Provider string `json:"provider,omitempty"`
	// Deprecated: Use WebSearchProviderEntity.Parameters.APIKey instead.
	APIKey string `json:"api_key,omitempty"`

	MaxResults        int      `json:"max_results"`        // 最大搜索结果数
	IncludeDate       bool     `json:"include_date"`       // 是否包含日期
	CompressionMethod string   `json:"compression_method"` // 压缩方法：none, summary, extract, rag
	Blacklist         []string `json:"blacklist"`          // 黑名单规则列表
	// RAG压缩相关配置
	EmbeddingModelID   string `json:"embedding_model_id,omitempty"`  // 嵌入模型ID（用于RAG压缩）
	EmbeddingDimension int    `json:"embedding_dimension,omitempty"` // 嵌入维度（用于RAG压缩）
	RerankModelID      string `json:"rerank_model_id,omitempty"`     // 重排模型ID（用于RAG压缩）
	DocumentFragments  int    `json:"document_fragments,omitempty"`  // 文档片段数量（用于RAG压缩）
	ProxyURL           string `json:"proxy_url,omitempty"`           // Optional per-request proxy override; normally empty — use WebSearchProviderEntity.Parameters.proxy_url. Merged at call time when set.
}

const (
	DefaultWebSearchMaxResults        = 10
	DefaultWebSearchCompressionMethod = "none"
)

// DefaultWebSearchConfig returns the shared default tenant-level web search configuration.
func DefaultWebSearchConfig() *WebSearchConfig {
	return &WebSearchConfig{
		MaxResults:        DefaultWebSearchMaxResults,
		IncludeDate:       false,
		CompressionMethod: DefaultWebSearchCompressionMethod,
		Blacklist:         []string{},
	}
}

// EffectiveWebSearchConfig normalizes a possibly empty config to the effective runtime config.
func EffectiveWebSearchConfig(cfg *WebSearchConfig) *WebSearchConfig {
	if cfg == nil {
		return DefaultWebSearchConfig()
	}

	normalized := *cfg
	if normalized.MaxResults <= 0 {
		normalized.MaxResults = DefaultWebSearchMaxResults
	}
	if normalized.CompressionMethod == "" {
		normalized.CompressionMethod = DefaultWebSearchCompressionMethod
	}
	if normalized.Blacklist == nil {
		normalized.Blacklist = []string{}
	}

	return &normalized
}

// Value implements driver.Valuer interface for WebSearchConfig
func (c WebSearchConfig) Value() (driver.Value, error) {
	return json.Marshal(c)
}

// Scan implements sql.Scanner interface for WebSearchConfig
func (c *WebSearchConfig) Scan(value interface{}) error {
	if value == nil {
		return nil
	}
	b, ok := value.([]byte)
	if !ok {
		return nil
	}
	return json.Unmarshal(b, c)
}

// WebSearchRequest is one search call. Tenant policy such as the blacklist is applied by the
// resolved client, not carried here.
type WebSearchRequest struct {
	Query       string
	MaxResults  int
	IncludeDate bool
	// Objective is an optional statement of what the agent is trying to
	// achieve, used by providers that rerank on it. It must be empty unless
	// the provider's capabilities include Objective.
	Objective string
	// Filters must be empty unless the provider's capabilities include Filters.
	Filters WebSearchFilters
}

// WebSearchCapabilities is what a provider type declares when it is registered.
type WebSearchCapabilities struct {
	// Filters means the provider accepts WebSearchRequest.Filters (country and freshness).
	Filters bool
	// Objective means the provider accepts WebSearchRequest.Objective.
	Objective bool
}

// WebSearchClients names the readers registered for a provider type.
type WebSearchClients struct {
	// Search is the provider type whose API runs searches.
	Search string `json:"search"`
	// Fetch is the provider type whose API reads pages, or "local" for WeKnora's own reader.
	Fetch string `json:"fetch"`
}

// WebPage is one page read by a fetcher.
type WebPage struct {
	Title   string
	Content string
	// Source names the reader that produced the page: a provider type or "local".
	Source string
}

// WebSearchCompressionState is the temporary knowledge base reused across one session's
// RAG compression calls.
type WebSearchCompressionState struct {
	TempKBID     string
	SeenURLs     map[string]bool
	KnowledgeIDs []string
}

// WebSearchResult represents a single web search result
type WebSearchResult struct {
	Title   string `json:"title"`   // 搜索结果标题
	URL     string `json:"url"`     // 结果URL
	Snippet string `json:"snippet"` // 摘要片段
	Content string `json:"content"` // 完整内容（可选，需要额外抓取）
	Source  string `json:"source"`  // 来源（如：duckduckgo等）
	// Provider-reported age, without inventing an exact publication date.
	Age string `json:"age,omitempty"`

	PublishedAt *time.Time `json:"published_at,omitempty"` // 发布时间（如果有）
}

// WebSearchProviderInfo represents information about a web search provider
type WebSearchProviderInfo struct {
	ID             string `json:"id"`                // 提供商ID
	Name           string `json:"name"`              // 提供商名称
	Free           bool   `json:"free"`              // 是否免费
	RequiresAPIKey bool   `json:"requires_api_key"`  // 是否需要API密钥
	Description    string `json:"description"`       // 描述
	APIURL         string `json:"api_url,omitempty"` // API地址（可选）
}
