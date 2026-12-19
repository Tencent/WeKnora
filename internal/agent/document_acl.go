package agent

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
)

var errAgentDocumentAccess = errors.New(event.DocumentAccessChangedMessage)

func agentExecutionError(sessionID string, err error) event.ErrorData {
	data := event.ErrorData{Error: err.Error(), Stage: "agent_execution", SessionID: sessionID}
	if errors.Is(err, errAgentDocumentAccess) {
		data.ErrorCode = event.ErrorCodeDocumentAccessChanged
	}
	return data
}

// SetDocumentAccessChecker installs the live document authorization check for
// the model rounds and the compactor of this execution.
func (e *AgentEngine) SetDocumentAccessChecker(check func(context.Context, string, string) (bool, error)) {
	e.checkDocumentAccess = check
	e.documentSources = make(map[types.ToolDocumentSource]struct{})
	if e.compactor != nil {
		e.compactor.SetModelAdmissionCheck(e.checkModelDocuments)
	}
}

// AddHistoricalDocumentSources records authorized inputs supplied with the
// next execution, so the engine can detect a later change to their access.
func (e *AgentEngine) AddHistoricalDocumentSources(sources []types.ToolDocumentSource) {
	e.historicalDocuments = append(e.historicalDocuments, sources...)
}

func (e *AgentEngine) recordDocumentSources(result *types.ToolResult) {
	if e.documentSources == nil || result == nil {
		return
	}
	for _, source := range result.DocumentSources {
		e.documentSources[source] = struct{}{}
	}
}

func (e *AgentEngine) checkModelDocuments(ctx context.Context) error {
	// Keep the source set after compaction: summaries and later reasoning
	// can still be derived from a document whose tool message was dropped.
	for source := range e.documentSources {
		if !e.documentSourceAllowed(ctx, source) {
			return errAgentDocumentAccess
		}
	}
	return nil
}

func (e *AgentEngine) documentSourceAllowed(ctx context.Context, source types.ToolDocumentSource) bool {
	if source.KnowledgeBaseID == "" || source.KnowledgeID == "" || e.checkDocumentAccess == nil {
		return false
	}
	allowed, err := e.checkDocumentAccess(ctx, source.KnowledgeBaseID, source.KnowledgeID)
	return err == nil && allowed
}

// authorizeToolOutcome replaces the whole result so none of its body,
// references or structured data enters the live events or the transcript.
func (e *AgentEngine) authorizeToolOutcome(ctx context.Context, call types.ToolCall) types.ToolCall {
	if e.documentSources == nil || call.Result == nil {
		return call
	}
	result := call.Result
	if result.DocumentSources == nil && result.Success {
		if agenttools.IsNativeDocumentResultTool(call.Name) {
			call.Result = &types.ToolResult{Error: errAgentDocumentAccess.Error()}
		}
		return call
	}
	for _, source := range result.DocumentSources {
		if !e.documentSourceAllowed(ctx, source) {
			call.Result = &types.ToolResult{Error: errAgentDocumentAccess.Error()}
			break
		}
	}
	return call
}

func (e *AgentEngine) snapshotDocumentSources(pending []types.ToolCall) []types.ToolDocumentSource {
	if e.documentSources == nil {
		return nil
	}
	sources := maps.Clone(e.documentSources)
	// A tool may have completed before a later call in the same round paused.
	// Those results have not been appended to the transcript yet.
	for _, call := range pending {
		if call.Result == nil {
			continue
		}
		for _, source := range call.Result.DocumentSources {
			sources[source] = struct{}{}
		}
	}
	return slices.AppendSeq(make([]types.ToolDocumentSource, 0, len(sources)), maps.Keys(sources))
}

func (e *AgentEngine) restoreDocumentSources(ctx context.Context, snapshot *RunSnapshot) error {
	if e.documentSources == nil {
		return nil
	}
	if snapshot.DocumentSources == nil {
		for _, step := range snapshot.DisplaySteps() {
			for _, call := range step.ToolCalls {
				mayContainDocuments := kbToolNames[call.Name] || agenttools.IsNativeDocumentResultTool(call.Name)
				if mayContainDocuments && call.Result != nil && call.Result.Success {
					return errAgentDocumentAccess
				}
			}
		}
	}
	for _, source := range snapshot.DocumentSources {
		e.documentSources[source] = struct{}{}
	}
	if err := e.checkModelDocuments(ctx); err != nil {
		return err
	}
	if snapshot.DocumentSources != nil {
		// ToolResult omits its private live sources from JSON. Bind the
		// verified snapshot source set to restored native results so they
		// keep their authorization provenance if this turn suspends again.
		for _, step := range snapshot.DisplaySteps() {
			for _, call := range step.ToolCalls {
				if call.Result != nil && agenttools.IsNativeDocumentResultTool(call.Name) {
					call.Result.DocumentSources = snapshot.DocumentSources
				}
			}
		}
	}
	return nil
}

// EnableAnswerSourceRecording opts in a session turn whose caller has verified
// the supplied history and ruled out opaque request inputs.
func (e *AgentEngine) EnableAnswerSourceRecording() {
	e.recordAnswerSources = true
}

func (e *AgentEngine) recordPromptDocumentSources() {
	record := func(kb, id string) {
		e.documentSources[types.ToolDocumentSource{KnowledgeBaseID: kb, KnowledgeID: id}] = struct{}{}
	}
	recordSelected := func(doc *SelectedDocumentInfo) {
		if doc != nil {
			record(doc.KnowledgeBaseID, doc.KnowledgeID)
		}
	}
	for _, kb := range e.knowledgeBasesInfo {
		if kb == nil {
			continue
		}
		visible := min(promptRecentDocumentLimit, len(kb.RecentDocs))
		if kb.Profile != nil || kb.DocCount > visible {
			e.answerSourcesKnown = false
		}
		for _, doc := range kb.RecentDocs[:visible] {
			record(firstNonEmptyAgent(doc.KnowledgeBaseID, kb.ID), doc.KnowledgeID)
		}
	}
	for _, doc := range e.selectedDocs {
		recordSelected(doc)
	}
	if e.questionOrigin != nil {
		recordSelected(e.questionOrigin.Document)
	}
	if page := e.pageContext; page != nil {
		recordSelected(page.Document)
		if page.Selection != nil || page.WikiPage != nil || len(page.WikiIssues) != 0 {
			e.answerSourcesKnown = false
		}
	}
}

func knownAnswerToolInputs(call types.ToolCall) bool {
	if call.Target != nil || call.Result == nil {
		return false
	}
	switch agenttools.SuccessorToolName(call.Name) {
	case agenttools.ToolAskUser:
		return true
	case agenttools.ToolReadDocument, agenttools.ToolSearchKnowledge, agenttools.ToolSearchConversations:
		return call.Result.DocumentSources != nil
	default:
		// Tool output can include upstream documents, aggregated counts,
		// stored conversations or sandbox data without a complete source set.
		return false
	}
}

func (e *AgentEngine) answerDocumentProvenance(
	ctx context.Context, state *types.AgentState, steps []types.AgentStep,
) *types.MessageDocumentProvenance {
	if !e.answerSourcesKnown || len(e.progress.collaborationDeliveries) != 0 || !state.IsComplete ||
		state.Suspended != nil ||
		strings.TrimSpace(state.FinalAnswer) == "" {
		return nil
	}
	for _, step := range steps {
		if len(step.BackgroundInjections) != 0 {
			return nil
		}
		for _, call := range step.ToolCalls {
			if !knownAnswerToolInputs(call) {
				return nil
			}
			for _, source := range call.Result.DocumentSources {
				if _, tracked := e.documentSources[source]; !tracked {
					return nil
				}
			}
		}
	}
	if e.checkModelDocuments(ctx) != nil {
		return nil
	}
	return &types.MessageDocumentProvenance{
		Version: types.MessageDocumentSourceVersion,
		Sources: e.snapshotDocumentSources(nil),
	}
}
