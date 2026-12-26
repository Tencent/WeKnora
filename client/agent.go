// Package client provides the implementation for interacting with the WeKnora API
// The Agent related interfaces are used to manage agent-based question-answering
package client

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// MentionedItem represents a mentioned item in the request
type MentionedItem struct {
	ServiceID string `json:"service_id,omitempty"`
	SkillName string `json:"skill_name,omitempty"`

	ID     string `json:"id"`
	Name   string `json:"name"`
	Type   string `json:"type"`    // "kb", "file", "tag", "mcp", or "skill"
	KBType string `json:"kb_type"` // "document" or "faq" (only for kb type)
	KBID   string `json:"kb_id"`   // Parent knowledge base for file/tag mentions
	KBName string `json:"kb_name"` // Display name for parent KB
}

// AgentQARequest agent Q&A request payload.
type AgentQARequest struct {
	Query            string            `json:"query"`                        // Required query text
	KnowledgeBaseIDs []string          `json:"knowledge_base_ids,omitempty"` // Optional KBs for this query
	KnowledgeIDs     []string          `json:"knowledge_ids,omitempty"`      // Optional specific knowledge IDs for this query
	AgentEnabled     bool              `json:"agent_enabled"`                // Whether to run in agent mode
	AgentID          string            `json:"agent_id,omitempty"`           // Optional custom agent ID
	WebSearchEnabled bool              `json:"web_search_enabled"`           // Whether to enable web search
	SummaryModelID   string            `json:"summary_model_id,omitempty"`   // Optional summary model override
	MentionedItems   []MentionedItem   `json:"mentioned_items,omitempty"`    // @mentioned knowledge bases and files
	DisableTitle     bool              `json:"disable_title,omitempty"`      // Whether to disable auto title generation
	MCPServiceIDs    []string          `json:"mcp_service_ids,omitempty"`    // Optional MCP service allow list (deprecated)
	Images           []ImageAttachment `json:"images,omitempty"`             // Attached images for multimodal chat
	Channel          string            `json:"channel,omitempty"`            // Source channel: "web", "api", "im", etc.
	QuestionOrigin   *QuestionOrigin   `json:"question_origin,omitempty"`    // Source of a picked suggested question
	PageContext      *PageContext      `json:"page_context,omitempty"`       // Page the user has open (hint only)
}

// AgentResponseType defines the type of agent response
type AgentResponseType string

const (
	// AgentResponseTypeThinking is emitted while the agent is reasoning.
	AgentResponseTypeThinking AgentResponseType = "thinking"
	// AgentResponseTypeToolCall is emitted when the agent invokes a tool.
	AgentResponseTypeToolCall AgentResponseType = "tool_call"
	// AgentResponseTypeToolResult is emitted when a tool returns.
	AgentResponseTypeToolResult AgentResponseType = "tool_result"
	// AgentResponseTypeReferences is emitted with knowledge references.
	AgentResponseTypeReferences AgentResponseType = "references"
	// AgentResponseTypeAnswer is emitted for answer tokens.
	AgentResponseTypeAnswer AgentResponseType = "answer"
	// AgentResponseTypeReflection is emitted for agent reflection.
	AgentResponseTypeReflection AgentResponseType = "reflection"
	// AgentResponseTypeError is emitted when the agent fails.
	AgentResponseTypeError AgentResponseType = "error"
	// AgentResponseTypeComplete is emitted when the agent run has finished.
	AgentResponseTypeComplete AgentResponseType = "complete"
	// AgentResponseTypeArtifactsPending is emitted while skill-generated files
	// are still being collected after the answer has streamed.
	AgentResponseTypeArtifactsPending AgentResponseType = "artifacts_pending"
)

// AgentStreamResponse agent streaming response
type AgentStreamResponse struct {
	Usage *TokenUsage `json:"usage,omitempty"`

	ID                  string                 `json:"id"`                   // Unique identifier
	ResponseType        AgentResponseType      `json:"response_type"`        // Response type
	Content             string                 `json:"content,omitempty"`    // Current content fragment
	Done                bool                   `json:"done"`                 // Whether completed
	KnowledgeReferences []*SearchResult        `json:"knowledge_references"` // Knowledge references
	Data                map[string]interface{} `json:"data,omitempty"`       // Additional event data

	// The agent_query event identifies the persisted conversation and assistant message.
	SessionID          string `json:"session_id,omitempty"`
	AssistantMessageID string `json:"assistant_message_id,omitempty"`
}

// AgentEventCallback is called for each streaming event
// Return error to stop processing the stream
type AgentEventCallback func(*AgentStreamResponse) error

// AgentQAStream performs agent-based Q&A with SSE streaming using default agent settings.
// Deprecated: prefer AgentQAStreamWithRequest to customize agent behavior.
func (c *Client) AgentQAStream(ctx context.Context, sessionID string, query string, callback AgentEventCallback) error {
	req := &AgentQARequest{
		Query:        query,
		AgentEnabled: true,
	}
	return c.AgentQAStreamWithRequest(ctx, sessionID, req, callback)
}

// AgentQAStreamWithRequest performs agent-based Q&A with SSE streaming using the full request payload.
// Pass ResourceURLOptions to receive public HTTP(S) file URLs in the stream.
// An unfinished SSE data frame at EOF returns an error wrapping io.ErrUnexpectedEOF.
func (c *Client) AgentQAStreamWithRequest(ctx context.Context,
	sessionID string, request *AgentQARequest, callback AgentEventCallback,
	opts ...ResourceURLOptions,
) error {
	if request == nil {
		return fmt.Errorf("agent QA request cannot be nil")
	}
	if strings.TrimSpace(request.Query) == "" {
		return fmt.Errorf("agent QA query cannot be empty")
	}

	path := fmt.Sprintf("/api/v1/agent-chat/%s", sessionID)
	queryParams := url.Values{}
	if len(opts) > 0 {
		applyResourceURLQuery(queryParams, &opts[0])
	}
	resp, err := c.doRequestStream(ctx, http.MethodPost, path, request, queryParams)
	if err != nil {
		return fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return newAPIError(resp.StatusCode, readErrorBody(resp.Body))
	}

	// Process SSE stream
	return c.processAgentSSEStream(resp.Body, callback)
}

// processAgentSSEStream processes the SSE stream and invokes callback for each event
func (c *Client) processAgentSSEStream(reader io.Reader, callback AgentEventCallback) error {
	scanner := bufio.NewScanner(reader)
	scanner.Split(newSSELineSplitter())
	// Default 64KiB per-line cap truncates large SSE data lines (the
	// references event bundles chunk contents that can reach hundreds of
	// KiB). Raise the cap so those lines parse instead of erroring with
	// "bufio.Scanner: token too long".
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	var dataBuffer string

	for scanner.Scan() {
		line := scanner.Text()

		// Empty line indicates the end of an event
		if line == "" {
			// A bare `data:` frame carries no payload; skip it rather than
			// failing the stream on an empty JSON document.
			if data := completeSSEData(dataBuffer); data != "" {
				var streamResponse AgentStreamResponse
				if err := json.Unmarshal([]byte(data), &streamResponse); err != nil {
					return fmt.Errorf("failed to parse SSE data: %w", err)
				}

				if err := callback(&streamResponse); err != nil {
					return err
				}
				// A terminal error frame is the stream's final outcome even if a
				// buggy/proxied server leaves the HTTP connection open and never
				// follows it with `complete` or EOF. Deliver it to the callback
				// first, then terminate the SDK call with an error.
				if streamResponse.ResponseType == AgentResponseTypeError && streamResponse.Done {
					return NewSSEStreamError(streamResponse.Content)
				}
			}
			dataBuffer = ""
			continue
		}

		// Process lines with event: prefix (for future use)
		if strings.HasPrefix(line, "event:") {
			// Event type is available but not currently used
			// eventType := strings.TrimSpace(line[6:])
			continue
		}

		// Process lines with data: prefix
		if strings.HasPrefix(line, "data:") {
			dataBuffer = appendSSEDataLine(dataBuffer, line)
		}
	}

	if err := scanner.Err(); err != nil {
		return fmt.Errorf("failed to read SSE stream: %w", err)
	}

	return incompleteSSEDataError(dataBuffer)
}

// AgentSession is a wrapper for agent-based interactions
type AgentSession struct {
	client    *Client
	sessionID string
}

// NewAgentSession creates a new agent session wrapper
func (c *Client) NewAgentSession(sessionID string) *AgentSession {
	return &AgentSession{
		client:    c,
		sessionID: sessionID,
	}
}

// Ask sends a query to the agent with default agent-enabled behavior.
func (as *AgentSession) Ask(ctx context.Context, query string, callback AgentEventCallback) error {
	return as.client.AgentQAStream(ctx, as.sessionID, query, callback)
}

// AskWithRequest sends a customized agent request for this session.
func (as *AgentSession) AskWithRequest(
	ctx context.Context,
	request *AgentQARequest,
	callback AgentEventCallback,
) error {
	return as.client.AgentQAStreamWithRequest(ctx, as.sessionID, request, callback)
}

// GetSessionID returns the session ID
func (as *AgentSession) GetSessionID() string {
	return as.sessionID
}
