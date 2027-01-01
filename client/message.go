// Package client provides the implementation for interacting with the WeKnora API
// The Message related interfaces are used to manage messages in a session
// Messages can be created, retrieved, deleted, and queried
package client

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// ToolResult represents the result of a tool execution
type ToolResult struct {
	Success bool                   `json:"success"`          // Whether the tool executed successfully
	Output  string                 `json:"output"`           // Human-readable output
	Data    map[string]interface{} `json:"data,omitempty"`   // Structured data for programmatic use
	Error   string                 `json:"error,omitempty"`  // Error message if execution failed
	Images  []string               `json:"images,omitempty"` // Base64 data URIs from tool (e.g. MCP image content)
}

// ToolCall represents a single tool invocation within an agent step
type ToolCall struct {
	ID         string                 `json:"id"`                   // Function call ID from LLM
	Name       string                 `json:"name"`                 // Tool name
	Args       map[string]interface{} `json:"args"`                 // Tool arguments
	Result     *ToolResult            `json:"result"`               // Execution result
	Reflection string                 `json:"reflection,omitempty"` // Agent's reflection on this tool call result
	Duration   int64                  `json:"duration"`             // Execution time in milliseconds
}

// AgentStep represents one iteration of the ReAct loop
type AgentStep struct {
	Iteration int        `json:"iteration"`  // Iteration number (0-indexed)
	Thought   string     `json:"thought"`    // LLM's reasoning/thinking (Think phase)
	ToolCalls []ToolCall `json:"tool_calls"` // Tools called in this step (Act phase)
	Timestamp time.Time  `json:"timestamp"`  // When this step occurred
}

// Message message information
type Message struct {
	Usage *TokenUsage `json:"usage,omitempty"`

	// RunState refines an incomplete message. "awaiting_input" means the agent
	// is paused on a human prompt. An empty value carries no extra state.
	RunState string `json:"run_state,omitempty"`

	ID                  string          `json:"id"`
	SessionID           string          `json:"session_id"`
	RequestID           string          `json:"request_id"`
	Content             string          `json:"content"`
	Role                string          `json:"role"`
	KnowledgeReferences []*SearchResult `json:"knowledge_references"`
	AgentSteps          []AgentStep     `json:"agent_steps,omitempty"` // Agent execution steps (only for assistant messages)
	IsCompleted         bool            `json:"is_completed"`
	Channel             string          `json:"channel,omitempty"` // Source channel: "web", "api", "im", etc.
	CreatedAt           time.Time       `json:"created_at"`
	UpdatedAt           time.Time       `json:"updated_at"`
}

// MessageListResponse message list response
type MessageListResponse struct {
	Success bool      `json:"success"`
	Data    []Message `json:"data"`
}

// LoadMessages loads session messages, supports pagination and time filtering.
// Pass ResourceURLOptions to request public HTTP(S) file URLs instead of
// resource:// handles.
func (c *Client) LoadMessages(
	ctx context.Context,
	sessionID string,
	limit int,
	beforeTime *time.Time,
	opts ...ResourceURLOptions,
) ([]Message, error) {
	path := fmt.Sprintf("/api/v1/messages/%s/load", sessionID)

	queryParams := url.Values{}
	queryParams.Add("limit", strconv.Itoa(limit))

	if beforeTime != nil {
		queryParams.Add("before_time", beforeTime.Format(time.RFC3339Nano))
	}
	if len(opts) > 0 {
		applyResourceURLQuery(queryParams, &opts[0])
	}

	resp, err := c.doRequest(ctx, http.MethodGet, path, nil, queryParams)
	if err != nil {
		return nil, err
	}

	var response MessageListResponse
	if err := parseResponse(resp, &response); err != nil {
		return nil, err
	}

	return response.Data, nil
}

// GetRecentMessages gets recent messages from a session
func (c *Client) GetRecentMessages(ctx context.Context, sessionID string, limit int) ([]Message, error) {
	return c.LoadMessages(ctx, sessionID, limit, nil)
}

// GetMessagesBefore gets messages before a specified time
func (c *Client) GetMessagesBefore(
	ctx context.Context,
	sessionID string,
	beforeTime time.Time,
	limit int,
) ([]Message, error) {
	return c.LoadMessages(ctx, sessionID, limit, &beforeTime)
}

// MessageSearchMode is the search strategy for SearchMessages. It mirrors the
// server enum in internal/types/message.go.
type MessageSearchMode string

const (
	// MessageSearchModeKeyword searches by keyword only.
	MessageSearchModeKeyword MessageSearchMode = "keyword"
	// MessageSearchModeVector searches by vector similarity only.
	MessageSearchModeVector MessageSearchMode = "vector"
	// MessageSearchModeHybrid combines keyword and vector search (server default).
	MessageSearchModeHybrid MessageSearchMode = "hybrid"
)

// AllMessageSearchModes returns every search mode the server recognises, in a
// stable order. Callers (CLI flag validation, docs) should use this instead of
// re-typing the set so they can't drift from the SDK.
func AllMessageSearchModes() []MessageSearchMode {
	return []MessageSearchMode{
		MessageSearchModeKeyword, MessageSearchModeVector, MessageSearchModeHybrid,
	}
}

// SearchMessagesRequest defines the request structure for searching messages.
// Mode is a plain string mirroring the server's request DTO; pass a
// MessageSearchMode constant cast to string, or leave empty for the server
// default (hybrid).
type SearchMessagesRequest struct {
	Query      string   `json:"query"`
	Mode       string   `json:"mode"`
	Limit      int      `json:"limit"`
	SessionIDs []string `json:"session_ids,omitempty"`
}

// MessageSearchGroupItem represents a grouped search result item
type MessageSearchGroupItem struct {
	RequestID     string    `json:"request_id"`
	SessionID     string    `json:"session_id"`
	SessionTitle  string    `json:"session_title"`
	QueryContent  string    `json:"query_content"`
	AnswerContent string    `json:"answer_content"`
	Score         float64   `json:"score"`
	MatchType     string    `json:"match_type"`
	CreatedAt     time.Time `json:"created_at"`
}

// MessageSearchResult represents the result of a message search
type MessageSearchResult struct {
	Items []*MessageSearchGroupItem `json:"items"`
	Total int                       `json:"total"`
}

// ChatHistoryKBStats represents statistics about the chat history knowledge base
type ChatHistoryKBStats struct {
	Enabled             bool   `json:"enabled"`
	EmbeddingModelID    string `json:"embedding_model_id,omitempty"`
	KnowledgeBaseID     string `json:"knowledge_base_id,omitempty"`
	KnowledgeBaseName   string `json:"knowledge_base_name,omitempty"`
	IndexedMessageCount int64  `json:"indexed_message_count"`
	HasIndexedMessages  bool   `json:"has_indexed_messages"`
}

// SearchMessages searches chat history messages
func (c *Client) SearchMessages(ctx context.Context, req *SearchMessagesRequest) (*MessageSearchResult, error) {
	resp, err := c.doRequest(ctx, http.MethodPost, "/api/v1/messages/search", req, nil)
	if err != nil {
		return nil, err
	}

	var result struct {
		Success bool                 `json:"success"`
		Data    *MessageSearchResult `json:"data"`
	}
	if err := parseResponse(resp, &result); err != nil {
		return nil, err
	}
	return result.Data, nil
}

// GetChatHistoryKBStats gets chat history knowledge base statistics
func (c *Client) GetChatHistoryKBStats(ctx context.Context) (*ChatHistoryKBStats, error) {
	resp, err := c.doRequest(ctx, http.MethodGet, "/api/v1/messages/chat-history-stats", nil, nil)
	if err != nil {
		return nil, err
	}

	var result struct {
		Success bool                `json:"success"`
		Data    *ChatHistoryKBStats `json:"data"`
	}
	if err := parseResponse(resp, &result); err != nil {
		return nil, err
	}
	return result.Data, nil
}

// DeleteMessage deletes a message
func (c *Client) DeleteMessage(ctx context.Context, sessionID string, messageID string) error {
	path := fmt.Sprintf("/api/v1/messages/%s/%s", sessionID, messageID)
	resp, err := c.doRequest(ctx, http.MethodDelete, path, nil, nil)
	if err != nil {
		return err
	}

	var response struct {
		Success bool   `json:"success"`
		Message string `json:"message,omitempty"`
	}

	return parseResponse(resp, &response)
}

// TokenUsage contains the provider token counts for a chat turn.
type TokenUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
	// CachedTokens is the legacy alias for CacheReadTokens. It remains on the
	// wire for compatibility with existing API consumers.
	CachedTokens     int    `json:"cached_tokens,omitempty"`
	CacheReadTokens  int    `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens int    `json:"cache_write_tokens,omitempty"`
	CacheMissTokens  int    `json:"cache_miss_tokens,omitempty"`
	CacheReported    bool   `json:"cache_reported"`
	CacheStatus      string `json:"cache_status,omitempty"`
	// ContextTokenScale is provider prompt tokens per cl100k-estimated token,
	// measured over the turn's rounds. Persisted with the turn so the next
	// turn's history loading and first compaction check are calibrated before
	// any provider count of their own. Zero when the turn measured none.
	ContextTokenScale float64 `json:"context_token_scale,omitempty"`
}
