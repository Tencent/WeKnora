package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Tencent/WeKnora/internal/agent/compaction"
	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/modelcontext"
	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/api/openaicompletions"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/sandbox"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type countingTool struct {
	agenttools.BaseTool
	calls int
}

func newCountingTool(name string) *countingTool {
	return &countingTool{BaseTool: agenttools.NewBaseTool(name, "test", json.RawMessage(`{"type":"object"}`))}
}

func (t *countingTool) Execute(context.Context, json.RawMessage) (*types.ToolResult, error) {
	t.calls++
	return &types.ToolResult{Success: true, Output: "executed"}, nil
}

// ---------------------------------------------------------------------------
// Mock: chat.Chat
// ---------------------------------------------------------------------------

type mockResponse struct {
	chunks []types.StreamResponse
}

type mockChat struct {
	mu        sync.Mutex
	responses []mockResponse
	calls     [][]chat.Message
	opts      []*chat.ChatOptions
	callCount int
}

func (m *mockChat) ChatStream(
	_ context.Context,
	messages []chat.Message,
	opts *chat.ChatOptions,
) (<-chan types.StreamResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.callCount >= len(m.responses) {
		return nil, fmt.Errorf("unexpected ChatStream call #%d (only %d responses prepared)", m.callCount, len(m.responses))
	}
	resp := m.responses[m.callCount]
	m.calls = append(m.calls, append([]chat.Message(nil), messages...))
	m.opts = append(m.opts, opts)
	m.callCount++

	ch := make(chan types.StreamResponse, len(resp.chunks))
	for _, chunk := range resp.chunks {
		ch <- chunk
	}
	close(ch)
	return ch, nil
}

func TestStreamLLMToEventBusKeepsAnswerSnapshots(t *testing.T) {
	model := &mockChat{responses: []mockResponse{{chunks: []types.StreamResponse{
		{ResponseType: types.ResponseTypeThinking, Content: "推理"},
		{ResponseType: types.ResponseTypeAnswer, Content: "第一段"},
		{ResponseType: types.ResponseTypeThinking, Content: "补充"},
		{ResponseType: types.ResponseTypeThinking, Content: "提取的推理", Data: map[string]interface{}{"source": "content"}},
		{ResponseType: types.ResponseTypeAnswer, Content: "第二段", Done: true, FinishReason: "stop"},
	}}}}
	engine := newTestEngine(t, model)
	var snapshots []string
	emit := func(_ *types.StreamResponse, answer string) {
		snapshots = append(snapshots, answer)
	}
	result, err := engine.streamLLMToEventBus(context.Background(), nil, nil, emit)
	require.NoError(t, err)
	require.Equal(t, []string{"", "第一段", "第一段", "第一段", "第一段第二段"}, snapshots)
	require.Equal(t, "第一段第二段", result.Content)
	require.Equal(t, "推理补充", result.ReasoningContent)
}

func BenchmarkStreamLLMToEventBus(b *testing.B) {
	fragment := strings.Repeat("streamed text. ", 8)
	for _, pairs := range []int{256, 1024} {
		b.Run(fmt.Sprint(pairs), func(b *testing.B) {
			chunks := make([]types.StreamResponse, 0, 2*pairs+1)
			for range pairs {
				chunks = append(chunks,
					types.StreamResponse{ResponseType: types.ResponseTypeThinking, Content: fragment},
					types.StreamResponse{ResponseType: types.ResponseTypeAnswer, Content: fragment},
				)
			}
			chunks = append(chunks, types.StreamResponse{
				ResponseType: types.ResponseTypeAnswer, Done: true, FinishReason: "stop",
			})
			model := &mockChat{responses: []mockResponse{{chunks: chunks}}}
			engine := newTestEngine(b, model)
			ctx := context.Background()
			var latestAnswer string
			emit := func(_ *types.StreamResponse, answer string) { latestAnswer = answer }
			b.ReportAllocs()
			b.SetBytes(int64(2 * pairs * len(fragment)))
			for b.Loop() {
				model.callCount = 0
				model.calls = model.calls[:0]
				model.opts = model.opts[:0]
				result, err := engine.streamLLMToEventBus(ctx, nil, nil, emit)
				if err != nil || len(result.Content) != pairs*len(fragment) ||
					len(result.ReasoningContent) != pairs*len(fragment) || latestAnswer != result.Content {
					b.Fatalf("unexpected stream result: %v", err)
				}
			}
		})
	}
}

func TestStreamLLMResourceAliasesRoundTrip(t *testing.T) {
	const ref = "resource://AbCdEfGhIjKlMnOpQrStUv"
	model := &mockChat{responses: []mockResponse{{chunks: []types.StreamResponse{
		{ResponseType: types.ResponseTypeAnswer, Content: "![image](res://0"},
		{ResponseType: types.ResponseTypeAnswer, Content: "001)", Done: true},
	}}}}
	engine := newTestEngine(t, model)
	result, err := engine.streamLLMToEventBus(
		context.Background(),
		[]chat.Message{{Role: "tool", Content: "source=" + ref}},
		nil,
		nil,
	)
	require.NoError(t, err)
	require.Equal(t, "![image]("+ref+")", result.Content)
	require.Len(t, model.calls, 1)
	require.Equal(t, "source=res://0001", model.calls[0][0].Content)
}

// TestStreamLLMSummarySlugSurvivesDocumentCompaction is the regression guard for
// the mangled `summary/<uuid>` → `summary/d1` bug. A wiki summary-page slug
// embeds a document's UUID. The unified model-context registry owns the
// resource-before-source encoding order so the slug cannot become summary/d1.
func TestStreamLLMSummarySlugSurvivesDocumentCompaction(t *testing.T) {
	const knowledgeID = "07a20bb1-a662-47cf-9929-06fb5d5b5b5e"
	const summarySlug = "summary/" + knowledgeID

	// The model copies the protected token it saw back into a wiki_read call.
	model := &mockChat{responses: []mockResponse{{chunks: []types.StreamResponse{
		{
			ResponseType: types.ResponseTypeAnswer,
			Content:      "reading the summary",
			ToolCalls: []types.LLMToolCall{{
				Type: "function",
				Function: types.FunctionCall{
					Name:      "wiki_read_page",
					Arguments: `{"slugs":["res://0001"]}`,
				},
			}},
			Done:         true,
			FinishReason: "tool_calls",
		},
	}}}}

	engine := newTestEngine(t, model)
	// The document UUID is registered as citation alias doc://1, exactly as the RAG
	// context (<document id="doc://1">…) would have registered it upstream.
	require.Equal(t, "doc://1", engine.modelContext.RegisterDocument(knowledgeID))

	toolMsg := chat.Message{
		Role:    "tool",
		Content: `<link>[[` + summarySlug + `|Weknora 试错记录.md - Summary]]</link>`,
	}
	result, err := engine.streamLLMToEventBus(context.Background(),
		[]chat.Message{toolMsg}, nil, nil)
	require.NoError(t, err)

	// What the model actually saw must NOT contain the mangled slug; the UUID
	// must have been aliased to a res:// token before citation compaction ran.
	require.Len(t, model.calls, 1)
	sent := model.calls[0][0].Content
	require.NotContains(t, sent, "summary/d1",
		"summary slug was clobbered by document-id compaction (encode ordering regressed)")
	require.Contains(t, sent, "res://", "summary slug must be protected as a res:// token")

	// The model's tool call echoing the token must decode back to the real slug.
	require.Len(t, result.ToolCalls, 1)
	require.Contains(t, result.ToolCalls[0].Function.Arguments, summarySlug)
	require.NotContains(t, result.ToolCalls[0].Function.Arguments, "res://")
}

// Reproduce an MCP-only turn following a property-management answer, with
// unrelated FAQ entries injected by the bound-KB directory.
func TestStreamMCPAnswerRejectsUnretrievedKnowledgeCitations(t *testing.T) {
	model := &mockChat{responses: []mockResponse{{chunks: []types.StreamResponse{
		{ResponseType: types.ResponseTypeAnswer, Content: `KM文章<ref id="chunk://`},
		{
			ResponseType: types.ResponseTypeAnswer,
			Content:      `3"/><ref id="chunk://1"/><ref id="chunk://2"/> 正确来源<ref id="url:/`,
		},
		{ResponseType: types.ResponseTypeAnswer, Content: `/1"/>`, Done: true, FinishReason: "stop"},
	}}}}
	engine := newTestEngine(t, model)
	engine.knowledgeBasesInfo = []*KnowledgeBaseInfo{{
		ID: "faq-kb", Name: "FAQ TEST", Type: "faq", RecentDocs: []RecentDocInfo{
			{ChunkID: "faq-1", Title: "什么是 WeKnora？", FAQStandardQuestion: "什么是 WeKnora？"},
			{ChunkID: "faq-2", Title: "如何创建知识库？", FAQStandardQuestion: "如何创建知识库？"},
		},
	}}
	userTurn := engine.RenderUserTurnContent("session", "KM上有趣的事情")
	const article = "https://km.woa.com/articles/show/669504?jumpfrom=kmmcp"
	toolResult := engine.modelContext.ModelToolResultForTool("call_mcp_tool", &types.ToolResult{
		Success: true, Output: "标题: AI玩法\n摘要: Computer Use 案例\n链接: " + article,
	})
	var emitted strings.Builder
	result, err := engine.streamLLMToEventBus(context.Background(), []chat.Message{
		{Role: "assistant", Content: `物业工作<kb doc="9月13日周报.docx" chunk_id="weekly-report" />`},
		{Role: "user", Content: userTurn},
		{Role: "tool", Name: "call_mcp_tool", Content: toolResult},
	}, nil, func(chunk *types.StreamResponse, _ string) {
		emitted.WriteString(chunk.Content)
	})
	require.NoError(t, err)
	want := `KM文章 正确来源<web url="` + article + `" title="" />`
	require.Equal(t, want, result.Content)
	require.Equal(t, want, emitted.String(), "invalid references must not reach SSE even transiently")
	require.Contains(t, model.calls[0][2].Content, `<source id="url://1"`)
	require.Contains(t, model.calls[0][1].Content, `chunk_id="chunk://1"`, "FAQ handles remain available for retrieval")
}

// Reproduces the round that ended a 40-round conversation: the stream broke
// while serializing a large write_sandbox_file call, after a short preamble had
// already streamed. Treating that as a completed turn let the preamble stand in
// as the final answer and dropped the call, so the stream error must surface.
func TestStreamLLMToEventBus_ErrorAfterContent_IsNotASuccessfulTurn(t *testing.T) {
	model := &mockChat{responses: []mockResponse{{chunks: []types.StreamResponse{
		{ResponseType: types.ResponseTypeAnswer, Content: "非常好，我已经获取了骨架模板。"},
		{
			ResponseType: types.ResponseTypeError,
			Content:      "context deadline exceeded",
			Done:         true,
			FinishReason: types.FinishReasonIncomplete,
			ToolCalls: []types.LLMToolCall{{
				ID: "call-1",
				Function: types.FunctionCall{
					Name:      "write_sandbox_file",
					Arguments: "{\"path\":\"/a.html\",\"content\":\"<htm",
				},
			}},
		},
	}}}}

	engine := newTestEngine(t, model)
	result, err := engine.streamLLMToEventBus(context.Background(), nil, nil, nil)

	require.Error(t, err, "a broken stream must not be reported as a completed turn")
	require.Contains(t, err.Error(), "context deadline exceeded")
	// The partial call rides along for diagnostics, and the finish reason must
	// never fall back to "stop" — that fallback is what ended the conversation.
	require.Len(t, result.ToolCalls, 1)
	require.Equal(t, types.FinishReasonIncomplete, result.FinishReason)
	require.True(t, isTransientError(err), "a broken stream must be retryable")
}

func TestStreamLLMChunkReferenceExpandsBeforeEmission(t *testing.T) {
	model := &mockChat{responses: []mockResponse{{chunks: []types.StreamResponse{
		{ResponseType: types.ResponseTypeAnswer, Content: `answer <ref id="`},
		{ResponseType: types.ResponseTypeAnswer, Content: `chunk://1"/>`, Done: true},
	}}}}
	engine := newTestEngine(t, model)
	engine.modelContext.RegisterChunk(modelcontext.ChunkReference{
		ChunkID:         "chunk-1",
		KnowledgeBaseID: "kb-1",
		DocumentTitle:   "Doc",
	})
	result, err := engine.streamLLMToEventBus(context.Background(), nil, nil, nil)
	require.NoError(t, err)
	require.Equal(t, `answer <kb doc="Doc" chunk_id="chunk-1" kb_id="kb-1" />`, result.Content)
}

func TestRunToolCallRejectsUnresolvedHandlesBeforeExecution(t *testing.T) {
	engine := newTestEngine(t, &mockChat{})
	engine.toolRegistry = agenttools.NewToolRegistry()
	tool := newCountingTool("test_unresolved")
	engine.toolRegistry.RegisterTool(tool)

	result := engine.runToolCall(
		context.Background(),
		types.LLMToolCall{
			ID: "call-1",
			Function: types.FunctionCall{
				Name:      tool.Name(),
				Arguments: `{"id":"doc://99"}`,
			},
			ModelArguments:     `{"id":"doc://99"}`,
			ArgumentResolution: modelcontext.ArgumentResolutionUnresolved,
			UnresolvedHandles:  []string{"doc://99"},
		},
		0, 0, 1, "session", "message",
	)
	require.Zero(t, tool.calls)
	require.NotNil(t, result.Result)
	require.False(t, result.Result.Success)
	require.Contains(t, result.Result.Error, "unresolved model handles")
}

func TestRunToolCallDecodesHandlesAfterJSONRepair(t *testing.T) {
	newEngine := func() (*AgentEngine, *countingTool) {
		engine := newTestEngine(t, &mockChat{})
		engine.toolRegistry = agenttools.NewToolRegistry()
		tool := newCountingTool(agenttools.ToolReadDocument)
		engine.toolRegistry.RegisterTool(tool)
		return engine, tool
	}

	unknownEngine, unknownTool := newEngine()
	unknown := unknownEngine.runToolCall(
		context.Background(),
		types.LLMToolCall{
			ID:             "call-unknown",
			Function:       types.FunctionCall{Name: unknownTool.Name(), Arguments: `{"id":"doc://99",}`},
			ModelArguments: `{"id":"doc://99",}`,
		},
		0, 0, 1, "session", "message",
	)
	require.Zero(t, unknownTool.calls)
	require.False(t, unknown.Result.Success)
	require.Contains(t, unknown.Result.Error, "unresolved model handles")

	knownEngine, knownTool := newEngine()
	knownEngine.modelContext.RegisterDocument("doc-real")
	known := knownEngine.runToolCall(
		context.Background(),
		types.LLMToolCall{
			ID:             "call-known",
			Function:       types.FunctionCall{Name: knownTool.Name(), Arguments: `{"id":"doc://1",}`},
			ModelArguments: `{"id":"doc://1",}`,
		},
		0, 0, 1, "session", "message",
	)
	require.Equal(t, 1, knownTool.calls)
	require.True(t, known.Result.Success)
	require.Equal(t, "doc-real", known.Args["id"])
}

func (m *mockChat) Chat(_ context.Context, _ []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
	return nil, fmt.Errorf("not implemented")
}

func (m *mockChat) GetModelName() string { return "mock-model" }
func (m *mockChat) GetModelID() string   { return "mock-id" }

// ---------------------------------------------------------------------------
// Test helpers
// ---------------------------------------------------------------------------

type testEngineOption func(*types.AgentConfig)

func withMaxIterations(n int) testEngineOption {
	return func(cfg *types.AgentConfig) {
		cfg.MaxIterations = n
	}
}

func withCitationsEnabled(enabled bool) testEngineOption {
	return func(cfg *types.AgentConfig) {
		cfg.CitationEnabled = &enabled
	}
}

func withMaxCompletionTokens(n int) testEngineOption {
	return func(cfg *types.AgentConfig) {
		cfg.MaxCompletionTokens = n
	}
}

func withMaxContextTokens(n int) testEngineOption {
	return func(cfg *types.AgentConfig) {
		cfg.MaxContextTokens = n
	}
}

func TestWithinIterationBudgetUnlimited(t *testing.T) {
	unlimited := newTestEngine(t, &mockChat{}, withMaxIterations(types.UnlimitedMaxIterations))
	require.True(t, unlimited.withinIterationBudget(0))
	require.True(t, unlimited.withinIterationBudget(10_000))
	require.Equal(t, "unlimited", unlimited.maxIterationsDisplay())

	capped := newTestEngine(t, &mockChat{}, withMaxIterations(3))
	require.True(t, capped.withinIterationBudget(0))
	require.True(t, capped.withinIterationBudget(2))
	require.False(t, capped.withinIterationBudget(3))
	require.Equal(t, "3", capped.maxIterationsDisplay())
}

// History may not fill the window: the reply has to land somewhere. A reserve
// expressed as a fraction of the window gets this wrong in both directions —
// too little room on a small window, needlessly early compaction on a big one.
func TestContextCompactionThresholdReservesRoomForTheReply(t *testing.T) {
	engine := newTestEngine(t, &mockChat{},
		withMaxContextTokens(128000), withMaxCompletionTokens(24576))

	// Reserve is the round's own output budget plus estimation slack.
	require.Equal(t, 24576+contextSafetyTokens, engine.contextReserveTokens())
	require.Equal(t, 128000-24576-contextSafetyTokens, engine.compactor.Settings().Threshold())

	// A tiny completion budget still keeps a floor of headroom, rather than
	// letting history run to the very edge of the window.
	small := newTestEngine(t, &mockChat{},
		withMaxContextTokens(128000), withMaxCompletionTokens(1024))
	require.Equal(t, compaction.DefaultReserveTokens, small.contextReserveTokens())

	// An unknown window disables compaction rather than guessing.
	require.Nil(t, newTestEngine(t, &mockChat{}).compactor)
	require.Zero(t, newTestEngine(t, &mockChat{}).compactor.Settings().Threshold())
}

// The usage baseline already includes the assistant reply as its `output`
// half. Starting the delta at that reply counts every completion twice, and
// since the engine re-anchors on fresh usage each round the error rides along
// permanently — inflating the estimate enough to trigger compaction on a
// context that is nowhere near the threshold.
func TestEstimateCurrentTokensDoesNotDoubleCountTheReply(t *testing.T) {
	engine := newTestEngine(t, &mockChat{}, withMaxContextTokens(128000))

	sent := []chat.Message{
		{Role: "system", Content: "you are an agent"},
		{Role: "user", Content: "do the thing"},
	}
	reply := chat.Message{
		Role:             "assistant",
		Content:          "working on it",
		ReasoningContent: strings.Repeat("deliberating carefully. ", 200),
	}
	toolResult := chat.Message{Role: "tool", Name: "t", ToolCallID: "c1", Content: "result"}
	messages := append(append([]chat.Message{}, sent...), reply, toolResult)

	// The provider reported this round: 5000 in, and the reply as output.
	replyTokens := engine.tokenEstimator.EstimateMessage(&reply)
	engine.lastSentMsgCount = len(sent)
	engine.lastUsage = types.TokenUsage{
		PromptTokens:     5000,
		CompletionTokens: replyTokens,
		TotalTokens:      5000 + replyTokens,
	}

	got := engine.estimateCurrentTokens(messages)
	want := 5000 + replyTokens + engine.tokenEstimator.EstimateMessages(messages[len(sent)+1:])
	require.Equal(t, want, got)

	// Stated as the property that actually matters: the reply is counted once.
	require.Less(t, got, 5000+2*replyTokens,
		"the assistant reply must not be billed by both the usage baseline and the delta")
}

// The compaction trigger counts conversation only. Tool schemas ride with
// every request and show up in the provider's usage, but they are not added
// to a no-usage estimate — doing so made a 12k chat with 232 MCP tools look
// like 117k and compact every round, including the first.
func TestEstimateCurrentTokensDoesNotCountToolSchemasWithoutUsage(t *testing.T) {
	engine := newTestEngine(t, &mockChat{}, withMaxContextTokens(128000))

	messages := []chat.Message{
		{Role: "system", Content: "you are an agent"},
		{Role: "user", Content: "do the thing"},
	}
	tools := make([]chat.Tool, 80)
	for i := range tools {
		tools[i] = chat.Tool{
			Type: "function",
			Function: chat.FunctionDef{
				Name:        fmt.Sprintf("tool_%d", i),
				Description: strings.Repeat("does something useful. ", 80),
				Parameters:  []byte(`{"type":"object","properties":{"path":{"type":"string"}}}`),
			},
		}
	}

	got := engine.estimateCurrentTokens(messages)
	require.Equal(t, engine.tokenEstimator.EstimateMessages(messages), got)

	schemaTokens := engine.tokenEstimator.EstimateTools(tools)
	require.Greater(t, schemaTokens, got*50,
		"the fixture has to dwarf the conversation, the way a large MCP tool list does")
	require.False(t, engine.compactor.Settings().ShouldCompact(got),
		"a two-message conversation must not cross the threshold")
}

// summarizerChat counts summarization calls so a test can prove the engine is
// not paying for one every round.
type summarizerChat struct {
	mockChat
	calls int
}

func (s *summarizerChat) Chat(
	context.Context, []chat.Message, *chat.ChatOptions,
) (*types.ChatResponse, error) {
	s.calls++
	return &types.ChatResponse{Content: "## Goal\ndo the thing", FinishReason: "stop"}, nil
}

// ChatStream is how compaction calls the summarizer.
func (s *summarizerChat) ChatStream(
	ctx context.Context, messages []chat.Message, opts *chat.ChatOptions,
) (<-chan types.StreamResponse, error) {
	resp, _ := s.Chat(ctx, messages, opts)
	ch := make(chan types.StreamResponse, 1)
	ch <- types.StreamResponse{
		ResponseType: types.ResponseTypeAnswer, Content: resp.Content, Done: true, FinishReason: resp.FinishReason,
	}
	close(ch)
	return ch, nil
}

type delayedBackgroundSummary struct {
	summarizerChat
	started chan context.Context
	release chan struct{}
}

func backgroundHistory() []chat.Message {
	return []chat.Message{
		{Role: "system", Content: "system"},
		{Role: "user", Content: "remember this", TurnID: "old"},
		{Role: "assistant", Content: strings.Repeat(" word", 16500), TurnID: "old"},
		{Role: "user", Content: "recent"},
	}
}

func (s *delayedBackgroundSummary) ChatStream(
	ctx context.Context, messages []chat.Message, opts *chat.ChatOptions,
) (<-chan types.StreamResponse, error) {
	if types.IsBackgroundTask(ctx) {
		s.started <- ctx
		<-s.release // simulate a slow provider that ignores cancellation
	}
	return s.summarizerChat.ChatStream(ctx, messages, opts)
}

func TestBackgroundCompactionDoesNotWaitAtThreshold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(42))
		ctx = context.WithValue(ctx, types.UserIDContextKey, "owner")
		ctx = types.WithModelAgent(ctx, &types.CustomAgent{ID: "agent"})
		model := &delayedBackgroundSummary{started: make(chan context.Context, 1), release: make(chan struct{})}
		e := newTestEngine(t, model, withMaxContextTokens(40000), withMaxCompletionTokens(4000))
		var store compaction.Background
		e.compactionTurn = store.Begin(ctx, e.compactor, "session")
		msgs := backgroundHistory()
		_, changed := e.manageContextWindow(ctx, msgs, 1, 17000)
		require.False(t, changed)
		pending := <-model.started
		start := time.Now()
		msgs[3].Content = strings.Repeat(" new", 8000)
		out, changed := e.manageContextWindow(ctx, msgs, 2, 25000)
		require.True(t, changed)
		require.Zero(t, time.Since(start), "the live turn must not wait for the background timeout")
		require.ErrorIs(t, pending.Err(), context.Canceled)
		require.Equal(t, 1, model.calls, "the foreground must summarize on its own")
		require.Equal(t, msgs[3], out[len(out)-1])
		close(model.release)
		synctest.Wait()
		e.compactionTurn.Finish(true)
		require.Nil(t, store.Begin(ctx, e.compactor, "session").Take(ctx, msgs, compaction.ReasonThreshold))
	})
}

// The bug this replaces: inside one ReAct turn nothing was compactable, so
// every round crossed the threshold, spent a summarization call, and freed
// nothing. The loop is only broken if a second pass over the compacted context
// declines to call the summarizer again.
func TestContextCompactionDoesNotRunEveryRound(t *testing.T) {
	llm := &summarizerChat{}
	engine := newTestEngine(t, llm,
		withMaxContextTokens(40000), withMaxCompletionTokens(4000))

	// One user message, then many assistant/tool rounds — a ReAct turn with
	// no turn boundary anywhere in it.
	messages := []chat.Message{
		{Role: "system", Content: "you are an agent"},
		{Role: "user", Content: "build me a deck"},
	}
	body := strings.Repeat("tool output content ", 400)
	for i := 0; i < 20; i++ {
		id := fmt.Sprintf("call-%d", i)
		messages = append(messages,
			chat.Message{Role: "assistant", ToolCalls: []chat.ToolCall{{
				ID:       id,
				Type:     "function",
				Function: chat.FunctionCall{Name: "write_sandbox_file", Arguments: `{"path":"/w/a.html"}`},
			}}},
			chat.Message{Role: "tool", Name: "write_sandbox_file", ToolCallID: id, Content: body},
		)
	}

	before := engine.tokenEstimator.EstimateMessages(messages)
	require.True(t, engine.compactor.Settings().ShouldCompact(before))

	compacted, changed := engine.manageContextWindow(
		context.Background(), messages, 1, before,
	)
	require.True(t, changed)
	after := engine.tokenEstimator.EstimateMessages(compacted)
	require.Less(t, after, before/2, "compaction has to actually free room")
	callsAfterFirst := llm.calls
	require.Positive(t, callsAfterFirst)

	// Second round over the already-compacted context: no LLM call, because
	// there is nothing left outside the keep-recent budget.
	_, changedAgain := engine.manageContextWindow(
		context.Background(), compacted, 2, after,
	)
	require.False(t, changedAgain)
	require.Equal(t, callsAfterFirst, llm.calls,
		"a context that cannot shrink must not spend another summarization call")
}

// toolRound is one assistant tool call plus its result.
func toolRound(id, name, output string) []chat.Message {
	return []chat.Message{
		{Role: "assistant", ToolCalls: []chat.ToolCall{{
			ID:       id,
			Type:     "function",
			Function: chat.FunctionCall{Name: name, Arguments: `{"path":"/w/a.log"}`},
		}}},
		{Role: "tool", Name: name, ToolCallID: id, Content: output},
	}
}

// The exhausted mark is tied to a message count on the premise that the count
// only grows. A successful compaction breaks that premise: it rebuilds the
// history as system + summary + keep-recent tail, which can land below where
// the last failed compaction parked the mark. The mark must be cleared on
// success, or every later compaction — including the overflow recovery that
// retries an over-window request — is silently skipped until the loop appends
// enough rounds to climb back above the stale count.
func TestSuccessfulCompactionClearsTheExhaustedMark(t *testing.T) {
	engine := newTestEngine(t, &summarizerChat{},
		withMaxContextTokens(40000), withMaxCompletionTokens(4000))
	ctx := context.Background()

	// Round 1: the live turn carries one oversized tool result the cut point
	// cannot reach, so the compaction frees almost nothing and marks the
	// context exhausted at its message count.
	exhausted := append([]chat.Message{
		{Role: "system", Content: "you are an agent"},
		{Role: "user", Content: "first question", TurnID: "turn-a"},
		{Role: "assistant", Content: "first answer", TurnID: "turn-a"},
		{Role: "user", Content: "read the export"},
	}, toolRound("call-1", "read_file", strings.Repeat("row,value ", 12000))...)
	_, ok := engine.runCompaction(ctx, exhausted, 1, compaction.ReasonThreshold)
	require.False(t, ok)
	mark := engine.compactionExhaustedAt
	require.Equal(t, len(exhausted), mark)

	// Round 2: the loop keeps producing oversized rounds. This time the cut
	// lands on them, so the compaction succeeds — and rebuilds the history
	// as system + summary + the newest round, below the mark.
	recovering := append(append([]chat.Message(nil), exhausted...),
		toolRound("call-2", "read_file", strings.Repeat("row,value ", 4000))...)
	recovering = append(recovering,
		toolRound("call-3", "read_file", strings.Repeat("row,value ", 4000))...)
	compacted, ok := engine.runCompaction(ctx, recovering, 2, compaction.ReasonThreshold)
	require.True(t, ok, "the regrown context must compact successfully")
	require.LessOrEqual(t, len(compacted), mark,
		"premise: the successful compaction rebuilt the history below the mark")

	// Round 3: one more oversized round overflows again. The
	// overflow-recovery compaction must actually run instead of being
	// skipped by the stale mark.
	overflowed := append(append([]chat.Message(nil), compacted...),
		toolRound("call-4", "read_file", strings.Repeat("row,value ", 4000))...)
	require.LessOrEqual(t, len(overflowed), mark,
		"premise: the overflowing context sits below the stale mark")
	_, ok = engine.runCompaction(ctx, overflowed, 3, compaction.ReasonOverflow)
	require.True(t, ok, "a successful compaction must clear the exhausted mark")
}

// recordingCheckpointSink captures what the engine persists.
type recordingCheckpointSink struct {
	turnIDs []string
	saved   []*types.ContextCheckpoint
	err     error
}

func (s *recordingCheckpointSink) SaveContextCheckpoint(
	_ context.Context, turnMessageID string, checkpoint *types.ContextCheckpoint,
) error {
	s.turnIDs = append(s.turnIDs, turnMessageID)
	s.saved = append(s.saved, checkpoint)
	return s.err
}

// storedHistoryOverflow is a request whose stored history ends on turn-b and
// whose live turn has outgrown the keep-recent budget on its own.
func storedHistoryOverflow() []chat.Message {
	messages := []chat.Message{
		{Role: "system", Content: "you are an agent"},
		{Role: "user", Content: "first question", TurnID: "turn-a"},
		{Role: "assistant", Content: "first answer", TurnID: "turn-a"},
		{Role: "user", Content: "second question", TurnID: "turn-b"},
		{Role: "assistant", Content: "second answer", TurnID: "turn-b"},
		{Role: "user", Content: "build me a deck"},
	}
	body := strings.Repeat("tool output content ", 400)
	for i := 0; i < 20; i++ {
		id := fmt.Sprintf("call-%d", i)
		messages = append(messages,
			chat.Message{Role: "assistant", ToolCalls: []chat.ToolCall{{
				ID:       id,
				Type:     "function",
				Function: chat.FunctionCall{Name: "write_sandbox_file", Arguments: `{"path":"/w/a.html"}`},
			}}},
			chat.Message{Role: "tool", Name: "write_sandbox_file", ToolCallID: id, Content: body},
		)
	}
	return messages
}

// Without persistence every later turn re-summarizes the same stored history.
// A compaction that ends on a stored turn is written back onto that turn.
func TestContextCompactionPersistsACheckpointOnTheLastStoredTurn(t *testing.T) {
	engine := newTestEngine(t, &summarizerChat{},
		withMaxContextTokens(40000), withMaxCompletionTokens(4000))
	sink := &recordingCheckpointSink{}
	engine.SetContextCheckpointSink(sink)

	messages := storedHistoryOverflow()
	_, changed := engine.manageContextWindow(
		context.Background(), messages, 1, engine.tokenEstimator.EstimateMessages(messages),
	)
	require.True(t, changed)

	require.Equal(t, []string{"turn-b"}, sink.turnIDs)
	require.Contains(t, sink.saved[0].Summary, "do the thing")
	require.False(t, sink.saved[0].CreatedAt.IsZero())
}

// The checkpoint is an optimization for later turns. Failing to store it must
// not undo the compaction this turn needed.
func TestContextCheckpointFailureKeepsTheCompaction(t *testing.T) {
	engine := newTestEngine(t, &summarizerChat{},
		withMaxContextTokens(40000), withMaxCompletionTokens(4000))
	engine.SetContextCheckpointSink(&recordingCheckpointSink{err: errors.New("db down")})

	messages := storedHistoryOverflow()
	before := engine.tokenEstimator.EstimateMessages(messages)
	compacted, changed := engine.manageContextWindow(context.Background(), messages, 1, before)
	require.True(t, changed)
	require.Less(t, engine.tokenEstimator.EstimateMessages(compacted), before/2)
}

// A compaction can be discarded for freeing too little and still have
// summarized the stored history in full: a short stored history next to a
// live turn whose weight is one result the cut cannot reach. That summary is a
// valid checkpoint, and dropping it would have the next turn pay for it again.
func TestContextCheckpointIsKeptWhenTheCompactionFreesTooLittle(t *testing.T) {
	engine := newTestEngine(t, &summarizerChat{},
		withMaxContextTokens(40000), withMaxCompletionTokens(4000))
	sink := &recordingCheckpointSink{}
	engine.SetContextCheckpointSink(sink)

	messages := []chat.Message{
		{Role: "system", Content: "you are an agent"},
		{Role: "user", Content: "first question", TurnID: "turn-a"},
		{Role: "assistant", Content: "first answer", TurnID: "turn-a"},
		{Role: "user", Content: "read the export"},
		{Role: "assistant", ToolCalls: []chat.ToolCall{{
			ID: "call-1", Type: "function",
			Function: chat.FunctionCall{Name: "read_file", Arguments: `{"path":"/w/export.csv"}`},
		}}},
		{Role: "tool", Name: "read_file", ToolCallID: "call-1", Content: strings.Repeat("row,value ", 12000)},
	}
	before := engine.tokenEstimator.EstimateMessages(messages)
	require.True(t, engine.compactor.Settings().ShouldCompact(before))

	result, err := engine.compactor.Compact(context.Background(), messages, compaction.ReasonThreshold)
	require.NoError(t, err)
	require.Less(t, result.Freed(), result.TokensBefore/minFreedFraction,
		"the fixture must be a compaction the engine discards")

	engine.manageContextWindow(context.Background(), messages, 1, before)
	require.Equal(t, []string{"turn-a"}, sink.turnIDs)
}

// Redacting a stored KB result must not detach it from its turn, or a summary
// ending on that turn could no longer be recognized as ending there.
func TestRedactHistoryKBResultsKeepsTurnID(t *testing.T) {
	redacted := redactHistoryKBResults([]chat.Message{{
		Role: "tool", Name: agenttools.ToolSearchKnowledge, ToolCallID: "c1",
		Content: "stale chunk", TurnID: "turn-a",
	}})
	require.Len(t, redacted, 1)
	require.NotEqual(t, "stale chunk", redacted[0].Content)
	require.Equal(t, "turn-a", redacted[0].TurnID)
}

// History loads up to the whole window, past the compaction threshold, so the
// overflow reaches the first round's compaction instead of being dropped by
// the loader before compaction can see it.
func TestHistoryTokenBudgetExceedsTheCompactionThreshold(t *testing.T) {
	for _, tc := range []struct{ window, completion int }{
		{window: 40000, completion: 4000},
		{window: 200000, completion: 24576},
		{window: 32768, completion: 0},
	} {
		engine := newTestEngine(t, &mockChat{},
			withMaxContextTokens(tc.window), withMaxCompletionTokens(tc.completion))
		budget := HistoryTokenBudget(engine.config)
		require.Equal(t, tc.window, budget)
		require.Greater(t, budget, engine.compactor.Settings().Threshold(),
			"window=%d completion=%d", tc.window, tc.completion)
	}
	require.Equal(t, types.DefaultMaxContextTokens, HistoryTokenBudget(&types.AgentConfig{}),
		"an unresolved window falls back to the default")
}

// The history loader prices turns with HistoryAsSent, so it must match what
// buildMessagesWithLLMContext sends under both settings.
func TestHistoryAsSentFollowsTheRetainSetting(t *testing.T) {
	history := []chat.Message{
		{Role: "tool", Name: agenttools.ToolWikiReadPage, ToolCallID: "c1", Content: "full page"},
		{Role: "tool", Name: agenttools.ToolWebFetch, ToolCallID: "c2", Content: "fetched"},
	}

	redacted := HistoryAsSent(history, false)
	require.NotEqual(t, "full page", redacted[0].Content)
	require.Equal(t, "fetched", redacted[1].Content, "only KB and Wiki results are redacted")
	require.Equal(t, "full page", HistoryAsSent(history, true)[0].Content)

	engine := newTestEngine(t, &mockChat{})
	sent := engine.buildMessagesWithLLMContext("system", "next", "s1", history, nil)
	require.Equal(t, redacted[0].Content, sent[1].Content)
}

// Asking for more output than the window can still hold is rejected outright
// by the provider, which surfaces to the agent as an unexplained failure.
func TestClampCompletionBudgetToContext(t *testing.T) {
	engine := newTestEngine(t, &mockChat{},
		withMaxContextTokens(32000), withMaxCompletionTokens(24576))

	// Plenty of room: the configured budget is untouched.
	require.Equal(t, 24576, engine.clampCompletionBudgetToContext(1000))

	// Filling up: the budget shrinks to what is actually left.
	require.Equal(t, 32000-20000-contextSafetyTokens,
		engine.clampCompletionBudgetToContext(20000))

	// Past full: never returns zero or negative, which providers reject.
	require.Positive(t, engine.clampCompletionBudgetToContext(40000))

	// Unknown window means nothing to clamp against.
	require.Equal(t, 24576,
		newTestEngine(t, &mockChat{}, withMaxCompletionTokens(24576)).
			clampCompletionBudgetToContext(999999))
}

func TestBuildSystemPromptUsesInternalCitationSetting(t *testing.T) {
	model := &mockChat{}
	enabledEngine := newTestEngine(t, model)
	require.Contains(t, enabledEngine.buildSystemPrompt(context.Background()), "Source citations are enabled")

	disabledEngine := newTestEngine(t, model, withCitationsEnabled(false))
	prompt := disabledEngine.buildSystemPrompt(context.Background())
	require.Contains(t, prompt, "Source citations are disabled")
	require.NotContains(t, prompt, "Source citations are enabled")
}

func TestBuildSystemPromptUsesHostWorkspace(t *testing.T) {
	engine := newTestEngine(t, nil)
	registry := agenttools.NewToolRegistry()
	registry.RegisterTool(newCountingTool("shell_exec"))
	engine.toolRegistry = registry
	engine.SetWorkspaceLayout(sandbox.WorkspaceLayout{
		Origin: sandbox.WorkspaceOriginHost,
		Root:   "/Users/dev/My Project",
	})
	prompt := engine.buildSystemPrompt(context.Background())
	require.Contains(t, prompt, "/Users/dev/My Project")
	require.NotContains(t, prompt, "Session workspace: /workspace")
	require.NotContains(t, prompt, "There is no /workspace")
}

func newTestEngine(t testing.TB, chatModel chat.Chat, opts ...testEngineOption) *AgentEngine {
	t.Helper()
	cfg := &types.AgentConfig{
		MaxIterations: 10,
		Temperature:   0.7,
	}
	for _, opt := range opts {
		opt(cfg)
	}
	engine := NewAgentEngine(
		cfg,
		chatModel,
		nil,
		event.NewEventBus(),
		nil,
		nil,
		"test-session",
		"",
	)
	require.NotNil(t, engine, "NewAgentEngine returned nil (agenttoken.NewEstimator failed?)")
	return engine
}

func emptyMessages() []chat.Message {
	return []chat.Message{
		{Role: "system", Content: "You are a test agent."},
		{Role: "user", Content: "test query"},
	}
}

func emptyTools() []chat.Tool {
	return nil
}

// ---------------------------------------------------------------------------
// TC1: Empty content + stop → should NOT complete with empty FinalAnswer
// ---------------------------------------------------------------------------

func TestExecuteLoop_EmptyContentWithStop_ShouldNotCompleteWithEmpty(t *testing.T) {
	// Simulate: LLM returns empty content with no tool calls (natural stop).
	// The stream closes with no content chunks → streamLLMToEventBus returns fullContent="".
	// streamThinkingToEventBus wraps it as ChatResponse{Content:"", FinishReason:"stop"}.
	// analyzeResponse() returns verdict{isDone:true, finalAnswer:""} → BUG: empty answer.
	//
	// Prepare 3 responses for initial attempt + 2 retries (after fix).
	mock := &mockChat{
		responses: []mockResponse{
			{chunks: []types.StreamResponse{{Done: true}}},
			{chunks: []types.StreamResponse{{Done: true}}},
			{chunks: []types.StreamResponse{{Done: true}}},
		},
	}

	engine := newTestEngine(t, mock)
	state := &types.AgentState{}
	ctx := context.Background()

	_, err := engine.executeLoop(ctx, state, "test query", emptyMessages(), emptyTools(), "sess-1", "msg-1")

	assert.NoError(t, err)
	assert.True(t, state.IsComplete)
	assert.NotEmpty(t, state.FinalAnswer,
		"BUG: FinalAnswer is empty when LLM returns empty content with stop. "+
			"analyzeResponse() should not allow empty content to be accepted as final answer.")
}

// ---------------------------------------------------------------------------
// TC2: Non-empty content + stop → normal completion (regression guard)
// ---------------------------------------------------------------------------

func TestExecuteLoop_NonEmptyContentWithStop_ShouldComplete(t *testing.T) {
	mock := &mockChat{
		responses: []mockResponse{
			{chunks: []types.StreamResponse{
				{Content: "Here is my answer", Done: true},
			}},
		},
	}

	engine := newTestEngine(t, mock)
	state := &types.AgentState{}
	ctx := context.Background()

	_, err := engine.executeLoop(ctx, state, "test query", emptyMessages(), emptyTools(), "sess-1", "msg-1")

	assert.NoError(t, err)
	assert.True(t, state.IsComplete)
	assert.Equal(t, "Here is my answer", state.FinalAnswer)
}

// ---------------------------------------------------------------------------
// TC4: Empty → retry with nudge → non-empty → success
// ---------------------------------------------------------------------------

func TestExecuteLoop_EmptyThenNonEmpty_ShouldRetryAndComplete(t *testing.T) {
	mock := &mockChat{
		responses: []mockResponse{
			// Round 1: empty content → triggers retry + nudge
			{chunks: []types.StreamResponse{{Done: true}}},
			// Round 2: after nudge, LLM produces answer
			{chunks: []types.StreamResponse{
				{Content: "Here is the answer.", Done: true},
			}},
		},
	}

	engine := newTestEngine(t, mock)
	state := &types.AgentState{}
	ctx := context.Background()

	_, err := engine.executeLoop(ctx, state, "test query", emptyMessages(), emptyTools(), "sess-1", "msg-1")

	assert.NoError(t, err)
	assert.True(t, state.IsComplete)
	assert.Equal(t, "Here is the answer.", state.FinalAnswer)
}

// ---------------------------------------------------------------------------
// TC5: FinishReason propagation through streamThinkingToEventBus
// ---------------------------------------------------------------------------

func TestStreamThinkingToEventBus_PropagatesFinishReason(t *testing.T) {
	tests := []struct {
		name         string
		finishReason string
		wantReason   string
	}{
		{"stop", "stop", "stop"},
		{"tool_calls", "tool_calls", "tool_calls"},
		{"length", "length", "length"},
		{"empty_fallback", "", "stop"}, // empty FinishReason → fallback to "stop"
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mock := &mockChat{
				responses: []mockResponse{
					{chunks: []types.StreamResponse{
						{Content: "test content", Done: true, FinishReason: tt.finishReason},
					}},
				},
			}

			engine := newTestEngine(t, mock)
			ctx := context.Background()
			msgs := []chat.Message{{Role: "user", Content: "test"}}
			tools := []chat.Tool{}

			resp, err := engine.streamThinkingToEventBus(ctx, msgs, tools, 0, "sess-1")

			assert.NoError(t, err)
			assert.Equal(t, tt.wantReason, resp.FinishReason)
		})
	}
}

func TestStreamThinkingToEventBus_SetsCompletionTokenBudget(t *testing.T) {
	t.Run("honors an explicit 4096 budget", func(t *testing.T) {
		mock := &mockChat{
			responses: []mockResponse{
				{chunks: []types.StreamResponse{{Content: "ok", Done: true, FinishReason: "stop"}}},
			},
		}
		engine := newTestEngine(t, mock, withMaxCompletionTokens(4096))
		_, err := engine.streamThinkingToEventBus(context.Background(),
			[]chat.Message{{Role: "user", Content: "test"}}, nil, 0, "sess-1")
		require.NoError(t, err)
		require.Len(t, mock.opts, 1)
		assert.Zero(t, mock.opts[0].MaxTokens)
		assert.Equal(t, 4096, mock.opts[0].MaxCompletionTokens)
	})

	t.Run("defaults when unset", func(t *testing.T) {
		mock := &mockChat{
			responses: []mockResponse{
				{chunks: []types.StreamResponse{{Content: "ok", Done: true, FinishReason: "stop"}}},
			},
		}
		engine := newTestEngine(t, mock)
		_, err := engine.streamThinkingToEventBus(context.Background(),
			[]chat.Message{{Role: "user", Content: "test"}}, nil, 0, "sess-1")
		require.NoError(t, err)
		require.Len(t, mock.opts, 1)
		assert.Zero(t, mock.opts[0].MaxTokens)
		assert.Equal(t, types.DefaultSmartReasoningMaxCompletionTokens, mock.opts[0].MaxCompletionTokens)
	})

	t.Run("defaults to the write-file budget when a sandbox is bound", func(t *testing.T) {
		mock := &mockChat{
			responses: []mockResponse{
				{chunks: []types.StreamResponse{{Content: "ok", Done: true, FinishReason: "stop"}}},
			},
		}
		engine := newTestEngine(t, mock, func(cfg *types.AgentConfig) {
			cfg.SandboxConfigID = "cfg-a"
		})
		_, err := engine.streamThinkingToEventBus(context.Background(),
			[]chat.Message{{Role: "user", Content: "test"}}, nil, 0, "sess-1")
		require.NoError(t, err)
		require.Len(t, mock.opts, 1)
		assert.Zero(t, mock.opts[0].MaxTokens)
		assert.Equal(t, types.DefaultAgentMaxCompletionTokens, mock.opts[0].MaxCompletionTokens)
	})

	t.Run("preserves explicit higher budget", func(t *testing.T) {
		mock := &mockChat{
			responses: []mockResponse{
				{chunks: []types.StreamResponse{{Content: "ok", Done: true, FinishReason: "stop"}}},
			},
		}
		engine := newTestEngine(t, mock, withMaxCompletionTokens(64000))
		_, err := engine.streamThinkingToEventBus(context.Background(),
			[]chat.Message{{Role: "user", Content: "test"}}, nil, 0, "sess-1")
		require.NoError(t, err)
		require.Len(t, mock.opts, 1)
		assert.Zero(t, mock.opts[0].MaxTokens)
		assert.Equal(t, 64000, mock.opts[0].MaxCompletionTokens)
	})
}

// TestStreamThinkingToEventBus_RoutesReasoningAndAnswerSeparately is the
// regression guard for the "answer first shows under Thinking, then jumps to
// the answer area" UX bug. A natural-stop response that carries reasoning in
// the dedicated reasoning channel (ResponseTypeThinking) plus plain answer
// content (ResponseTypeAnswer) must route the reasoning to thought events and
// the answer live to final-answer events — never the reverse.
func TestStreamThinkingToEventBus_RoutesReasoningAndAnswerSeparately(t *testing.T) {
	mock := &mockChat{
		responses: []mockResponse{
			{chunks: []types.StreamResponse{
				{ResponseType: types.ResponseTypeThinking, Content: "let me reason"},
				{ResponseType: types.ResponseTypeThinking, Content: "", Done: true},
				{ResponseType: types.ResponseTypeAnswer, Content: "The answer "},
				{ResponseType: types.ResponseTypeAnswer, Content: "is 42.", Done: true, FinishReason: "stop"},
			}},
		},
	}

	engine := newTestEngine(t, mock)
	var thoughts, answers string
	engine.eventBus.On(event.EventAgentThought, func(_ context.Context, evt event.Event) error {
		if d, ok := evt.Data.(event.AgentThoughtData); ok {
			thoughts += d.Content
		}
		return nil
	})
	engine.eventBus.On(event.EventAgentFinalAnswer, func(_ context.Context, evt event.Event) error {
		if d, ok := evt.Data.(event.AgentFinalAnswerData); ok {
			answers += d.Content
		}
		return nil
	})

	resp, err := engine.streamThinkingToEventBus(context.Background(),
		emptyMessages(), emptyTools(), 0, "sess-1")
	require.NoError(t, err)

	assert.Equal(t, "let me reason", thoughts, "reasoning_content must stream to thought events")
	assert.Equal(t, "The answer is 42.", answers, "plain answer content must stream live to final-answer events")
	assert.True(t, resp.AnswerStreamed, "AnswerStreamed must be set when answer text was streamed live")
	assert.NotEmpty(t, resp.AnswerEventID, "AnswerEventID must identify the live answer stream")
}

// TestStreamThinkingToEventBus_SplitsInlineThinkBlock verifies that models which
// embed reasoning inline as <think>…</think> in the content channel still have
// their reasoning routed to thought events and only the real answer streamed to
// the final-answer area.
func TestStreamThinkingToEventBus_SplitsInlineThinkBlock(t *testing.T) {
	mock := &mockChat{
		responses: []mockResponse{
			{chunks: []types.StreamResponse{
				{
					ResponseType: types.ResponseTypeAnswer, Content: "<think>hidden reasoning</think>Visible answer.",
					Done: true, FinishReason: "stop",
				},
			}},
		},
	}

	engine := newTestEngine(t, mock)
	var thoughts, answers string
	engine.eventBus.On(event.EventAgentThought, func(_ context.Context, evt event.Event) error {
		if d, ok := evt.Data.(event.AgentThoughtData); ok {
			thoughts += d.Content
		}
		return nil
	})
	engine.eventBus.On(event.EventAgentFinalAnswer, func(_ context.Context, evt event.Event) error {
		if d, ok := evt.Data.(event.AgentFinalAnswerData); ok {
			answers += d.Content
		}
		return nil
	})

	_, err := engine.streamThinkingToEventBus(context.Background(),
		emptyMessages(), emptyTools(), 0, "sess-1")
	require.NoError(t, err)

	assert.Equal(t, "hidden reasoning", thoughts, "inline <think> content must route to thought events")
	assert.Equal(t, "Visible answer.", answers, "answer outside <think> must stream to final-answer events")
}

// TestExecuteLoop_NaturalStop_DoesNotDuplicateAnswer ensures the natural-stop
// branch does not re-emit the full answer (it was already streamed live), so
// the final-answer content appears exactly once instead of streaming under
// Thinking and then "jumping" to a duplicate answer block.
func TestExecuteLoop_NaturalStop_DoesNotDuplicateAnswer(t *testing.T) {
	mock := &mockChat{
		responses: []mockResponse{
			{chunks: []types.StreamResponse{
				{ResponseType: types.ResponseTypeAnswer, Content: "Hello "},
				{ResponseType: types.ResponseTypeAnswer, Content: "world", Done: true, FinishReason: "stop"},
			}},
		},
	}

	engine := newTestEngine(t, mock)
	var answerContent string
	var doneCount int
	engine.eventBus.On(event.EventAgentFinalAnswer, func(_ context.Context, evt event.Event) error {
		if d, ok := evt.Data.(event.AgentFinalAnswerData); ok {
			answerContent += d.Content
			if d.Done {
				doneCount++
			}
		}
		return nil
	})

	state := &types.AgentState{}
	_, err := engine.executeLoop(context.Background(), state, "test query",
		emptyMessages(), emptyTools(), "sess-1", "msg-1")
	require.NoError(t, err)

	assert.True(t, state.IsComplete)
	assert.Equal(t, "Hello world", state.FinalAnswer)
	assert.Equal(t, "Hello world", answerContent,
		"answer content must be emitted exactly once (streamed live, not re-emitted by the natural-stop branch)")
	assert.GreaterOrEqual(t, doneCount, 1, "a Done marker must close the answer stream")
}

// TestExecuteLoop_EndTurnTerminates ensures Anthropic-style end_turn is treated
// like OpenAI's stop when no tool calls are present. Otherwise the ReAct loop
// keeps asking the model again and streams repeated answer chunks.
func TestExecuteLoop_EndTurnTerminates(t *testing.T) {
	mock := &mockChat{
		responses: []mockResponse{
			{chunks: []types.StreamResponse{
				{ResponseType: types.ResponseTypeAnswer, Content: "The answer.", Done: true, FinishReason: "end_turn"},
			}},
		},
	}

	engine := newTestEngine(t, mock)
	state := &types.AgentState{}
	_, err := engine.executeLoop(context.Background(), state, "test query",
		emptyMessages(), emptyTools(), "sess-1", "msg-1")
	require.NoError(t, err)

	assert.True(t, state.IsComplete)
	assert.Equal(t, "The answer.", state.FinalAnswer)
	assert.Equal(t, 1, mock.callCount, "end_turn must end the loop after the first model call")
}

func TestStreamFinalAnswerToEventBus_EmitsDoneWhenProviderEndsWithEmptyChunk(t *testing.T) {
	mock := &mockChat{
		responses: []mockResponse{
			{chunks: []types.StreamResponse{
				{ResponseType: types.ResponseTypeAnswer, Content: "final answer", Done: false},
				{ResponseType: types.ResponseTypeAnswer, Done: true, FinishReason: "stop"},
			}},
		},
	}

	engine := newTestEngine(t, mock)
	var finalAnswerEvents []event.AgentFinalAnswerData
	engine.eventBus.On(event.EventAgentFinalAnswer, func(_ context.Context, evt event.Event) error {
		data, ok := evt.Data.(event.AgentFinalAnswerData)
		require.True(t, ok)
		finalAnswerEvents = append(finalAnswerEvents, data)
		return nil
	})

	state := &types.AgentState{}
	err := engine.streamFinalAnswerToEventBus(context.Background(), "test query", state, "sess-1", emptyMessages())

	require.NoError(t, err)
	require.Len(t, finalAnswerEvents, 2)
	assert.False(t, finalAnswerEvents[0].Done)
	assert.True(t, finalAnswerEvents[1].Done)
	assert.Equal(t, "final answer", finalAnswerEvents[0].Content+finalAnswerEvents[1].Content,
		"a decoder may hold a short suffix until Done to rule out a split model handle")
	assert.Equal(t, "final answer", state.FinalAnswer)
}

func TestIsTransientErrorClassification(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"rate limited", &api.HTTPError{StatusCode: 429}, true},
		{"server error", fmt.Errorf("chat: %w", &api.HTTPError{StatusCode: 503}), true},
		{
			"bad request mentioning a status",
			&api.HTTPError{StatusCode: 400, Body: "max_tokens 5000 > 500 timeout"}, false,
		},
		{"transport", &api.TransportError{Op: "send request", Err: errors.New("dial tcp: refused")}, true},
		{"unexpected eof", fmt.Errorf("read: %w", io.ErrUnexpectedEOF), true},
		{"user stop", fmt.Errorf("round: %w", context.Canceled), false},
		{"stream text with status", errors.New("LLM stream error: upstream returned 502"), true},
		{"stream text with longer number", errors.New("LLM stream error: max_tokens must be <= 5000"), false},
		{"stream ended early", fmt.Errorf("LLM stream error: %s", types.StreamEndedEarlyError), true},
		{"empty choices sentinel", fmt.Errorf("%w: %s", api.ErrEmptyResponse, `{"choices":[]}`), true},
		{"empty choices text", errors.New("LLM call failed: no response from API"), true},
		{"invalid key", errors.New("LLM stream error: invalid api key"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, isTransientError(tc.err))
		})
	}
}

func TestStreamLLMIncompleteFinishIsAStreamError(t *testing.T) {
	model := &mockChat{responses: []mockResponse{{chunks: []types.StreamResponse{
		{ResponseType: types.ResponseTypeAnswer, Content: "partial"},
		{ResponseType: types.ResponseTypeAnswer, Done: true, FinishReason: types.FinishReasonIncomplete},
	}}}}
	engine := newTestEngine(t, model)

	_, err := engine.streamLLMToEventBus(context.Background(), nil, nil, nil)

	require.Error(t, err, "a stream cut before its finish reason is not a completed turn")
	require.True(t, isTransientError(err))
}

func TestWebFetchUnknownReferenceIsAnItemError(t *testing.T) {
	engine := newTestEngine(t, &mockChat{})
	engine.toolRegistry = agenttools.NewToolRegistry()
	engine.toolRegistry.RegisterTool(agenttools.NewWebFetchTool(nil))
	calls := []types.LLMToolCall{{
		ID: "fetch",
		Function: types.FunctionCall{
			Name:      agenttools.ToolWebFetch,
			Arguments: `{"items":[{"url":"url://999"}]}`,
		},
	}}
	engine.modelContext.DecodeToolCalls(calls)
	require.Equal(t, []string{"url://999"}, calls[0].UnresolvedHandles)
	result := engine.runToolCall(t.Context(), calls[0], 0, 0, 1, "session", "message")
	require.NotNil(t, result.Result)
	require.Contains(t, result.Result.Output, "unknown_page_reference")
	require.NotContains(t, result.Result.Error, "unresolved model handles")
	// Other namespaces still fail closed before tool execution.
	calls[0].UnresolvedHandles = []string{"res://9999"}
	result = engine.runToolCall(t.Context(), calls[0], 0, 0, 1, "session", "message")
	require.Contains(t, result.Result.Error, "unresolved model handles")
}

func TestRoutedStreamIsNotReplayedAfterOutput(t *testing.T) {
	model := &mockChat{responses: []mockResponse{{chunks: []types.StreamResponse{
		{ResponseType: types.ResponseTypeThinking, Content: "visible", NoReplay: true},
		{ResponseType: types.ResponseTypeError, Content: types.StreamEndedEarlyError, Done: true},
	}}}}
	engine := newTestEngine(t, model)
	_, err := engine.streamLLMToEventBus(t.Context(), nil, nil, nil)
	require.Error(t, err)
	require.False(t, isTransientError(err))
}

func TestCallLLMWithRetryHTTPStreamGatewayErrors(t *testing.T) {
	utils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(utils.ResetSSRFWhitelistForTest)

	newHTTPModel := func(t *testing.T, handler http.HandlerFunc) chat.Chat {
		t.Helper()
		srv := httptest.NewServer(handler)
		t.Cleanup(srv.Close)
		return openaicompletions.New(openaicompletions.Config{
			Endpoint: api.Endpoint{BaseURL: srv.URL, Model: "fixture", ModelID: "fixture", Client: srv.Client()},
			Settings: api.DefaultOpenAICompletions(),
		})
	}

	t.Run("retries SSE gateway throttling and recovers", func(t *testing.T) {
		var calls atomic.Int32
		model := newHTTPModel(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			if calls.Add(1) == 1 {
				_, _ = io.WriteString(w, "data: {\"code\":429,\"msg\":\"调用频率（qpm）超限\"}\n\n")
				return
			}
			_, _ = io.WriteString(w,
				"data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		})
		engine := newTestEngine(t, model)
		msgs := []chat.Message{{Role: "user", Content: "hi"}}
		resp, err := engine.callLLMWithRetry(context.Background(), &msgs, nil, &types.AgentState{}, "hi", 0, "s-1")
		require.NoError(t, err)
		require.Equal(t, "ok", resp.Content)
		require.EqualValues(t, 2, calls.Load())
	})

	t.Run("fails fast on SSE and JSON HTTP-200 gateway 401", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			contentType string
			body        string
		}{
			{"sse 401", "text/event-stream", "data: {\"code\":401,\"msg\":\"invalid api key\"}\n\ndata: [DONE]\n\n"},
			{"json 401", "application/json", `{"code":401,"msg":"invalid api key"}`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var calls atomic.Int32
				model := newHTTPModel(t, func(w http.ResponseWriter, _ *http.Request) {
					calls.Add(1)
					w.Header().Set("Content-Type", tc.contentType)
					_, _ = io.WriteString(w, tc.body)
				})
				engine := newTestEngine(t, model)
				msgs := []chat.Message{{Role: "user", Content: "hi"}}
				_, err := engine.callLLMWithRetry(context.Background(), &msgs, nil, &types.AgentState{}, "hi", 0, "s-1")
				require.Error(t, err)
				require.Contains(t, err.Error(), "401")
				require.EqualValues(t, 1, calls.Load())
			})
		}
	})

	t.Run("ErrEmptyResponse with overflow substring retries without compacting history", func(t *testing.T) {
		var calls atomic.Int32
		model := newHTTPModel(t, func(w http.ResponseWriter, _ *http.Request) {
			if calls.Add(1) == 1 {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"choices":[],"note":"exceeds the context window"}`)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w,
				"data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		})
		engine := newTestEngine(t, model)
		msgs := []chat.Message{
			{Role: "system", Content: "sys"},
			{Role: "user", Content: "first"},
			{Role: "assistant", Content: "reply"},
			{Role: "user", Content: "keep-intact"},
		}
		origLen := len(msgs)
		resp, err := engine.callLLMWithRetry(
			context.Background(), &msgs, nil, &types.AgentState{}, "keep-intact", 0, "s-1",
		)
		require.NoError(t, err)
		require.Equal(t, "ok", resp.Content)
		require.EqualValues(t, 2, calls.Load())
		require.Len(t, msgs, origLen)
		require.Equal(t, "keep-intact", msgs[origLen-1].Content)
	})
}
