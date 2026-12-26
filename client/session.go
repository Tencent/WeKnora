// Package client provides the implementation for interacting with the WeKnora API
// The Session related interfaces are used to manage sessions for question-answering
// Sessions can be created, retrieved, updated, deleted, and queried
// They can also be used to generate titles for sessions
package client

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// SummaryConfig defines summary configuration
type SummaryConfig struct {
	MaxTokens           int     `json:"max_tokens"`
	TopP                float64 `json:"top_p"`
	TopK                int     `json:"top_k"`
	FrequencyPenalty    float64 `json:"frequency_penalty"`
	PresencePenalty     float64 `json:"presence_penalty"`
	RepeatPenalty       float64 `json:"repeat_penalty"`
	Prompt              string  `json:"prompt"`
	ContextTemplate     string  `json:"context_template"`
	NoMatchPrefix       string  `json:"no_match_prefix"`
	Temperature         float64 `json:"temperature"`
	Seed                int     `json:"seed"`
	MaxCompletionTokens int     `json:"max_completion_tokens"`
	Thinking            *bool   `json:"thinking"`
}

// CreateSessionRequest session creation request
// Sessions are now knowledge-base-independent and serve as conversation containers.
// All configuration comes from custom agent at query time.
type CreateSessionRequest struct {
	Kind        string `json:"kind,omitempty"`
	Title       string `json:"title"`       // Session title (optional)
	Description string `json:"description"` // Session description (optional)
}

// Session session information
type Session struct {
	Kind        string `json:"kind"`
	ID          string `json:"id"`
	TenantID    uint64 `json:"tenant_id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

// SessionResponse session response
type SessionResponse struct {
	Success bool    `json:"success"`
	Data    Session `json:"data"`
}

// SessionListResponse session list response
type SessionListResponse struct {
	Success  bool      `json:"success"`
	Data     []Session `json:"data"`
	Total    int       `json:"total"`
	Page     int       `json:"page"`
	PageSize int       `json:"page_size"`
}

// CreateSession creates a session
func (c *Client) CreateSession(ctx context.Context, request *CreateSessionRequest) (*Session, error) {
	resp, err := c.doRequest(ctx, http.MethodPost, "/api/v1/sessions", request, nil)
	if err != nil {
		return nil, err
	}

	var response SessionResponse
	if err := parseResponse(resp, &response); err != nil {
		return nil, err
	}

	return &response.Data, nil
}

// GetSession gets a session
func (c *Client) GetSession(ctx context.Context, sessionID string) (*Session, error) {
	path := fmt.Sprintf("/api/v1/sessions/%s", sessionID)
	resp, err := c.doRequest(ctx, http.MethodGet, path, nil, nil)
	if err != nil {
		return nil, err
	}

	var response SessionResponse
	if err := parseResponse(resp, &response); err != nil {
		return nil, err
	}

	return &response.Data, nil
}

// SessionListOptions keeps assistant history opt-in for existing callers.
type SessionListOptions struct {
	Kind string
}

// GetSessionsByTenant gets normal sessions unless an explicit kind is requested.
func (c *Client) GetSessionsByTenant(
	ctx context.Context, page int, pageSize int, opts ...SessionListOptions,
) ([]Session, int, error) {
	queryParams := url.Values{}
	queryParams.Add("page", strconv.Itoa(page))
	queryParams.Add("page_size", strconv.Itoa(pageSize))
	if len(opts) > 0 {
		queryParams.Set("kind", opts[0].Kind)
	}
	resp, err := c.doRequest(ctx, http.MethodGet, "/api/v1/sessions", nil, queryParams)
	if err != nil {
		return nil, 0, err
	}

	var response SessionListResponse
	if err := parseResponse(resp, &response); err != nil {
		return nil, 0, err
	}

	return response.Data, response.Total, nil
}

// UpdateSession updates a session
func (c *Client) UpdateSession(ctx context.Context, sessionID string, request *CreateSessionRequest) (*Session, error) {
	path := fmt.Sprintf("/api/v1/sessions/%s", sessionID)
	resp, err := c.doRequest(ctx, http.MethodPut, path, request, nil)
	if err != nil {
		return nil, err
	}

	var response SessionResponse
	if err := parseResponse(resp, &response); err != nil {
		return nil, err
	}

	return &response.Data, nil
}

// DeleteSession deletes a session
func (c *Client) DeleteSession(ctx context.Context, sessionID string) error {
	path := fmt.Sprintf("/api/v1/sessions/%s", sessionID)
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

// BatchDeleteSessions deletes multiple sessions by their IDs.
func (c *Client) BatchDeleteSessions(ctx context.Context, sessionIDs []string) error {
	request := struct {
		IDs []string `json:"ids"`
	}{IDs: sessionIDs}

	resp, err := c.doRequest(ctx, http.MethodDelete, "/api/v1/sessions/batch", request, nil)
	if err != nil {
		return err
	}

	var response struct {
		Success bool   `json:"success"`
		Message string `json:"message,omitempty"`
	}

	return parseResponse(resp, &response)
}

// SessionSecretStatus reports that a session secret is set. The API never
// returns the value itself.
type SessionSecretStatus struct {
	Configured bool       `json:"configured"`
	UpdatedAt  time.Time  `json:"updated_at"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
}

// SetSessionSecret creates or replaces a write-only secret of a session the
// caller owns. MCP services whose auth_config.dynamic_headers map name receive
// the value as a request header on tool calls. Only map trusted services.
// expiresAt is optional and must be in the future.
func (c *Client) SetSessionSecret(
	ctx context.Context, sessionID, name, secret string, expiresAt *time.Time,
) (*SessionSecretStatus, error) {
	body := struct {
		Secret    string     `json:"secret"`
		ExpiresAt *time.Time `json:"expires_at,omitempty"`
	}{Secret: secret, ExpiresAt: expiresAt}
	resp, err := c.doRequest(ctx, http.MethodPut, sessionSecretPath(sessionID, name), body, nil)
	if err != nil {
		return nil, err
	}
	var response struct {
		Data SessionSecretStatus `json:"data"`
	}
	if err := parseResponse(resp, &response); err != nil {
		return nil, err
	}
	return &response.Data, nil
}

// DeleteSessionSecret removes a session secret.
func (c *Client) DeleteSessionSecret(ctx context.Context, sessionID, name string) error {
	resp, err := c.doRequest(ctx, http.MethodDelete, sessionSecretPath(sessionID, name), nil, nil)
	if err != nil {
		return err
	}
	return parseResponse(resp, nil)
}

// ListSessionSecrets lists unexpired, decryptable secrets by name, without values.
func (c *Client) ListSessionSecrets(ctx context.Context, sessionID string) (map[string]SessionSecretStatus, error) {
	path := fmt.Sprintf("/api/v1/sessions/%s/secrets", url.PathEscape(sessionID))
	resp, err := c.doRequest(ctx, http.MethodGet, path, nil, nil)
	if err != nil {
		return nil, err
	}
	var response struct {
		Data map[string]SessionSecretStatus `json:"data"`
	}
	if err := parseResponse(resp, &response); err != nil {
		return nil, err
	}
	return response.Data, nil
}

func sessionSecretPath(sessionID, name string) string {
	return fmt.Sprintf("/api/v1/sessions/%s/secrets/%s", url.PathEscape(sessionID), url.PathEscape(name))
}

// GenerateTitleRequest title generation request
type GenerateTitleRequest struct {
	Messages []Message `json:"messages"`
}

// GenerateTitleResponse title generation response
type GenerateTitleResponse struct {
	Success bool   `json:"success"`
	Data    string `json:"data"`
}

// StopSessionRequest stop generation payload.
type StopSessionRequest struct {
	MessageID string `json:"message_id"`
}

// GenerateTitle generates a session title
func (c *Client) GenerateTitle(ctx context.Context, sessionID string, request *GenerateTitleRequest) (string, error) {
	path := fmt.Sprintf("/api/v1/sessions/%s/generate_title", sessionID)
	resp, err := c.doRequest(ctx, http.MethodPost, path, request, nil)
	if err != nil {
		return "", err
	}

	var response GenerateTitleResponse
	if err := parseResponse(resp, &response); err != nil {
		return "", err
	}

	return response.Data, nil
}

// ImageAttachment represents an image in a chat request.
// Frontend sends base64 data in the Data field; the backend saves, runs VLM analysis,
// and populates URL/Caption before proceeding with the chat pipeline.
type ImageAttachment struct {
	Data    string `json:"data,omitempty"`    // base64 data URI (data:image/png;base64,...)
	URL     string `json:"url,omitempty"`     // serving URL after saving to storage
	Caption string `json:"caption,omitempty"` // VLM analysis result
}

// QuestionOrigin names the knowledge source a suggested question was generated
// from (SuggestedQuestion.KnowledgeBaseID / KnowledgeID). Send it with the
// question the user picked: the agent searches that source before answering.
// It is a hint inside the request's retrieval scope and never widens it; for an
// agent that retrieves only on @mention, it selects the origin base when the
// agent may read it.
type QuestionOrigin struct {
	KnowledgeBaseID string `json:"knowledge_base_id"`
	KnowledgeID     string `json:"knowledge_id,omitempty"`
}

// PageContext identifies the open page. Knowledge-base resources must be in
// the retrieval scope; agents must be visible in the current tenant.
type PageContext struct {
	Page         string         `json:"page,omitempty"`
	Section      string         `json:"section,omitempty"`
	ModelID      string         `json:"model_id,omitempty"`
	MCPServiceID string         `json:"mcp_service_id,omitempty"`
	SessionID    string         `json:"session_id,omitempty"`
	MessageID    string         `json:"message_id,omitempty"`
	Title        string         `json:"title,omitempty"`
	View         string         `json:"view,omitempty"`
	Selection    *PageSelection `json:"selection,omitempty"`

	AgentID         string   `json:"agent_id,omitempty"`
	KnowledgeBaseID string   `json:"knowledge_base_id,omitempty"`
	KnowledgeID     string   `json:"knowledge_id,omitempty"`
	WikiSlug        string   `json:"wiki_slug,omitempty"`
	WikiIssueIDs    []string `json:"wiki_issue_ids,omitempty"` // At most 20 are kept
}

// KnowledgeQARequest knowledge Q&A request
type KnowledgeQARequest struct {
	Query            string            `json:"query"`                     // Query text for knowledge base search
	KnowledgeBaseIDs []string          `json:"knowledge_base_ids"`        // Selected knowledge base IDs for this request
	KnowledgeIDs     []string          `json:"knowledge_ids"`             // Selected knowledge IDs for this request
	AgentEnabled     bool              `json:"agent_enabled"`             // Whether agent mode is enabled for this request
	AgentID          string            `json:"agent_id"`                  // Selected custom agent ID for this request
	WebSearchEnabled bool              `json:"web_search_enabled"`        // Whether web search is enabled for this request
	SummaryModelID   string            `json:"summary_model_id"`          // Optional summary model ID (overrides session default)
	DisableTitle     bool              `json:"disable_title"`             // Whether to disable auto title generation
	Images           []ImageAttachment `json:"images,omitempty"`          // Attached images for multimodal chat
	Channel          string            `json:"channel,omitempty"`         // Source channel: "web", "api", "im", etc.
	QuestionOrigin   *QuestionOrigin   `json:"question_origin,omitempty"` // Source of a picked suggested question
}

// LLMToolCall represents a function/tool call from the LLM
type LLMToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"` // "function"
	Function FunctionCall `json:"function"`
}

// FunctionCall represents the function details
type FunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"` // JSON string
}

type ResponseType string

const (
	ResponseTypeAnswer       ResponseType = "answer"
	ResponseTypeReferences   ResponseType = "references"
	ResponseTypeThinking     ResponseType = "thinking"
	ResponseTypeToolCall     ResponseType = "tool_call"
	ResponseTypeToolResult   ResponseType = "tool_result"
	ResponseTypeError        ResponseType = "error"
	ResponseTypeReflection   ResponseType = "reflection"
	ResponseTypeSessionTitle ResponseType = "session_title"
	ResponseTypeAgentQuery   ResponseType = "agent_query"
	ResponseTypeComplete     ResponseType = "complete"
)

// StreamResponse streaming response
type StreamResponse struct {
	Usage *TokenUsage `json:"usage,omitempty"`

	ID                  string                 `json:"id"`                             // Unique identifier
	ResponseType        ResponseType           `json:"response_type"`                  // Response type
	Content             string                 `json:"content"`                        // Current content fragment
	Done                bool                   `json:"done"`                           // Whether completed
	KnowledgeReferences []*SearchResult        `json:"knowledge_references,omitempty"` // Knowledge references
	SessionID           string                 `json:"session_id,omitempty"`           // Session ID (for agent_query event)
	AssistantMessageID  string                 `json:"assistant_message_id,omitempty"` // Assistant Message ID (for agent_query event)
	ToolCalls           []LLMToolCall          `json:"tool_calls,omitempty"`           // Tool calls for streaming (partial)
	Data                map[string]interface{} `json:"data,omitempty"`                 // Additional metadata for enhanced display
}

// KnowledgeQAStream knowledge Q&A streaming API.
// Pass ResourceURLOptions to receive public HTTP(S) file URLs in the stream.
// An unfinished SSE data frame at EOF returns an error wrapping io.ErrUnexpectedEOF.
func (c *Client) KnowledgeQAStream(
	ctx context.Context,
	sessionID string,
	request *KnowledgeQARequest,
	callback func(*StreamResponse) error,
	opts ...ResourceURLOptions,
) error {
	path := fmt.Sprintf("/api/v1/knowledge-chat/%s", sessionID)
	debugLogger.Debug("knowledge_qa_stream_start", "session_id", sessionID, "query", request.Query)

	queryParams := url.Values{}
	if len(opts) > 0 {
		applyResourceURLQuery(queryParams, &opts[0])
	}

	resp, err := c.doRequestStream(ctx, http.MethodPost, path, request, queryParams)
	if err != nil {
		debugLogger.Debug("request_failed", "error", err)
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		err := newAPIError(resp.StatusCode, readErrorBody(resp.Body))
		debugLogger.Debug("request_error_status", "error", err)
		return err
	}

	debugLogger.Debug("sse_connection_established")

	// Use bufio to read SSE data line by line
	scanner := bufio.NewScanner(resp.Body)
	scanner.Split(newSSELineSplitter())
	// Default 64KiB per-line cap truncates large SSE data lines (the
	// references event bundles chunk contents that can reach hundreds of
	// KiB). Raise the cap so those lines parse instead of erroring with
	// "bufio.Scanner: token too long".
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	var dataBuffer string
	var eventType string
	var streamErrors sseErrorState
	messageCount := 0

	for scanner.Scan() {
		line := scanner.Text()
		debugLogger.Debug("sse_line_received", "line", line)

		// Empty line indicates the end of an event
		if line == "" {
			// A bare `data:` frame carries no payload; skip it rather than
			// failing the stream on an empty JSON document.
			if data := completeSSEData(dataBuffer); data != "" {
				debugLogger.Debug("sse_data_processing", "data", data, "event_type", eventType)
				var streamResponse StreamResponse
				if err := json.Unmarshal([]byte(data), &streamResponse); err != nil {
					debugLogger.Debug("sse_parse_failed", "error", err)
					return fmt.Errorf("failed to parse SSE data: %w", err)
				}

				messageCount++
				debugLogger.Debug("sse_message_parsed", "count", messageCount, "done", streamResponse.Done)

				if err := callback(&streamResponse); err != nil {
					debugLogger.Debug("sse_callback_failed", "error", err)
					return err
				}
				if err := streamErrors.onEvent(string(streamResponse.ResponseType), streamResponse.Done,
					streamResponse.Content, streamResponse.Data); err != nil {
					return err
				}
			}
			dataBuffer = ""
			eventType = ""
			continue
		}

		// Process lines with event: prefix
		if strings.HasPrefix(line, "event:") {
			eventType = line[6:] // Remove "event:" prefix
			debugLogger.Debug("sse_event_type_set", "event_type", eventType)
		}

		// Process lines with data: prefix
		if strings.HasPrefix(line, "data:") {
			dataBuffer = appendSSEDataLine(dataBuffer, line)
		}
	}

	if err := scanner.Err(); err != nil {
		debugLogger.Debug("sse_read_failed", "error", err)
		return fmt.Errorf("failed to read SSE stream: %w", err)
	}

	if err := incompleteSSEDataError(dataBuffer); err != nil {
		return err
	}
	debugLogger.Debug("knowledge_qa_stream_completed", "message_count", messageCount)
	return streamErrors.pending
}

// ContinueStream continues to receive an active stream for a session.
// Pass ResourceURLOptions to receive public HTTP(S) file URLs in the stream.
// An unfinished SSE data frame at EOF returns an error wrapping io.ErrUnexpectedEOF.
func (c *Client) ContinueStream(
	ctx context.Context,
	sessionID string,
	messageID string,
	callback func(*StreamResponse) error,
	opts ...ResourceURLOptions,
) error {
	path := fmt.Sprintf("/api/v1/sessions/continue-stream/%s", sessionID)

	queryParams := url.Values{}
	queryParams.Add("message_id", messageID)
	if len(opts) > 0 {
		applyResourceURLQuery(queryParams, &opts[0])
	}

	resp, err := c.doRequestStream(ctx, http.MethodGet, path, nil, queryParams)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return newAPIError(resp.StatusCode, readErrorBody(resp.Body))
	}

	// Use bufio to read SSE data line by line
	scanner := bufio.NewScanner(resp.Body)
	scanner.Split(newSSELineSplitter())
	// See KnowledgeQAStream: raise the per-line cap so large SSE data lines
	// (references event) parse instead of erroring with "token too long".
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	var dataBuffer string
	var eventType string
	var streamErrors sseErrorState

	for scanner.Scan() {
		line := scanner.Text()

		// Empty line indicates the end of an event
		if line == "" {
			// An absent or empty event field defaults to "message" in SSE.
			if data := completeSSEData(dataBuffer); data != "" && (eventType == "" || eventType == "message") {
				var streamResponse StreamResponse
				if err := json.Unmarshal([]byte(data), &streamResponse); err != nil {
					return fmt.Errorf("failed to parse SSE data: %w", err)
				}

				if err := callback(&streamResponse); err != nil {
					return err
				}
				if err := streamErrors.onEvent(string(streamResponse.ResponseType), streamResponse.Done,
					streamResponse.Content, streamResponse.Data); err != nil {
					return err
				}
			}
			dataBuffer = ""
			eventType = ""
			continue
		}

		// Process the event field, including an empty colonless field.
		if line == "event" || strings.HasPrefix(line, "event:") {
			_, value, _ := strings.Cut(line, ":") // A colonless field has an empty value.
			eventType = strings.TrimPrefix(value, " ")
		}

		// Process lines with data: prefix
		if strings.HasPrefix(line, "data:") {
			dataBuffer = appendSSEDataLine(dataBuffer, line)
		}
	}

	if err := scanner.Err(); err != nil {
		return fmt.Errorf("failed to read SSE stream: %w", err)
	}

	if err := incompleteSSEDataError(dataBuffer); err != nil {
		return err
	}
	return streamErrors.pending
}

// StopSession stops the generation for a specific assistant message under a session.
func (c *Client) StopSession(ctx context.Context, sessionID string, messageID string) error {
	if strings.TrimSpace(sessionID) == "" {
		return fmt.Errorf("sessionID cannot be empty")
	}
	if strings.TrimSpace(messageID) == "" {
		return fmt.Errorf("messageID cannot be empty")
	}

	path := fmt.Sprintf("/api/v1/sessions/%s/stop", sessionID)
	resp, err := c.doRequest(ctx, http.MethodPost, path, &StopSessionRequest{
		MessageID: messageID,
	}, nil)
	if err != nil {
		return err
	}

	var response struct {
		Success bool   `json:"success"`
		Message string `json:"message,omitempty"`
	}

	return parseResponse(resp, &response)
}

// SearchKnowledgeRequest knowledge search request
type SearchKnowledgeRequest struct {
	Query            string          `json:"query"`                        // Query content
	KnowledgeBaseID  string          `json:"knowledge_base_id,omitempty"`  // Single knowledge base ID (for backward compatibility)
	KnowledgeBaseIDs []string        `json:"knowledge_base_ids,omitempty"` // Knowledge base IDs (multi-KB support)
	KnowledgeIDs     []string        `json:"knowledge_ids,omitempty"`      // Specific knowledge (file) IDs
	TagIDs           []string        `json:"tag_ids,omitempty"`            // Tag IDs for filtering within a single KB
	MentionedItems   []MentionedItem `json:"mentioned_items,omitempty"`    // Optional scoped tag mentions

	// Optional overrides of the tenant retrieval config.
	VectorThreshold      *float64       `json:"vector_threshold,omitempty"`       // Minimum vector similarity
	KeywordThreshold     *float64       `json:"keyword_threshold,omitempty"`      // Minimum keyword score
	MatchCount           int            `json:"match_count,omitempty"`            // Number of results to return
	DisableKeywordsMatch bool           `json:"disable_keywords_match,omitempty"` // Vector recall only
	DisableVectorMatch   bool           `json:"disable_vector_match,omitempty"`   // Keyword recall only
	Rerank               *RerankOptions `json:"rerank,omitempty"`                 // Rerank override
}

// SearchKnowledgeResponse search results response
type SearchKnowledgeResponse struct {
	Success bool            `json:"success"`
	Data    []*SearchResult `json:"data"`
	// Meta reports what the rerank stage did.
	Meta *RetrievalMeta `json:"meta,omitempty"`
}

// SearchKnowledge performs knowledge base search without LLM summarization.
// Pass ResourceURLOptions to receive public HTTP(S) file URLs in results.
func (c *Client) SearchKnowledge(
	ctx context.Context,
	request *SearchKnowledgeRequest,
	opts ...ResourceURLOptions,
) ([]*SearchResult, error) {
	response, err := c.SearchKnowledgeDetailed(ctx, request, opts...)
	if err != nil {
		return nil, err
	}
	return response.Data, nil
}

// SearchKnowledgeDetailed performs knowledge base search and returns the
// whole response, including the rerank diagnostics in Meta.
func (c *Client) SearchKnowledgeDetailed(
	ctx context.Context,
	request *SearchKnowledgeRequest,
	opts ...ResourceURLOptions,
) (*SearchKnowledgeResponse, error) {
	debugLogger.Debug("search_knowledge_start",
		"knowledge_base_ids", request.KnowledgeBaseIDs,
		"knowledge_ids", request.KnowledgeIDs,
		"query", request.Query,
	)

	queryParams := url.Values{}
	if len(opts) > 0 {
		applyResourceURLQuery(queryParams, &opts[0])
	}

	resp, err := c.doRequest(ctx, http.MethodPost, "/api/v1/knowledge-search", request, queryParams)
	if err != nil {
		debugLogger.Debug("request_failed", "error", err)
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		err := newAPIError(resp.StatusCode, readErrorBody(resp.Body))
		debugLogger.Debug("request_error_status", "error", err)
		return nil, err
	}

	var response SearchKnowledgeResponse
	if err := parseResponse(resp, &response); err != nil {
		debugLogger.Debug("response_parse_failed", "error", err)
		return nil, err
	}

	debugLogger.Debug("search_knowledge_completed", "result_count", len(response.Data))
	return &response, nil
}

// PageSelection describes the location supplied by the API.
type PageSelection struct {
	Text      string `json:"text"`
	Field     string `json:"field,omitempty"`      // the field's label
	Ref       string `json:"ref,omitempty"`        // the field's read_page ref
	StartLine int    `json:"start_line,omitempty"` // 1-based, multi-line fields only
	EndLine   int    `json:"end_line,omitempty"`
}
