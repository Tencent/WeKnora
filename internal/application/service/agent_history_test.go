package service

import (
	"encoding/json"
	"testing"
	"time"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestBuildUserHistoryMessage_IgnoresLegacyRenderedContent verifies that old
// prompt/context snapshots never re-enter the current model context.
func TestBuildUserHistoryMessage_IgnoresLegacyRenderedContent(t *testing.T) {
	msg := &types.Message{
		Role:            "user",
		Content:         "what about the chart?",
		RenderedContent: "what about the chart? [augmented]",
		Images: types.MessageImages{
			{Caption: "a bar chart"},
		},
	}
	got := buildUserHistoryMessage(msg)
	assert.Equal(t, "user", got.Role)
	assert.Equal(t, "what about the chart?\n\n[用户上传图片内容]\na bar chart", got.Content)
	assert.NotContains(t, got.Content, "[augmented]")
}

func TestBuildUserHistoryMessage_FallsBackToContentWithCaptions(t *testing.T) {
	msg := &types.Message{
		Role:    "user",
		Content: "look at this",
		Images: types.MessageImages{
			{Caption: "a bar chart"},
			{Caption: "a pie chart"},
		},
	}
	got := buildUserHistoryMessage(msg)
	assert.Equal(t, "user", got.Role)
	assert.Equal(t, "look at this\n\n[用户上传图片内容]\na bar chart\na pie chart", got.Content)
}

// TestBuildUserHistoryMessage_AppendsAttachmentsWhenNoRenderedContent covers
// the Agent-mode multi-turn path: AgentQA does not persist RenderedContent, so
// the next turn's history must reconstruct the original attachment prompt from
// the stored Attachments column. Otherwise, follow-up questions like "what is
// in there?" lose all reference to the uploaded file.
func TestBuildUserHistoryMessage_AppendsAttachmentsWhenNoRenderedContent(t *testing.T) {
	msg := &types.Message{
		Role:    "user",
		Content: "summarize this",
		Attachments: types.MessageAttachments{
			{
				FileName: "report.pdf",
				FileType: ".pdf",
				FileSize: 2048,
				Content:  "hello world",
			},
		},
	}
	got := buildUserHistoryMessage(msg)
	assert.Equal(t, "user", got.Role)
	assert.Contains(t, got.Content, "summarize this")
	assert.Contains(t, got.Content, `<attachment index="1" name="report.pdf">`)
	assert.Contains(t, got.Content, "hello world")
}

// TestBuildUserHistoryMessage_RenderedContentRebuildsAttachment verifies that
// canonical attachment data is retained while the legacy rendered snapshot is
// discarded.
func TestBuildUserHistoryMessage_RenderedContentRebuildsAttachment(t *testing.T) {
	msg := &types.Message{
		Role:            "user",
		Content:         "summarize this",
		RenderedContent: "summarize this [with retrieval context already included]",
		Attachments: types.MessageAttachments{
			{FileName: "report.pdf", FileType: ".pdf", Content: "hello"},
		},
	}
	got := buildUserHistoryMessage(msg)
	assert.Contains(t, got.Content, "summarize this")
	assert.NotContains(t, got.Content, "[with retrieval context already included]")
	assert.Contains(t, got.Content, "<attachment")
}

// TestBuildAssistantHistoryMessages_NaturalFinishEmitsSingleAnswer covers the
// most common path: a turn with no tool calls (model answered directly). The
// result must be a single assistant message holding the canonical answer —
// duplicates would inflate token usage every turn.
func TestBuildAssistantHistoryMessages_NaturalFinishEmitsSingleAnswer(t *testing.T) {
	msg := &types.Message{
		Role:    "assistant",
		Content: "Hello, nice to meet you!",
		AgentSteps: types.AgentSteps{
			{Iteration: 0, Thought: "Hello, nice to meet you!", ToolCalls: nil},
		},
	}
	got := buildAssistantHistoryMessages(msg)
	if assert.Len(t, got, 1) {
		assert.Equal(t, "assistant", got[0].Role)
		assert.Equal(t, "Hello, nice to meet you!", got[0].Content)
		assert.Empty(t, got[0].ToolCalls)
	}
}

// TestBuildAssistantHistoryMessages_StripsThinkBlocks ensures the trailing
// final-answer assistant message has any <think>…</think> blocks stripped, so
// internal-reasoning text doesn't leak into the next turn's context.
func TestBuildAssistantHistoryMessages_StripsThinkBlocks(t *testing.T) {
	msg := &types.Message{
		Role:    "assistant",
		Content: "<think>plotting...</think>The answer is 42.",
	}
	got := buildAssistantHistoryMessages(msg)
	if assert.Len(t, got, 1) {
		assert.Equal(t, "The answer is 42.", got[0].Content)
	}
}

func TestAssistantHistoryScopesArtifactVersionsToHistoricalTurn(t *testing.T) {
	for _, labels := range [][2]string{
		{"本轮生成的文件", "该历史消息生成的文件"},
		{"File generated this turn", "File generated in that historical turn"},
	} {
		body := "Done.\n\n" + labels[0] + ": ![deck](resource://AbCdEfGhIjKlMnOpQrStUv)"
		message := &types.Message{Role: "assistant", Content: body}
		history := buildAssistantHistoryMessages(message)
		require.Len(t, history, 1)
		require.Contains(t, history[0].Content, labels[1]+": ![deck](resource://AbCdEfGhIjKlMnOpQrStUv)")
		require.Equal(t, body, message.Content, "stored display content must remain unchanged")
	}
	result := &types.ToolResult{Success: true, Output: "command completed", OutputFiles: []string{"sandbox:deck.pptx"}}
	require.Equal(t, "command completed", toolCallOutput(types.ToolCall{Name: agenttools.ToolShellExec, Result: result}))
	require.Contains(t, result.OutputFiles, "sandbox:deck.pptx")
}

// TestBuildAssistantHistoryMessages_ToolCallsExpandIntoOpenAIShape covers the
// option-B replay: non-terminal tool calls from AgentSteps become proper
// assistant_with_tool_calls + tool messages, and the canonical final answer is
// appended last. final_answer entries are filtered because they're terminal
// signals — the trailing assistant message already carries the answer.
func TestBuildAssistantHistoryMessages_ToolCallsExpandIntoOpenAIShape(t *testing.T) {
	msg := &types.Message{
		Role:    "assistant",
		Content: "Found 3 matches in the docs.",
		AgentSteps: types.AgentSteps{
			{
				Iteration: 0,
				Thought:   "Let me search.",
				ToolCalls: []types.ToolCall{
					{
						ID:   "call_1",
						Name: agenttools.ToolSearchKnowledge,
						Args: map[string]interface{}{"query": "foo"},
						Result: &types.ToolResult{
							Success: true,
							Output:  "doc A, doc B, doc C",
						},
					},
				},
			},
			{
				Iteration: 1,
				Thought:   "",
				ToolCalls: []types.ToolCall{
					{
						// Legacy persisted data: old conversations recorded a
						// final_answer terminal tool call. The filter still drops it.
						ID:     "call_2",
						Name:   "final_answer",
						Args:   map[string]interface{}{"answer": "Found 3 matches in the docs."},
						Result: &types.ToolResult{Success: true},
					},
				},
			},
		},
	}
	got := buildAssistantHistoryMessages(msg)
	if !assert.Len(t, got, 3) {
		return
	}
	// 1. assistant message announcing the tool call
	assert.Equal(t, "assistant", got[0].Role)
	assert.Equal(t, "Let me search.", got[0].Content)
	if assert.Len(t, got[0].ToolCalls, 1) {
		assert.Equal(t, "call_1", got[0].ToolCalls[0].ID)
		assert.Equal(t, agenttools.ToolSearchKnowledge, got[0].ToolCalls[0].Function.Name)
		assert.Contains(t, got[0].ToolCalls[0].Function.Arguments, "foo")
	}
	// 2. tool result paired with the call ID
	assert.Equal(t, "tool", got[1].Role)
	assert.Equal(t, "call_1", got[1].ToolCallID)
	assert.Equal(t, "doc A, doc B, doc C", got[1].Content)
	// 3. canonical final answer (final_answer tool call itself was filtered)
	assert.Equal(t, "assistant", got[2].Role)
	assert.Equal(t, "Found 3 matches in the docs.", got[2].Content)
	assert.Empty(t, got[2].ToolCalls)
}

// A fast-answer turn persists its retrieval stages so the UI can redraw the
// timeline after a reload. Those calls came from the pipeline, not the model, so
// replaying them would hand the model tool calls it never made — and, in a
// KnowledgeQA turn, tools it was never offered.
func TestBuildAssistantHistoryMessages_SkipsPipelineTimelineToolCalls(t *testing.T) {
	msg := &types.Message{
		Role:    "assistant",
		Content: "你好！很高兴见到你。",
		AgentSteps: types.AgentSteps{
			{
				Iteration: 0,
				ToolCalls: []types.ToolCall{
					{
						ID:     types.PipelineToolCallIDPrefix + "abc",
						Name:   agenttools.ToolSearchKnowledge,
						Args:   map[string]interface{}{"query": "你好"},
						Result: &types.ToolResult{Success: true, Output: "未检索到相关内容"},
					},
				},
			},
		},
	}
	got := buildAssistantHistoryMessages(msg)
	if !assert.Len(t, got, 1) {
		return
	}
	assert.Equal(t, "assistant", got[0].Role)
	assert.Equal(t, "你好！很高兴见到你。", got[0].Content)
	assert.Empty(t, got[0].ToolCalls)
}

// TestBuildAssistantHistoryMessages_ToolFailureSurfacesAsError ensures a
// historical failed tool call is replayed as an "Error: …" tool message so the
// model can see (and avoid retrying) the same failure path.
func TestBuildAssistantHistoryMessages_ToolFailureSurfacesAsError(t *testing.T) {
	msg := &types.Message{
		Role:    "assistant",
		Content: "Sorry, I could not complete the search.",
		AgentSteps: types.AgentSteps{
			{
				Iteration: 0,
				Thought:   "Trying search.",
				ToolCalls: []types.ToolCall{
					{
						ID:   "call_err",
						Name: agenttools.ToolSearchKnowledge,
						Args: map[string]interface{}{"query": "x"},
						Result: &types.ToolResult{
							Success: false,
							Error:   "kb unreachable",
						},
					},
				},
			},
		},
	}
	got := buildAssistantHistoryMessages(msg)
	if !assert.Len(t, got, 3) {
		return
	}
	assert.Equal(t, chat.Message{
		Role:       "tool",
		Content:    "Error: kb unreachable",
		ToolCallID: "call_err",
		Name:       agenttools.ToolSearchKnowledge,
	}, got[1])
}

func TestBuildAssistantHistoryMessages_SkillScriptFailureKeepsStdout(t *testing.T) {
	stdout := `{"chart":{"success":false,"error":{"error":"X轴字段不存在：工作项目"}}}`
	msg := &types.Message{
		Role:    "assistant",
		Content: "I will retry with a different axis.",
		AgentSteps: types.AgentSteps{
			{
				Iteration: 0,
				Thought:   "Plot the chart.",
				ToolCalls: []types.ToolCall{
					{
						ID:   "call_skill",
						Name: agenttools.LegacyToolExecuteSkillScript,
						Args: map[string]interface{}{"skill_name": "smart-charts", "script_path": "scripts/cli.py"},
						Result: &types.ToolResult{
							Success: false,
							Output:  "=== Script Execution ===\n" + stdout,
							Error:   "Script exited with code 1",
							Data: map[string]interface{}{
								"display_type": "shell_exec",
								"stdout":       stdout,
								"exit_code":    1,
							},
						},
					},
				},
			},
		},
	}
	got := buildAssistantHistoryMessages(msg)
	require.Len(t, got, 3)
	assert.Equal(t, "tool", got[1].Role)
	assert.Contains(t, got[1].Content, "X轴字段不存在：工作项目")
	assert.Contains(t, got[1].Content, "Error: Script exited with code 1")
}

// A steered turn has more than one user message: the original question plus
// whatever the user injected while the agent was working, all sharing the
// run's request ID. Replaying only one of them would hand the next turn a
// conversation that never happened — typically losing the original question,
// since the injected message is the newer row.
func TestBuildTurnBodyMessages_KeepsMidRunUsersInPlace(t *testing.T) {
	firstStep := time.Date(2026, 9, 4, 10, 0, 0, 0, time.UTC)
	secondStep := firstStep.Add(2 * time.Minute)

	assistant := &types.Message{
		Role:    "assistant",
		Content: "Both are covered in the guide.",
		AgentSteps: types.AgentSteps{
			{
				Iteration: 0,
				Thought:   "Search for A.",
				Timestamp: firstStep,
				ToolCalls: []types.ToolCall{{
					ID:     "call_a",
					Name:   agenttools.ToolSearchKnowledge,
					Args:   map[string]interface{}{"query": "A"},
					Result: &types.ToolResult{Success: true, Output: "found A"},
				}},
			},
			{
				Iteration: 1,
				Thought:   "Now search for B.",
				Timestamp: secondStep,
				ToolCalls: []types.ToolCall{{
					ID:     "call_b",
					Name:   agenttools.ToolSearchKnowledge,
					Args:   map[string]interface{}{"query": "B"},
					Result: &types.ToolResult{Success: true, Output: "found B"},
				}},
			},
		},
	}
	midRun := []*types.Message{{
		Role:      "user",
		Content:   "also check B",
		CreatedAt: firstStep.Add(time.Minute),
	}}

	got := buildTurnBodyMessages(assistant, midRun)
	require.Len(t, got, 6)

	assert.Equal(t, "assistant", got[0].Role)
	assert.Equal(t, "tool", got[1].Role)
	assert.Equal(t, "found A", got[1].Content)

	// The injected message belongs between the round it interrupted and the
	// round it caused, not bolted onto either end.
	assert.Equal(t, chat.Message{Role: "user", Content: types.SteerMessageContent("also check B")}, got[2])

	assert.Equal(t, "assistant", got[3].Role)
	assert.Equal(t, "tool", got[4].Role)
	assert.Equal(t, "found B", got[4].Content)
	assert.Equal(t, chat.Message{Role: "assistant", Content: "Both are covered in the guide."}, got[5])
}

// A message injected after the last tool round still has to appear before the
// answer, or the turn reads as if the agent answered a question it was never
// asked.
func TestBuildTurnBodyMessages_LateMidRunUserPrecedesAnswer(t *testing.T) {
	step := time.Date(2026, 9, 4, 10, 0, 0, 0, time.UTC)
	assistant := &types.Message{
		Role:    "assistant",
		Content: "Here you go.",
		AgentSteps: types.AgentSteps{{
			Iteration: 0,
			Timestamp: step,
			ToolCalls: []types.ToolCall{{
				ID:     "call_a",
				Name:   agenttools.ToolSearchKnowledge,
				Result: &types.ToolResult{Success: true, Output: "found"},
			}},
		}},
	}
	midRun := []*types.Message{{
		Role:      "user",
		Content:   "and keep it short",
		CreatedAt: step.Add(time.Minute),
	}}

	got := buildTurnBodyMessages(assistant, midRun)
	require.Len(t, got, 4)
	assert.Equal(t, chat.Message{Role: "user", Content: types.SteerMessageContent("and keep it short")}, got[2])
	assert.Equal(t, chat.Message{Role: "assistant", Content: "Here you go."}, got[3])
}

func TestRetiredDatabaseQueryOnlyRemainsInStoredHistory(t *testing.T) {
	query := types.ToolCall{
		ID: "past", Name: "database_query",
		Args: map[string]any{"sql": "SELECT 1"},
		Result: &types.ToolResult{Success: true, Output: "old data", Data: map[string]any{
			"display_type": "database_query", "rows": []map[string]any{{"count": 1}},
		}},
	}
	step := types.AgentStep{ToolCalls: []types.ToolCall{query}}
	require.Empty(t, buildAgentStepMessages(step))
	step.ToolCalls = append(step.ToolCalls, types.ToolCall{
		ID: "reader", Name: agenttools.ToolReadDocument, Result: &types.ToolResult{Success: true, Output: "page"},
	})
	msgs := buildAgentStepMessages(step)
	require.Len(t, msgs, 2)
	require.Len(t, msgs[0].ToolCalls, 1)
	require.Equal(t, "reader", msgs[0].ToolCalls[0].ID)
	require.Equal(t, "reader", msgs[1].ToolCallID)
	require.Equal(t, "page", msgs[1].Content)
	require.Equal(t, "SELECT 1", step.ToolCalls[0].Args["sql"])
	require.Equal(t, []map[string]any{{"count": 1}}, step.ToolCalls[0].Result.Data["rows"])
}

func TestFilterNonTerminalToolCalls(t *testing.T) {
	in := []types.ToolCall{
		{Name: agenttools.ToolSearchKnowledge},
		{Name: "final_answer"},
		{Name: agenttools.ToolWebSearch},
	}
	out := filterNonTerminalToolCalls(in)
	if assert.Len(t, out, 2) {
		assert.Equal(t, agenttools.ToolSearchKnowledge, out[0].Name)
		assert.Equal(t, agenttools.ToolWebSearch, out[1].Name)
	}
}

// TestBuildAssistantHistoryMessages_ReplaysReasoningContent guards the
// cross-turn replay path: AgentStep.ReasoningContent persisted on a prior turn
// must be re-attached to the rebuilt assistant message, otherwise MiMo and
// DeepSeek thinking-mode reject the next turn with HTTP 400 (issue #1302).
func TestBuildAssistantHistoryMessages_ReplaysReasoningContent(t *testing.T) {
	msg := &types.Message{
		Role:    "assistant",
		Content: "Found 3 matches in the docs.",
		AgentSteps: types.AgentSteps{
			{
				Iteration:        0,
				Thought:          "Let me search.",
				ReasoningContent: "model's chain of thought",
				ReplayModelKey:   "signed-backup",
				ToolCalls: []types.ToolCall{{
					ID:               "call_1",
					Name:             agenttools.ToolSearchKnowledge,
					Args:             map[string]interface{}{"query": "foo"},
					ProviderMetadata: types.ToolCallMetadata{"google": json.RawMessage(`{"thought_signature":"gemini-history-signature"}`)},
					Result: &types.ToolResult{
						Success: true,
						Output:  "doc A",
					},
				}},
			},
		},
	}
	got := buildAssistantHistoryMessages(msg)
	if !assert.Len(t, got, 3) {
		return
	}
	assert.Equal(t, "model's chain of thought", got[0].ReasoningContent,
		"reasoning_content from AgentStep must be replayed onto the rebuilt assistant message "+
			"so MiMo/DeepSeek thinking-mode does not 400 on multi-turn (issue #1302)")
	require.Len(t, got[0].ToolCalls, 1)
	assert.Equal(t, "signed-backup", got[0].ReplayModelKey)
	assert.JSONEq(t, `{"thought_signature":"gemini-history-signature"}`,
		string(got[0].ToolCalls[0].ProviderMetadata["google"]))
	// Tool message and final answer message must NOT carry reasoning_content.
	assert.Empty(t, got[1].ReasoningContent)
	assert.Empty(t, got[2].ReasoningContent)
}

// TestBuildAssistantHistoryMessages_ReplaysFinalAnswerReasoning covers the
// common shape the tool-round replay missed: a turn that ends with a plain
// answer and no tool calls.
//
// The engine records that closing round as an ordinary step, artifacts and
// all, but buildAgentStepMessages emits nothing for a step without tool calls,
// so everything the provider needs back — the OpenAI Responses encrypted
// reasoning items, a DeepSeek/MiMo reasoning_content, an Anthropic thinking
// signature — used to end at the turn boundary.
func TestBuildAssistantHistoryMessages_ReplaysFinalAnswerReasoning(t *testing.T) {
	items := json.RawMessage(`[{"type":"reasoning","id":"rs_1","encrypted_content":"opaque"}]`)
	msg := &types.Message{
		Role:    "assistant",
		Content: "<think>leaked</think>The answer is 42.",
		AgentSteps: types.AgentSteps{
			{
				Iteration:          0,
				Thought:            "The answer is 42.",
				ReasoningContent:   "checking the arithmetic",
				ReasoningSignature: "sig-1",
				ReplayModelKey:     "backup",
				ReasoningMetadata:  types.ProviderMetadata{"openai_responses_reasoning": items},
			},
		},
	}
	got := buildAssistantHistoryMessages(msg)
	require.Len(t, got, 1)
	assert.Equal(t, "assistant", got[0].Role)
	// The think tags stay out of the visible answer; the artifacts ride in
	// their own fields, which is where the providers read them.
	assert.Equal(t, "The answer is 42.", got[0].Content)
	assert.Equal(t, "checking the arithmetic", got[0].ReasoningContent)
	assert.Equal(t, "backup", got[0].ReplayModelKey)
	assert.Equal(t, "sig-1", got[0].ReasoningSignature)
	assert.JSONEq(t, string(items), string(got[0].ReasoningMetadata["openai_responses_reasoning"]))
}

// TestBuildAssistantHistoryMessages_FinalAnswerDoesNotDuplicateReasoning pins
// the other half: artifacts buildAgentStepMessages already replayed must not be
// repeated on the final message. A round that issued tool calls, and a round
// whose text was already emitted as an intermediate answer, both carry their
// own assistant message.
func TestBuildAssistantHistoryMessages_FinalAnswerDoesNotDuplicateReasoning(t *testing.T) {
	toolRound := types.AgentStep{
		Thought:          "Let me search.",
		ReasoningContent: "tool round thinking",
		ToolCalls: []types.ToolCall{{
			ID:     "call_1",
			Name:   agenttools.ToolSearchKnowledge,
			Args:   map[string]interface{}{"query": "foo"},
			Result: &types.ToolResult{Success: true, Output: "doc A"},
		}},
	}
	withTools := buildAssistantHistoryMessages(&types.Message{
		Role: "assistant", Content: "Found it.", AgentSteps: types.AgentSteps{toolRound},
	})
	require.Len(t, withTools, 3)
	assert.Equal(t, "tool round thinking", withTools[0].ReasoningContent)
	assert.Empty(t, withTools[2].ReasoningContent, "the tool round already replayed its own artifacts")

	steered := buildAssistantHistoryMessages(&types.Message{
		Role: "assistant", Content: "Shorter answer.",
		AgentSteps: types.AgentSteps{{
			Thought:            "Long answer.",
			IntermediateAnswer: true,
			ReasoningContent:   "intermediate round thinking",
		}},
	})
	require.Len(t, steered, 2)
	assert.Equal(t, "intermediate round thinking", steered[0].ReasoningContent)
	assert.Empty(t, steered[1].ReasoningContent,
		"the intermediate answer already carries this step's artifacts")
}

func TestMCPProxyHistoryRetainsProtocolCallAndTarget(t *testing.T) {
	msg := &types.Message{Role: "assistant", AgentSteps: types.AgentSteps{{ToolCalls: []types.ToolCall{{
		ID: "proxy-id", Name: "call_mcp_tool",
		Args: map[string]any{"tool_ref": "mcpt_ref", "arguments": map[string]any{"id": "42"}},
		Target: &types.ToolCallTarget{
			Name:        "mcp_orders_get",
			Args:        map[string]any{"id": "42"},
			ServiceName: "Orders",
			ToolName:    "get",
		},
		Result: &types.ToolResult{Success: true, Output: "ok"},
	}}}}}
	data, err := json.Marshal(msg.AgentSteps)
	require.NoError(t, err)
	var restored types.AgentSteps
	require.NoError(t, json.Unmarshal(data, &restored))
	msg.AgentSteps = restored
	require.Equal(t, "mcp_orders_get", restored[0].ToolCalls[0].Target.Name)
	history := buildAssistantHistoryMessages(msg)
	require.Len(t, history, 2)
	require.Equal(t, "call_mcp_tool", history[0].ToolCalls[0].Function.Name)
	require.Contains(t, history[0].ToolCalls[0].Function.Arguments, "tool_ref")
	require.Equal(t, "proxy-id", history[1].ToolCallID)
}

func TestBuildTurnBodyMessages_ReplaysExplicitBoundariesAndIntermediateAnswers(t *testing.T) {
	// Identical (and deliberately misleading) timestamps must not move updates
	// ahead of work the model already did. IDs, not text, distinguish repeats.
	now := time.Now()
	users := []*types.Message{
		{ID: "u2", Content: "revise", CreatedAt: now},
		{ID: "u1", Content: "revise", CreatedAt: now},
	}
	assistant := &types.Message{Content: "final", AgentSteps: types.AgentSteps{
		{Thought: "first draft", IntermediateAnswer: true, Timestamp: now.Add(time.Second)},
		{Thought: "second draft", IntermediateAnswer: true, UserMessagesBefore: []string{"u1"}},
		{Thought: "final", UserMessagesBefore: []string{"u2"}},
	}}
	got := buildTurnBodyMessages(assistant, users)
	require.Len(t, got, 5)
	assert.Equal(t, []chat.Message{
		{Role: "assistant", Content: "first draft"},
		{Role: "user", Content: types.SteerMessageContent("revise")},
		{Role: "assistant", Content: "second draft"},
		{Role: "user", Content: types.SteerMessageContent("revise")},
		{Role: "assistant", Content: "final"},
	}, got)
}
