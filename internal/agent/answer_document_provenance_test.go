package agent

import (
	"context"
	"encoding/json"
	"testing"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestAgentAnswerProvenanceRequiresAllSources(t *testing.T) {
	engine := newTestEngine(t, &mockChat{})
	direct := types.ToolDocumentSource{KnowledgeBaseID: "kb", KnowledgeID: "current"}
	prior := types.ToolDocumentSource{KnowledgeBaseID: "kb", KnowledgeID: "previous"}
	metadata := types.ToolDocumentSource{KnowledgeBaseID: "kb", KnowledgeID: "metadata"}
	revoked := ""
	engine.SetDocumentAccessChecker(func(_ context.Context, kb, id string) (bool, error) {
		return kb == "kb" && id != revoked, nil
	})
	engine.EnableAnswerSourceRecording()
	engine.AddHistoricalDocumentSources([]types.ToolDocumentSource{prior})
	engine.selectedDocs = []*SelectedDocumentInfo{{KnowledgeBaseID: "kb", KnowledgeID: "metadata"}}
	state := &types.AgentState{IsComplete: true, FinalAnswer: "answer"}
	engine.beginTurn("question", nil, state)
	step := types.AgentStep{ToolCalls: []types.ToolCall{{
		Name:   agenttools.ToolReadDocument,
		Result: &types.ToolResult{Success: true, DocumentSources: []types.ToolDocumentSource{direct}},
	}}}
	engine.appendToolResults(nil, step)

	proof := engine.answerDocumentProvenance(t.Context(), state, []types.AgentStep{step})
	require.NotNil(t, proof)
	require.ElementsMatch(t, []types.ToolDocumentSource{direct, prior, metadata}, proof.Sources)

	revoked = "previous"
	require.Nil(t, engine.answerDocumentProvenance(t.Context(), state, []types.AgentStep{step}))
	revoked = ""
	state.Suspended = &types.PromptSuspension{}
	require.Nil(t, engine.answerDocumentProvenance(t.Context(), state, []types.AgentStep{step}))
	state.Suspended = nil

	opaque := types.AgentStep{ToolCalls: []types.ToolCall{{
		Name: agenttools.ToolSearchConversations, Result: &types.ToolResult{Success: true},
	}}}
	// A terminal tool can be stored without being appended to model history.
	require.Nil(t, engine.answerDocumentProvenance(t.Context(), state, []types.AgentStep{step, opaque}))
	engine.appendToolResults(nil, opaque)
	require.Nil(t, engine.answerDocumentProvenance(t.Context(), state, []types.AgentStep{step, opaque}))
}

func TestAgentAnswerProvenanceRepresentsVerifiedEmptySources(t *testing.T) {
	engine := newTestEngine(t, &mockChat{})
	engine.SetDocumentAccessChecker(func(context.Context, string, string) (bool, error) {
		t.Fatal("a document-free answer should not query document access")
		return false, nil
	})
	state := &types.AgentState{IsComplete: true, FinalAnswer: "answer"}
	engine.beginTurn("question", nil, state)
	require.Nil(t, engine.answerDocumentProvenance(t.Context(), state, nil))
	engine.EnableAnswerSourceRecording()
	engine.beginTurn("question", nil, state)
	require.Equal(t, &types.MessageDocumentProvenance{
		Version: types.MessageDocumentSourceVersion,
		Sources: []types.ToolDocumentSource{},
	}, engine.answerDocumentProvenance(t.Context(), state, nil))
}

func TestAgentAnswerProvenanceOnResumeRequiresKnownSnapshot(t *testing.T) {
	source := types.ToolDocumentSource{KnowledgeBaseID: "kb", KnowledgeID: "previous"}
	snapshot := RunSnapshot{
		Version:         RunSnapshotVersion,
		Query:           "question",
		DocumentSources: []types.ToolDocumentSource{source},
		PendingRound: PendingRound{Calls: []PendingCall{{
			ID: "ask", Name: agenttools.ToolAskUser, Arguments: "{}",
		}}},
	}
	for _, known := range []bool{false, true} {
		snapshot.AnswerSourcesKnown = known
		raw, err := json.Marshal(snapshot)
		require.NoError(t, err)

		engine := newTestEngine(t, &mockChat{responses: []mockResponse{{chunks: []types.StreamResponse{{
			ResponseType: types.ResponseTypeAnswer, Content: "answer", Done: true, FinishReason: "stop",
		}}}}})
		engine.SetDocumentAccessChecker(func(context.Context, string, string) (bool, error) { return true, nil })
		engine.EnableAnswerSourceRecording()
		engine.toolRegistry = agenttools.NewToolRegistry()
		engine.toolRegistry.RegisterTool(&suspendingTool{
			BaseTool: agenttools.NewBaseTool(agenttools.ToolAskUser, "", json.RawMessage(`{"type":"object"}`)),
		})
		var completion event.AgentCompleteData
		engine.eventBus.On(event.EventAgentComplete, func(_ context.Context, evt event.Event) error {
			completion = evt.Data.(event.AgentCompleteData)
			return nil
		})
		_, err = engine.Resume(t.Context(), "session", "answer", nil, raw, answeredPrompt("ask"))
		require.NoError(t, err)
		require.Equal(t, "answer", completion.FinalAnswer)
		if known {
			require.NotNil(t, completion.DocumentProvenance)
			require.Equal(t, []types.ToolDocumentSource{source}, completion.DocumentProvenance.Sources)
		} else {
			require.Nil(t, completion.DocumentProvenance)
		}
	}
}
