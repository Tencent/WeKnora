package session

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/agent/skills"
	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/sandbox"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
)

// SandboxIDLookup reports the sandbox currently bound to a session without
// provisioning one. A session with no live sandbox reports ok=false, which the
// completion path treats as "nothing to check point".
type SandboxIDLookup interface {
	BoundSandboxID(ctx context.Context, sessionID string) (string, bool)
}

var _ SandboxIDLookup = (*sandbox.SessionBoundManager)(nil)

var _ SandboxIDLookup = (*service.PinnedSessionSandbox)(nil)

// AgentStreamHandler handles agent events for SSE streaming
// It uses a dedicated EventBus per request to avoid SessionID filtering
// Events are appended to StreamManager without accumulation
type AgentStreamHandler struct {
	ctx                context.Context
	sessionID          string
	tenantID           uint64 // Tenant that owns this session; used when persisting skill artifacts.
	assistantMessageID string
	requestID          string
	receivedAt         time.Time // Handler entry timestamp, used for TTFB logging
	ttfbLogged         bool      // Guards one-shot TTFB log on first answer chunk
	assistantMessage   *types.Message
	streamManager      interfaces.StreamManager
	completionEvent    *interfaces.StreamEvent // Published only after the final message is persisted.
	// Keep only the already client-facing error text; an AgentQA call may
	// emit an execution error and return nil without ever reaching the engine loop.
	agentExecutionError *string
	// suspension is set when the run ended waiting on a user prompt. The
	// message then stays incomplete and the run is resumed later.
	suspension *types.PromptSuspension

	eventBus *event.EventBus

	// artifactCollector drains skill-generated files from the session
	// sandbox after the agent completes. Nil when the sandbox backend
	// doesn't support artifact collection or WeKnora was built without it.
	artifactCollector *service.ArtifactCollector

	// checkpointer commits the sandbox's /workspace at the end of the turn so
	// session fork can roll a forked sandbox back to this exact message. Nil
	// when the deployment has no sandbox backend; handleComplete checks.
	checkpointer *service.WorkspaceCheckpointer

	// sandboxIDLookup resolves the session's currently bound sandbox ID. The
	// ID is stored next to the commit SHA because a SHA is only meaningful
	// within one sandbox's git repository.
	sandboxIDLookup SandboxIDLookup

	// State tracking
	toolApprovals   []types.ToolApprovalRecord
	knowledgeRefs   []*types.SearchResult
	finalAnswer     string
	answerSegments  []*answerSegment     // Per-answer-event-ID accumulation, so superseded preambles can be dropped
	eventStartTimes map[string]time.Time // Track start time for duration calculation
	mu              sync.Mutex
}

// answerSegment accumulates the streamed content of a single final-answer event
// ID. A non-terminal round may stream a preamble ("let me search…") under its
// own answer ID and then be marked superseded once the round turns out to call
// tools; tracking segments separately lets us exclude that preamble from the
// persisted assistant message instead of leaking it into the final answer.
type answerSegment struct {
	id         string
	content    string
	superseded bool
}

// findAnswerSegment returns the segment for an answer event ID, or nil.
// Callers must hold h.mu.
func (h *AgentStreamHandler) findAnswerSegment(id string) *answerSegment {
	for _, seg := range h.answerSegments {
		if seg.id == id {
			return seg
		}
	}
	return nil
}

// composeFinalAnswer rebuilds the persisted answer from all non-superseded
// segments in arrival order. Callers must hold h.mu.
func (h *AgentStreamHandler) composeFinalAnswer() string {
	var b strings.Builder
	for _, seg := range h.answerSegments {
		if !seg.superseded {
			b.WriteString(seg.content)
		}
	}
	return b.String()
}

// supersedeAnswerSegments marks the matching streamed segments as superseded
// and recomposes the answer. Callers must hold h.mu.
func (h *AgentStreamHandler) supersedeAnswerSegments(match func(*answerSegment) bool) {
	supersededAny := false
	for _, seg := range h.answerSegments {
		if !seg.superseded && seg.content != "" && match(seg) {
			seg.superseded = true
			supersededAny = true
		}
	}
	if supersededAny {
		h.finalAnswer = h.composeFinalAnswer()
	}
}

// NewAgentStreamHandler creates a new handler for agent SSE streaming
func NewAgentStreamHandler(
	ctx context.Context,
	sessionID, assistantMessageID, requestID string,
	tenantID uint64,
	receivedAt time.Time,
	assistantMessage *types.Message,
	streamManager interfaces.StreamManager,
	eventBus *event.EventBus,
	artifactCollector *service.ArtifactCollector,
	checkpointer *service.WorkspaceCheckpointer,
	sandboxIDLookup SandboxIDLookup,
) *AgentStreamHandler {
	return &AgentStreamHandler{
		ctx:                ctx,
		sessionID:          sessionID,
		tenantID:           tenantID,
		assistantMessageID: assistantMessageID,
		requestID:          requestID,
		receivedAt:         receivedAt,
		assistantMessage:   assistantMessage,
		streamManager:      streamManager,
		eventBus:           eventBus,
		artifactCollector:  artifactCollector,
		checkpointer:       checkpointer,
		sandboxIDLookup:    sandboxIDLookup,
		knowledgeRefs:      make([]*types.SearchResult, 0),
		eventStartTimes:    make(map[string]time.Time),
	}
}

// Subscribe subscribes to all agent streaming events on the dedicated EventBus
// No SessionID filtering needed since we have a dedicated EventBus per request
func (h *AgentStreamHandler) Subscribe() {
	// Subscribe to all agent streaming events on the dedicated EventBus
	h.eventBus.On(event.EventAgentThought, h.handleThought)
	h.eventBus.On(event.EventAgentProgress, h.handleProgress)
	h.eventBus.On(event.EventAgentToolCall, h.handleToolCall)
	h.eventBus.On(event.EventAgentToolResult, h.handleToolResult)
	h.eventBus.On(event.EventAgentCommandOutput, h.handleCommandOutput)
	h.eventBus.On(event.EventAgentReferences, h.handleReferences)
	h.eventBus.On(event.EventMemoryRecalled, h.handleMemoryRecalled)
	h.eventBus.On(event.EventContextCompacted, h.handleContextCompacted)
	h.eventBus.On(event.EventUserMessageInjected, h.handleUserMessageInjected)
	h.eventBus.On(event.EventAgentFinalAnswer, h.handleFinalAnswer)
	h.eventBus.On(event.EventAgentReflection, h.handleReflection)
	h.eventBus.On(event.EventError, h.handleError)
	h.eventBus.On(event.EventSessionTitle, h.handleSessionTitle)
	h.eventBus.On(event.EventAgentComplete, h.handleComplete)
	h.eventBus.On(event.EventToolApprovalRequired, h.handleToolApprovalRequired)
	h.eventBus.On(event.EventToolApprovalResolved, h.handleToolApprovalResolved)
	h.eventBus.On(event.EventMCPOAuthRequired, h.handleMCPOAuthRequired)
	h.eventBus.On(event.EventMCPOAuthResolved, h.handleMCPOAuthResolved)
	h.eventBus.On(event.EventAgentPromptRequired, h.handleAgentPromptEvent)
	h.eventBus.On(event.EventAgentPromptResolved, h.handleAgentPromptEvent)
}

// handleAgentPromptEvent forwards generic prompt events to the SSE stream.
func (h *AgentStreamHandler) handleAgentPromptEvent(_ context.Context, evt event.Event) error {
	var responseType types.ResponseType
	switch evt.Data.(type) {
	case event.AgentPromptRequiredData:
		responseType = types.ResponseTypeAgentPromptRequired
	case event.AgentPromptResolvedData:
		responseType = types.ResponseTypeAgentPromptResolved
	default:
		return nil
	}
	if err := h.streamManager.AppendEvent(h.ctx, h.sessionID, h.assistantMessageID, interfaces.StreamEvent{
		ID:        evt.ID,
		Type:      responseType,
		Done:      true,
		Timestamp: time.Now(),
		Data:      toolApprovalDataToMap(evt.Data),
	}); err != nil {
		logger.GetLogger(h.ctx).Error("Append agent prompt event failed", "error", err)
	}
	return nil
}

// handleProgress never contributes to the persisted final answer or reasoning.
func (h *AgentStreamHandler) handleProgress(ctx context.Context, evt event.Event) error {
	data, ok := evt.Data.(event.AgentProgressData)
	if !ok {
		return nil
	}
	// Progress reusing an answer's ID retracts text already streamed as answer.
	h.mu.Lock()
	h.supersedeAnswerSegments(func(seg *answerSegment) bool { return seg.id == evt.ID })
	h.mu.Unlock()
	return h.streamManager.AppendEvent(ctx, h.sessionID, h.assistantMessageID, interfaces.StreamEvent{
		ID: evt.ID, Type: types.ResponseTypeProgress, Content: data.Content, Done: true, Timestamp: time.Now(),
		Data: map[string]interface{}{"event_id": evt.ID, "iteration": data.Iteration},
	})
}

// handleThought handles agent thought events
func (h *AgentStreamHandler) handleThought(ctx context.Context, evt event.Event) error {
	data, ok := evt.Data.(event.AgentThoughtData)
	if !ok {
		return nil
	}

	h.mu.Lock()

	// Track start time on first chunk
	if _, exists := h.eventStartTimes[evt.ID]; !exists {
		h.eventStartTimes[evt.ID] = time.Now()
	}

	// Calculate duration if done
	var metadata map[string]interface{}
	if data.Done {
		startTime := h.eventStartTimes[evt.ID]
		duration := time.Since(startTime)
		metadata = map[string]interface{}{
			"event_id":     evt.ID,
			"duration_ms":  duration.Milliseconds(),
			"completed_at": time.Now().Unix(),
		}
		delete(h.eventStartTimes, evt.ID)
	} else {
		metadata = map[string]interface{}{
			"event_id": evt.ID,
		}
	}

	h.mu.Unlock()

	// Append this chunk to stream (no accumulation - frontend will accumulate)
	if err := h.streamManager.AppendEvent(h.ctx, h.sessionID, h.assistantMessageID, interfaces.StreamEvent{
		ID:        evt.ID,
		Type:      types.ResponseTypeThinking,
		Content:   data.Content, // Just this chunk
		Done:      data.Done,
		Timestamp: time.Now(),
		Data:      metadata,
	}); err != nil {
		logger.GetLogger(h.ctx).Error("Append thought event to stream failed", "error", err)
	}

	return nil
}

// handleToolCall handles tool call events
func (h *AgentStreamHandler) handleToolCall(ctx context.Context, evt event.Event) error {
	data, ok := evt.Data.(event.AgentToolCallData)
	if !ok {
		return nil
	}

	h.mu.Lock()
	if _, seen := h.eventStartTimes[data.ToolCallID]; !seen {
		h.eventStartTimes[data.ToolCallID] = time.Now()
	}
	// Answer text streamed before a tool call was a non-terminal round's
	// preamble, not the final answer. Drop those segments from the persisted
	// answer so the preamble never leaks into Message.Content. A page button
	// follows the answer instead; the engine retracts that text with a progress
	// event if the turn goes on.
	if !agenttools.IsPageButtonTool(data.ToolName) {
		h.supersedeAnswerSegments(func(*answerSegment) bool { return true })
	}
	h.mu.Unlock()

	metadata := map[string]interface{}{
		"tool_name":    data.ToolName,
		"arguments":    agenttools.SanitizeSandboxFileCallArgs(data.ToolName, data.Arguments),
		"tool_call_id": data.ToolCallID,
	}

	// Append event to stream
	if err := h.streamManager.AppendEvent(h.ctx, h.sessionID, h.assistantMessageID, interfaces.StreamEvent{
		ID:        evt.ID,
		Type:      types.ResponseTypeToolCall,
		Content:   fmt.Sprintf("Calling tool: %s", data.ToolName),
		Done:      false,
		Timestamp: time.Now(),
		Data:      metadata,
	}); err != nil {
		logger.GetLogger(h.ctx).Error("Append tool call event to stream failed", "error", err)
	}

	return nil
}

// handleToolResult handles tool result events
func (h *AgentStreamHandler) handleToolResult(ctx context.Context, evt event.Event) error {
	data, ok := evt.Data.(event.AgentToolResultData)
	if !ok {
		return nil
	}

	h.mu.Lock()
	// Calculate duration from start time if available, otherwise use provided duration
	var durationMs int64
	if startTime, exists := h.eventStartTimes[data.ToolCallID]; exists {
		durationMs = time.Since(startTime).Milliseconds()
		delete(h.eventStartTimes, data.ToolCallID)
	} else if data.Duration > 0 {
		// Fallback to provided duration if start time not tracked
		durationMs = data.Duration
	}
	h.mu.Unlock()

	// Send SSE response (both success and failure). A failed tool execution is
	// still a tool result: response_type=error is reserved for internal agent
	// failures (handleError), while tool failures are reported through
	// response_type=tool_result with success=false in the metadata.
	responseType := types.ResponseTypeToolResult
	content := agenttools.StreamContentForToolResult(data.ToolName, data.Success, data.Error, data.Data)
	if !data.Success && content == "" && data.Error != "" {
		content = data.Error
	}

	// Build metadata including tool result data for rich frontend rendering
	metadata := map[string]interface{}{
		"tool_name":    data.ToolName,
		"success":      data.Success,
		"error":        data.Error,
		"duration_ms":  durationMs,
		"tool_call_id": data.ToolCallID,
	}

	clientData := agenttools.SanitizeToolResultForClient(data.ToolName, &types.ToolResult{
		Success: data.Success,
		Output:  data.Output,
		Error:   data.Error,
		Data:    data.Data,
	})
	for k, v := range clientData {
		metadata[k] = v
	}

	// Append event to stream
	if err := h.streamManager.AppendEvent(h.ctx, h.sessionID, h.assistantMessageID, interfaces.StreamEvent{
		ID:        evt.ID,
		Type:      responseType,
		Content:   content,
		Done:      false,
		Timestamp: time.Now(),
		Data:      metadata,
	}); err != nil {
		logger.GetLogger(h.ctx).Error("Append tool result event to stream failed", "error", err)
	}

	return nil
}

func toolApprovalDataToMap(v interface{}) map[string]interface{} {
	b, err := json.Marshal(v)
	if err != nil {
		return map[string]interface{}{}
	}
	var m map[string]interface{}
	if err := json.Unmarshal(b, &m); err != nil {
		return map[string]interface{}{}
	}
	return m
}

func (h *AgentStreamHandler) rememberToolApproval(data event.ToolApprovalRequiredData) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.toolApprovals = append(h.toolApprovals, types.ToolApprovalRecord{
		PendingID:      data.PendingID,
		ToolCallID:     data.ToolCallID,
		Kind:           data.Kind,
		ServiceName:    data.ServiceName,
		MCPToolName:    data.MCPToolName,
		Description:    data.Description,
		ArgsJSON:       data.ArgsJSON,
		TimeoutSeconds: data.TimeoutSeconds,
		RequestedAt:    data.RequestedAtUnix,
		Host:           hostApprovalSnapshot(data.Host),
	})
}

func (h *AgentStreamHandler) resolveRememberedToolApproval(data event.ToolApprovalResolvedData) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := range h.toolApprovals {
		if h.toolApprovals[i].PendingID != data.PendingID {
			continue
		}
		h.toolApprovals[i].Resolved = true
		h.toolApprovals[i].Approved = data.Approved
		h.toolApprovals[i].Reason = data.Reason
		h.toolApprovals[i].TimedOut = data.TimedOut
		h.toolApprovals[i].Canceled = data.Canceled
		h.toolApprovals[i].Scope = data.Scope
		h.toolApprovals[i].RiskLevel = data.RiskLevel
		return
	}
}

func hostApprovalSnapshot(host *event.HostApprovalPayload) *types.HostApprovalSnapshot {
	if host == nil {
		return nil
	}
	return &types.HostApprovalSnapshot{
		Reason:          host.Reason,
		Command:         host.Command,
		Cwd:             host.Cwd,
		GrantPath:       host.GrantPath,
		GrantAccess:     host.GrantAccess,
		DenialSnippet:   host.DenialSnippet,
		FirstAttemptRan: host.FirstAttemptRan,
		AllowSession:    host.AllowSession,
		SessionRules:    append([]string(nil), host.SessionRules...),
		Reviewer:        host.Reviewer,
		RiskLevel:       host.RiskLevel,
		Tool:            host.Tool,
		FilePath:        host.FilePath,
		WriteMode:       host.WriteMode,
		WriteBytes:      host.WriteBytes,
	}
}

// attachToolApprovals copies each decision onto the step that ran that tool.
// A decision with no matching call stays on the last step.
func attachToolApprovals(steps []types.AgentStep, records []types.ToolApprovalRecord) []types.AgentStep {
	if len(steps) == 0 || len(records) == 0 {
		return steps
	}
	used := make([]bool, len(records))
	for i := range steps {
		for j, rec := range records {
			if used[j] || rec.ToolCallID == "" {
				continue
			}
			for _, call := range steps[i].ToolCalls {
				if call.ID != rec.ToolCallID {
					continue
				}
				steps[i].Approvals = append(steps[i].Approvals, rec)
				used[j] = true
				break
			}
		}
	}
	last := len(steps) - 1
	for j, rec := range records {
		if used[j] {
			continue
		}
		steps[last].Approvals = append(steps[last].Approvals, rec)
	}
	return steps
}

// handleToolApprovalRequired persists MCP tool human-approval prompts for SSE / replay (issue #1173).
func (h *AgentStreamHandler) handleToolApprovalRequired(ctx context.Context, evt event.Event) error {
	data, ok := evt.Data.(event.ToolApprovalRequiredData)
	if !ok {
		return nil
	}
	h.rememberToolApproval(data)
	meta := toolApprovalDataToMap(data)
	meta["pending_id"] = data.PendingID
	if err := h.streamManager.AppendEvent(h.ctx, h.sessionID, h.assistantMessageID, interfaces.StreamEvent{
		ID:        evt.ID,
		Type:      types.ResponseTypeToolApprovalRequired,
		Content:   "MCP tool requires human approval",
		Done:      true,
		Timestamp: time.Now(),
		Data:      meta,
	}); err != nil {
		logger.GetLogger(h.ctx).Error("Append tool approval required event failed", "error", err)
	}
	return nil
}

// handleToolApprovalResolved persists the outcome of a tool approval (issue #1173).
func (h *AgentStreamHandler) handleToolApprovalResolved(ctx context.Context, evt event.Event) error {
	data, ok := evt.Data.(event.ToolApprovalResolvedData)
	if !ok {
		return nil
	}
	h.resolveRememberedToolApproval(data)
	meta := toolApprovalDataToMap(data)
	meta["pending_id"] = data.PendingID
	if err := h.streamManager.AppendEvent(h.ctx, h.sessionID, h.assistantMessageID, interfaces.StreamEvent{
		ID:        evt.ID,
		Type:      types.ResponseTypeToolApprovalResolved,
		Content:   "MCP tool approval resolved",
		Done:      true,
		Timestamp: time.Now(),
		Data:      meta,
	}); err != nil {
		logger.GetLogger(h.ctx).Error("Append tool approval resolved event failed", "error", err)
	}
	return nil
}

// handleMCPOAuthRequired forwards an in-conversation "authorize this MCP
// service" prompt to the SSE stream so the UI can render an Authorize card.
func (h *AgentStreamHandler) handleMCPOAuthRequired(ctx context.Context, evt event.Event) error {
	data, ok := evt.Data.(event.MCPOAuthRequiredData)
	if !ok {
		return nil
	}
	meta := toolApprovalDataToMap(data)
	meta["pending_id"] = data.PendingID
	if err := h.streamManager.AppendEvent(h.ctx, h.sessionID, h.assistantMessageID, interfaces.StreamEvent{
		ID:        evt.ID,
		Type:      types.ResponseTypeMCPOAuthRequired,
		Content:   "MCP service requires OAuth authorization",
		Done:      true,
		Timestamp: time.Now(),
		Data:      meta,
	}); err != nil {
		logger.GetLogger(h.ctx).Error("Append mcp oauth required event failed", "error", err)
	}
	return nil
}

// handleMCPOAuthResolved forwards the outcome of an in-conversation OAuth prompt.
func (h *AgentStreamHandler) handleMCPOAuthResolved(ctx context.Context, evt event.Event) error {
	data, ok := evt.Data.(event.MCPOAuthResolvedData)
	if !ok {
		return nil
	}
	meta := toolApprovalDataToMap(data)
	meta["pending_id"] = data.PendingID
	if err := h.streamManager.AppendEvent(h.ctx, h.sessionID, h.assistantMessageID, interfaces.StreamEvent{
		ID:        evt.ID,
		Type:      types.ResponseTypeMCPOAuthResolved,
		Content:   "MCP OAuth authorization resolved",
		Done:      true,
		Timestamp: time.Now(),
		Data:      meta,
	}); err != nil {
		logger.GetLogger(h.ctx).Error("Append mcp oauth resolved event failed", "error", err)
	}
	return nil
}

// handleReferences handles knowledge references events
func (h *AgentStreamHandler) handleReferences(ctx context.Context, evt event.Event) error {
	data, ok := evt.Data.(event.AgentReferencesData)
	if !ok {
		return nil
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	// Extract knowledge references
	// Try to cast directly to []*types.SearchResult first
	if searchResults, ok := data.References.([]*types.SearchResult); ok {
		h.knowledgeRefs = append(h.knowledgeRefs, searchResults...)
	} else if refs, ok := data.References.([]interface{}); ok {
		// Fallback: convert from []interface{}
		for _, ref := range refs {
			if sr, ok := ref.(*types.SearchResult); ok {
				h.knowledgeRefs = append(h.knowledgeRefs, sr)
			} else if refMap, ok := ref.(map[string]interface{}); ok {
				// Parse from map if needed
				h.knowledgeRefs = append(h.knowledgeRefs, searchResultFromMap(refMap))
			}
		}
	}

	// Update assistant message references
	h.assistantMessage.KnowledgeReferences = h.knowledgeRefs

	// Append references event to stream
	if err := h.streamManager.AppendEvent(h.ctx, h.sessionID, h.assistantMessageID, interfaces.StreamEvent{
		ID:        evt.ID,
		Type:      types.ResponseTypeReferences,
		Content:   "",
		Done:      false,
		Timestamp: time.Now(),
		Data: map[string]interface{}{
			"references": types.References(h.knowledgeRefs),
		},
	}); err != nil {
		logger.GetLogger(h.ctx).Error("Append references event to stream failed", "error", err)
	}

	return nil
}

// handleMemoryRecalled records the long-term memories injected into this turn.
// The list is both persisted on the assistant message and streamed, so the
// panel is present live and after a reload.
func (h *AgentStreamHandler) handleMemoryRecalled(ctx context.Context, evt event.Event) error {
	data, ok := evt.Data.(event.MemoryRecalledData)
	if !ok {
		return nil
	}
	used, ok := data.Memories.(types.UsedMemories)
	if !ok || len(used) == 0 {
		return nil
	}

	h.mu.Lock()
	h.assistantMessage.UsedMemories = used
	h.mu.Unlock()

	if err := h.streamManager.AppendEvent(h.ctx, h.sessionID, h.assistantMessageID, interfaces.StreamEvent{
		ID:        evt.ID,
		Type:      types.ResponseTypeMemoryRecalled,
		Done:      false,
		Timestamp: time.Now(),
		Data:      map[string]interface{}{"memories": used},
	}); err != nil {
		logger.GetLogger(h.ctx).Error("Append memory recalled event to stream failed", "error", err)
	}
	return nil
}

// handleContextCompacted forwards a compaction to the UI.
//
// The summary itself is carried so the user can expand it and see exactly what
// the agent kept, which is the only way to tell an agent that forgot something
// from an agent that never had it.
func (h *AgentStreamHandler) handleContextCompacted(_ context.Context, evt event.Event) error {
	data, ok := evt.Data.(event.ContextCompactedData)
	if !ok {
		return nil
	}

	if err := h.streamManager.AppendEvent(h.ctx, h.sessionID, h.assistantMessageID, interfaces.StreamEvent{
		ID:        evt.ID,
		Type:      types.ResponseTypeContextCompacted,
		Done:      true,
		Timestamp: time.Now(),
		Data: map[string]interface{}{
			"reason":          data.Reason,
			"round":           data.Round,
			"tokens_before":   data.TokensBefore,
			"tokens_after":    data.TokensAfter,
			"messages_before": data.MessagesBefore,
			"messages_after":  data.MessagesAfter,
			"summary":         data.Summary,
			"degraded":        data.Degraded,
			"split_turn":      data.SplitTurn,
		},
	}); err != nil {
		logger.GetLogger(h.ctx).Error("Append context compacted event to stream failed", "error", err)
	}
	return nil
}

// handleFinalAnswer handles final answer events
func (h *AgentStreamHandler) handleFinalAnswer(ctx context.Context, evt event.Event) error {
	data, ok := evt.Data.(event.AgentFinalAnswerData)
	if !ok {
		return nil
	}

	h.mu.Lock()

	// Track start time on first chunk
	if _, exists := h.eventStartTimes[evt.ID]; !exists {
		h.eventStartTimes[evt.ID] = time.Now()
	}

	// Emit a one-shot TTFB log the first time *any* answer chunk reaches
	// the stream handler. This lets us compare the backend's "request in →
	// first token out" timing against the frontend-observed TTFB and pin
	// down where latency lives (network vs server vs LLM).
	if !h.ttfbLogged && !h.receivedAt.IsZero() {
		h.ttfbLogged = true
		ttfb := time.Since(h.receivedAt)
		logger.GetLogger(h.ctx).Infof("TTFB:first_answer_chunk request_id=%s, session_id=%s, ttfb_ms=%d",
			h.requestID, h.sessionID, ttfb.Milliseconds())
	}

	// Accumulate final answer locally for assistant message (database). Track
	// per event ID so a later supersede can subtract this segment's content.
	if data.Content != "" || data.Replace {
		seg := h.findAnswerSegment(evt.ID)
		if seg == nil {
			seg = &answerSegment{id: evt.ID}
			h.answerSegments = append(h.answerSegments, seg)
		}
		if data.Replace {
			seg.content = data.Content
			seg.superseded = false
		} else {
			seg.content += data.Content
		}
		h.finalAnswer = h.composeFinalAnswer()
	}
	if data.IsFallback {
		h.assistantMessage.IsFallback = true
	}

	// Calculate duration if done
	var metadata map[string]interface{}
	if data.Done {
		startTime := h.eventStartTimes[evt.ID]
		duration := time.Since(startTime)
		metadata = map[string]interface{}{
			"event_id":     evt.ID,
			"duration_ms":  duration.Milliseconds(),
			"completed_at": time.Now().Unix(),
		}
		delete(h.eventStartTimes, evt.ID)
	} else {
		metadata = map[string]interface{}{
			"event_id": evt.ID,
		}
	}
	if data.Replace {
		metadata["replace"] = true
	}
	if data.IsFallback {
		metadata["is_fallback"] = true
	}
	// The completion cap cut this answer off. Carried on every chunk and on
	// the Done marker: a live-streamed answer only learns of the cap at the
	// close, and the metadata is persisted with the stream event so a replay
	// still shows the notice.
	if data.Truncated {
		metadata["truncated"] = true
	}
	h.mu.Unlock()

	// Append this chunk to stream (frontend will accumulate by event ID)
	if err := h.streamManager.AppendEvent(h.ctx, h.sessionID, h.assistantMessageID, interfaces.StreamEvent{
		ID:        evt.ID,
		Type:      types.ResponseTypeAnswer,
		Content:   data.Content, // Just this chunk
		Done:      data.Done,
		Timestamp: time.Now(),
		Data:      metadata,
	}); err != nil {
		logger.GetLogger(h.ctx).Error("Append answer event to stream failed", "error", err)
	}

	return nil
}

// handleReflection handles agent reflection events
func (h *AgentStreamHandler) handleReflection(ctx context.Context, evt event.Event) error {
	data, ok := evt.Data.(event.AgentReflectionData)
	if !ok {
		return nil
	}

	// Append this chunk to stream (frontend will accumulate by event ID)
	if err := h.streamManager.AppendEvent(h.ctx, h.sessionID, h.assistantMessageID, interfaces.StreamEvent{
		ID:        evt.ID,
		Type:      types.ResponseTypeReflection,
		Content:   data.Content, // Just this chunk
		Done:      data.Done,
		Timestamp: time.Now(),
	}); err != nil {
		logger.GetLogger(h.ctx).Error("Append reflection event to stream failed", "error", err)
	}

	return nil
}

// StopSession only appends a stop marker to the shared stream. On an early
// AgentQA error the polling watcher might not have seen that marker yet.
// Observe it synchronously at the error/finalization boundaries and use the
// same local cancellation event as the watcher.
func (h *AgentStreamHandler) observeAcceptedStop() bool {
	if context.Cause(h.ctx) == context.Canceled {
		return true
	}
	events, _, err := h.streamManager.GetEvents(h.ctx, h.sessionID, h.assistantMessageID, 0)
	if err != nil {
		return context.Cause(h.ctx) == context.Canceled
	}
	for _, evt := range events {
		if evt.Type == types.ResponseType(event.EventStop) {
			if h.eventBus != nil {
				_ = h.eventBus.Emit(h.ctx, event.Event{
					Type:      event.EventStop,
					SessionID: h.sessionID,
					Data: event.StopData{
						SessionID: h.sessionID,
						MessageID: h.assistantMessageID,
						Reason:    "user_requested",
					},
				})
			}
			return true
		}
	}
	return context.Cause(h.ctx) == context.Canceled
}

// handleError handles error events
func (h *AgentStreamHandler) handleError(ctx context.Context, evt event.Event) error {
	data, ok := evt.Data.(event.ErrorData)
	if !ok {
		return nil
	}

	if data.Stage == "agent_execution" {
		if h.observeAcceptedStop() {
			return nil
		}
		errorContent := data.Error
		h.mu.Lock()
		h.agentExecutionError = &errorContent
		h.mu.Unlock()
	}

	// Build error metadata
	metadata := map[string]interface{}{
		"stage": data.Stage,
		"error": data.Error,
	}
	if data.ErrorCode != "" {
		metadata["error_code"] = data.ErrorCode
	}

	// Append error event to stream
	if err := h.streamManager.AppendEvent(h.ctx, h.sessionID, h.assistantMessageID, interfaces.StreamEvent{
		ID:        evt.ID,
		Type:      types.ResponseTypeError,
		Content:   data.Error,
		Done:      true,
		Timestamp: time.Now(),
		Data:      metadata,
	}); err != nil {
		logger.GetLogger(h.ctx).Error("Append error event to stream failed", "error", err)
	}

	return nil
}

// handleSessionTitle handles session title update events
func (h *AgentStreamHandler) handleSessionTitle(ctx context.Context, evt event.Event) error {
	data, ok := evt.Data.(event.SessionTitleData)
	if !ok {
		return nil
	}

	// Use background context for title event since it may arrive after stream completion
	bgCtx := context.Background()

	// Append title event to stream
	if err := h.streamManager.AppendEvent(bgCtx, h.sessionID, h.assistantMessageID, interfaces.StreamEvent{
		ID:        evt.ID,
		Type:      types.ResponseTypeSessionTitle,
		Content:   data.Title,
		Done:      true,
		Timestamp: time.Now(),
		Data: map[string]interface{}{
			"session_id": data.SessionID,
			"title":      data.Title,
		},
	}); err != nil {
		logger.GetLogger(h.ctx).Warn("Append session title event to stream failed (stream may have ended)", "error", err)
	}

	return nil
}

// handleUserMessageInjected forwards a mid-run message injection to the
// user-visible stream so the frontend can flip its optimistic "queued"
// bubble into a normal message of the running turn. The event carries the
// steer ID the client generated queue time, so correlation is exact.
func (h *AgentStreamHandler) handleUserMessageInjected(_ context.Context, evt event.Event) error {
	data, ok := evt.Data.(event.UserMessageInjectedData)
	if !ok {
		return nil
	}

	if err := h.streamManager.AppendEvent(h.ctx, h.sessionID, h.assistantMessageID, interfaces.StreamEvent{
		ID:        evt.ID,
		Type:      types.ResponseTypeUserMessageInjected,
		Done:      true,
		Timestamp: time.Now(),
		Data: map[string]interface{}{
			"steer_id":        data.SteerID,
			"message_id":      data.MessageID,
			"content":         data.Content,
			"user_message_id": data.UserMessageID,
		},
	}); err != nil {
		logger.GetLogger(h.ctx).Error("Append user message injected event to stream failed", "error", err)
	}
	return nil
}

// handleComplete handles agent complete events
func (h *AgentStreamHandler) handleComplete(ctx context.Context, evt event.Event) error {
	data, ok := evt.Data.(event.AgentCompleteData)
	if !ok {
		return nil
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	suspended, _ := data.Suspended.(*types.PromptSuspension)
	h.suspension = suspended
	if suspended != nil && suspended.Detached {
		return nil
	}

	// Update assistant message with final data
	if data.MessageID == h.assistantMessageID {
		// h.assistantMessage.Content = data.FinalAnswer
		if suspended != nil {
			h.assistantMessage.RunState = types.MessageRunStateAwaitingInput
		} else {
			h.assistantMessage.RunState = ""
			h.assistantMessage.IsCompleted = true
		}
		h.assistantMessage.AgentDurationMs = data.TotalDurationMs

		// Update knowledge references if provided
		if len(data.KnowledgeRefs) > 0 {
			knowledgeRefs := make([]*types.SearchResult, 0, len(data.KnowledgeRefs))
			for _, ref := range data.KnowledgeRefs {
				if sr, ok := ref.(*types.SearchResult); ok {
					knowledgeRefs = append(knowledgeRefs, sr)
				}
			}
			h.assistantMessage.KnowledgeReferences = knowledgeRefs
		}

		h.assistantMessage.Content += data.FinalAnswer

		// Update agent steps if provided
		if data.AgentSteps != nil {
			if steps, ok := data.AgentSteps.([]types.AgentStep); ok {
				steps = attachToolApprovals(steps, h.toolApprovals)
				h.assistantMessage.AgentSteps = agenttools.SanitizeAgentStepsForStorage(steps)
			}
		}

		// Persist the turn's aggregated LLM usage with the message so history
		// reads still carry it after the live stream is gone.
		if usage, ok := data.Usage.(*types.TokenUsage); ok && usage != nil {
			h.assistantMessage.Usage = usage
		}

		// Check point /workspace before draining artifacts. Every tool has
		// finished, and the turn's sandbox lease is still held, so the sandbox
		// is guaranteed to still be here.
		//
		// This runs on every exit path, including cancelled and errored turns.
		// Skipping unsuccessful turns would fold their file changes into the
		// NEXT turn's commit, so forking at that next turn would silently pick
		// up the cancelled turn's edits.
		//
		// Best-effort throughout: a nil checkpoint just means this message
		// cannot serve as a fork point.
		if h.checkpointer != nil && h.sandboxIDLookup != nil {
			checkpointCtx := context.WithoutCancel(h.ctx)
			if sandboxID, ok := h.sandboxIDLookup.BoundSandboxID(checkpointCtx, h.sessionID); ok {
				h.assistantMessage.SandboxCheckpoint = h.checkpointer.Checkpoint(
					checkpointCtx, h.sessionID, sandboxID, h.assistantMessageID,
				)
			}
		}

		// Child files already exist in storage. Attach them through the same
		// message-owned artifact path as local files, even without a sandbox.
		delegated, _ := data.Artifacts.(types.MessageArtifacts)
		delegated = delegated.Live()
		h.assistantMessage.Artifacts = mergeArtifactLists(h.assistantMessage.Artifacts, delegated)
		h.artifactCollector.BindArtifactsToMessage(context.WithoutCancel(h.ctx), h.assistantMessageID, delegated)

		// Drain skill-generated files from the sandbox into persistent
		// storage. Best-effort: any failure is logged and the turn is
		// persisted without artifacts. Collect is a no-op when either the
		// collector wasn't wired in, no sandbox is bound, or no files were
		// produced — those cases must not disturb the completion path.
		// A suspended run collects when its resumed run completes.
		//
		// Layouts without a separate output tree must not be collected
		// (scanning Root would upload the whole project). Remote backends keep
		// skills.ArtifactOutputDir(), or layout.OutputDir when advertised.
		var previous types.MessageArtifacts
		if h.artifactCollector != nil && suspended == nil {
			collectCtx := context.WithoutCancel(h.ctx)
			var artifacts types.MessageArtifacts
			if collectDir, skip := h.artifactCollector.CollectTarget(collectCtx, h.sessionID); !skip {
				if collectDir == "" {
					collectDir = skills.ArtifactOutputDir()
				}
				var err error
				artifacts, err = h.artifactCollector.CollectWithNotify(
					collectCtx,
					h.sessionID,
					h.assistantMessageID,
					h.tenantID,
					collectDir,
					h.emitArtifactsPending,
				)
				if err != nil {
					logger.GetLogger(h.ctx).Warnf(
						"artifact collect failed session=%s message=%s: %v",
						h.sessionID, h.assistantMessageID, err,
					)
				}
			}

			// Resolve the files the answer names against this turn's artifacts
			// AND the ones already recorded for the session.
			//
			// A turn can legitimately reference a file it did not regenerate.
			// The first turn after a session fork is restored to the fork point,
			// so every unchanged file is de-duplicated out of `artifacts` — yet
			// the model still writes `sandbox:<name>` for it. Gating the
			// rewrite on `artifacts` alone would leave those references
			// unnormalized, and the client resolves names only against the
			// message's own artifact list, so they would render as missing
			// files.
			// KnownArtifacts is oldest-first. Name matching is first-wins, so
			// this turn shadows a regenerated file, then the latest known
			// version (the fork-point file) beats earlier ones of the same name.
			known := h.artifactCollector.SessionArtifacts(collectCtx, h.sessionID)
			referenced := referencedArtifacts(
				h.assistantMessage.Content,
				mergeArtifactLists(artifacts, artifactsNewestFirst(known)),
			)
			previous = historyOnlyArtifacts(referenced, artifacts)

			if attached := mergeArtifactLists(h.assistantMessage.Artifacts, artifacts, referenced); len(attached) > 0 {
				h.assistantMessage.Artifacts = attached
				// The answer text names generated files the way the model saw
				// them in the sandbox. Bind those names to artifact indices now
				// that the index space is final, so a reloaded conversation
				// renders them instead of showing a broken link.
				h.assistantMessage.Content = rewriteArtifactReferences(
					h.assistantMessage.Content, attached,
				)
				logger.GetLogger(h.ctx).Infof(
					"artifact collect attached %d file(s) to message=%s session=%s",
					len(attached), h.assistantMessageID, h.sessionID,
				)
			}
			// A reused reference is owned by this message too, so deleting the
			// message that first produced the file cannot invalidate it.
			h.artifactCollector.BindArtifactsToMessage(collectCtx, h.assistantMessageID, previous)
		}
		h.assistantMessage.Content = rewriteArtifactReferences(h.assistantMessage.Content, h.assistantMessage.Artifacts)
		h.assistantMessage.Content = types.ClarifyArtifactVersions(h.assistantMessage.Content,
			h.assistantMessage.Artifacts, previous, types.LanguageFromContextOrDefault(h.ctx))
	}

	// Fallback: if no answer events were streamed but we have a final answer,
	// emit it as answer events so the frontend can render it properly.
	// This guards against edge cases where the LLM stops without calling final_answer.
	if suspended == nil && h.finalAnswer == "" && data.FinalAnswer != "" {
		logger.GetLogger(h.ctx).Warnf(
			"No answer events were streamed, emitting fallback answer (len=%d). "+
				"This typically happens when: (1) model stopped naturally and content was sent as thought events, "+
				"or (2) Ollama model returned tool calls non-incrementally. "+
				"total_steps=%d, total_duration_ms=%d",
			len(data.FinalAnswer), data.TotalSteps, data.TotalDurationMs,
		)
		fallbackID := fmt.Sprintf("answer-fallback-%d", time.Now().UnixMilli())
		if err := h.streamManager.AppendEvent(h.ctx, h.sessionID, h.assistantMessageID, interfaces.StreamEvent{
			ID:        fallbackID,
			Type:      types.ResponseTypeAnswer,
			Content:   data.FinalAnswer,
			Done:      false,
			Timestamp: time.Now(),
			Data: map[string]interface{}{
				"event_id":    fallbackID,
				"is_fallback": true,
			},
		}); err != nil {
			logger.GetLogger(h.ctx).Errorf("Append fallback answer event failed: %v", err)
		}
		if err := h.streamManager.AppendEvent(h.ctx, h.sessionID, h.assistantMessageID, interfaces.StreamEvent{
			ID:        fallbackID,
			Type:      types.ResponseTypeAnswer,
			Content:   "",
			Done:      true,
			Timestamp: time.Now(),
			Data: map[string]interface{}{
				"event_id":    fallbackID,
				"is_fallback": true,
			},
		}); err != nil {
			logger.GetLogger(h.ctx).Errorf("Append fallback answer done event failed: %v", err)
		}
	}

	// Prepare completion metadata. Publishing must wait for the caller to save
	// Content/AgentSteps/Artifacts: message-scoped file requests authorize against
	// that persisted output as soon as the client receives this event.
	completeData := map[string]interface{}{
		"total_steps":       data.TotalSteps,
		"total_duration_ms": data.TotalDurationMs,
		"final_content":     h.assistantMessage.Content,
	}
	// Attach the freshly-collected artifacts so the frontend can render the
	// download button without waiting for a page refresh. We strip the
	// storage URL and any other server-only fields via publicArtifactViews
	// — clients only ever download through /artifacts/:index which enforces
	// tenant ownership.
	if len(h.assistantMessage.Artifacts) > 0 {
		completeData["artifacts"] = publicArtifactViews(h.assistantMessage.Artifacts)
	}
	// Carry the turn's aggregated LLM usage both inside data (map consumers)
	// and on the typed event field, which buildStreamResponse promotes to the
	// response's top-level usage.
	turnUsage, _ := data.Usage.(*types.TokenUsage)
	if turnUsage != nil {
		completeData["usage"] = turnUsage
	}
	// The chat model that produced the usage, so a consumer can price it.
	if data.ModelID != "" {
		completeData["model_id"] = data.ModelID
	}
	if suspended != nil {
		completeData["suspended"] = suspended
	}
	h.completionEvent = &interfaces.StreamEvent{
		ID:        evt.ID,
		Type:      types.ResponseTypeComplete,
		Content:   "",
		Done:      true,
		Timestamp: time.Now(),
		Data:      completeData,
		Usage:     turnUsage,
	}

	return nil
}

// An engine can emit its completion and then report an execution error;
// AgentQA may also return nil after emitting that error. Observe a stop at
// finalization independently of whether the failure needs a new completion.
// Only execution-error turns need this additional shared-stream read.
func (h *AgentStreamHandler) observeStopAfterExecutionError() {
	h.mu.Lock()
	hasError := h.agentExecutionError != nil
	h.mu.Unlock()
	if hasError {
		h.observeAcceptedStop()
	}
}

// prepareServiceFailure supplies the missing terminal event after AgentQA
// returns with an execution error but no completion (including failed setup
// and resume preflight). The engine's own completion always takes precedence.
func (h *AgentStreamHandler) prepareServiceFailure() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ctx.Err() != nil || h.agentExecutionError == nil || h.completionEvent != nil || h.suspension != nil {
		return false
	}
	// Use the same error the caller already sent to the stream, not provider
	// response metadata. A resumed turn may have content from before failure.
	errorContent := strings.TrimSpace(*h.agentExecutionError)
	if errorContent == "" {
		errorContent = quickAnswerFailureContent
	}
	if strings.TrimSpace(h.assistantMessage.Content) != "" {
		h.assistantMessage.Content += "\n\n" + errorContent
	} else {
		h.assistantMessage.Content = errorContent
	}
	h.assistantMessage.RunState = ""
	h.completionEvent = &interfaces.StreamEvent{
		ID:        uuid.NewString(),
		Type:      types.ResponseTypeComplete,
		Done:      true,
		Timestamp: time.Now(),
		Data: map[string]interface{}{
			"total_steps":       0,
			"total_duration_ms": 0,
			"final_content":     h.assistantMessage.Content,
		},
	}
	return true
}

// prepareStoppedMessage preserves partial output if the engine did not send
// its own completion (which otherwise already placed the answer on the row).
func (h *AgentStreamHandler) prepareStoppedMessage() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.completionEvent == nil {
		h.assistantMessage.Content += h.finalAnswer
		h.assistantMessage.RunState = ""
	}
}

// publishCompletion is called only after UpdateMessage succeeds. Keep it
// separate from handleComplete so steering handoff and final persistence retain
// their existing order, including on cancellation and quick-answer turns.
func (h *AgentStreamHandler) publishCompletion(ctx context.Context) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.completionEvent == nil {
		return nil
	}
	if s := h.suspension; s != nil {
		if err := h.streamManager.AppendEvent(ctx, h.sessionID, h.assistantMessageID, interfaces.StreamEvent{
			ID:        "suspended-" + s.PromptID,
			Type:      types.ResponseTypeRunSuspended,
			Timestamp: time.Now(),
			Data: map[string]interface{}{
				"pending_id": s.PromptID,
				"kind":       s.Kind,
				"expires_at": s.ExpiresAt,
			},
		}); err != nil {
			return err
		}
	}
	if err := h.streamManager.AppendEvent(ctx, h.sessionID, h.assistantMessageID, *h.completionEvent); err != nil {
		return err
	}
	h.completionEvent = nil
	return nil
}

// Suspension reports the prompt the run ended waiting on, or nil when the
// run finished.
func (h *AgentStreamHandler) Suspension() *types.PromptSuspension {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.suspension
}

// emitArtifactsPending tells the live UI that sandbox files exist and are
// being uploaded. It must not take h.mu — Collect calls it while
// handleComplete already holds the lock.
func (h *AgentStreamHandler) emitArtifactsPending(count int) {
	if h == nil || h.streamManager == nil || count <= 0 {
		return
	}
	if err := h.streamManager.AppendEvent(h.ctx, h.sessionID, h.assistantMessageID, interfaces.StreamEvent{
		ID:        fmt.Sprintf("artifacts-pending-%d", time.Now().UnixMilli()),
		Type:      types.ResponseTypeArtifactsPending,
		Timestamp: time.Now(),
		Data: map[string]interface{}{
			"count": count,
		},
	}); err != nil {
		logger.GetLogger(h.ctx).Warnf(
			"append artifacts_pending failed session=%s message=%s: %v",
			h.sessionID, h.assistantMessageID, err,
		)
	}
}

// publicArtifactViews returns a redacted view of the artifact list suitable
// for direct serialization onto the SSE stream. The physical storage path is
// stripped; the resource handle is kept because it is what the answer body
// references, and the frontend needs it to tie an inline reference to the file
// it names. Bytes are fetched through /artifacts/:index/download.
func publicArtifactViews(list types.MessageArtifacts) []map[string]interface{} {
	out := make([]map[string]interface{}, 0, len(list))
	for i, a := range list {
		out = append(out, map[string]interface{}{
			"index":       i,
			"handle":      artifactHandle(a),
			"file_name":   a.FileName,
			"file_type":   a.FileType,
			"file_size":   a.FileSize,
			"source_path": a.SourcePath,
			"mod_time":    a.ModTime,
			"created_at":  a.CreatedAt,
		})
	}
	return out
}

// handleCommandOutput forwards UI-only progress without adding partial output
// to the model conversation or completing the tool call.
func (h *AgentStreamHandler) handleCommandOutput(_ context.Context, evt event.Event) error {
	data, ok := evt.Data.(event.CommandOutputData)
	if !ok || data.ToolCallID == "" {
		return nil
	}
	return h.streamManager.AppendEvent(h.ctx, h.sessionID, h.assistantMessageID, interfaces.StreamEvent{
		ID: evt.ID, Type: types.ResponseTypeCommandOutput, Timestamp: time.Now(),
		Data: map[string]interface{}{
			"tool_call_id": data.ToolCallID, "command": data.Command,
			"started_at": data.StartedAt, "output": data.Output, "done": data.Done,
		},
	})
}
