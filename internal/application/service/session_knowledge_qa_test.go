package service

import (
	"context"
	"strings"
	"testing"
	"time"

	chatpipeline "github.com/Tencent/WeKnora/internal/application/service/chat_pipeline"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/models/asr"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/models/vlm"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type captureChatModel struct {
	lastMessages []chat.Message
	chunks       []types.StreamResponse
}

func (m *captureChatModel) Chat(
	context.Context,
	[]chat.Message,
	*chat.ChatOptions,
) (*types.ChatResponse, error) {
	return nil, nil
}

func (m *captureChatModel) ChatStream(
	_ context.Context,
	messages []chat.Message,
	_ *chat.ChatOptions,
) (<-chan types.StreamResponse, error) {
	m.lastMessages = append([]chat.Message(nil), messages...)

	chunks := m.chunks
	if len(chunks) == 0 {
		chunks = []types.StreamResponse{{ResponseType: types.ResponseTypeAnswer, Content: "ok", Done: true}}
	}
	ch := make(chan types.StreamResponse, len(chunks))
	for _, chunk := range chunks {
		ch <- chunk
	}
	close(ch)
	return ch, nil
}

func (m *captureChatModel) GetModelName() string { return "capture" }
func (m *captureChatModel) GetModelID() string   { return "capture" }

type fixtureKnowledgeSearch struct{ result *types.SearchResult }

func (p fixtureKnowledgeSearch) ActivationEvents() []types.EventType {
	return []types.EventType{types.CHUNK_SEARCH_PARALLEL}
}

func (p fixtureKnowledgeSearch) OnEvent(_ context.Context, _ types.EventType, cm *types.ChatManage, next func() *chatpipeline.PluginError) *chatpipeline.PluginError {
	cm.SearchResult = []*types.SearchResult{p.result}
	return next()
}

func TestKnowledgeQAReferencesFollowAnswer(t *testing.T) {
	const prompt = "只根据检索材料回答；材料不足时说明原因。"
	for _, tc := range []struct {
		name, first, last, finish string
		citations, wantReferences bool
	}{
		{name: "refusal", first: "抱歉，当前提供的检索", last: "材料中没有涉及设备六系统的内容。建议查阅设备维护手册。", finish: "stop", citations: true},
		{name: "english refusal", first: "The provided materials do not ", last: "answer the question.", finish: "stop", citations: true},
		{name: "no inline citation", first: "抛料率", last: "上限为 1%。", finish: "stop", citations: true, wantReferences: true},
		{name: "citations disabled", first: "抛料率上限为 1%。", finish: "stop", wantReferences: true},
		{name: "partial answer", first: "当前提供的检索材料中没有涉及设备六系统。", last: "不过，材料明确规定抛料率上限为 1%。", finish: "stop", wantReferences: true},
		{name: "truncated answer", first: "当前提供的检索材料中没有涉及设备六系统。", finish: "length", wantReferences: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, svc, models := sharedChatFixture()
			model := &captureChatModel{chunks: []types.StreamResponse{
				{ResponseType: types.ResponseTypeThinking, Content: "当前提供的检索材料中没有涉及设备六系统。"},
				{ResponseType: types.ResponseTypeAnswer, Content: tc.first},
				{ResponseType: types.ResponseTypeAnswer, Content: tc.last, Done: true, FinishReason: tc.finish},
			}}
			models.chatModel = model
			result := &types.SearchResult{
				ID: "chunk-1", KnowledgeID: "doc", KnowledgeBaseID: "shared", KnowledgeTitle: "抛料率指标", Content: "抛料率上限为 1%。",
			}
			svc.eventManager = chatpipeline.NewEventManager()
			svc.eventManager.Register(fixtureKnowledgeSearch{result})
			chatpipeline.NewPluginMerge(svc.eventManager, nil, nil)
			chatpipeline.NewPluginIntoChatMessage(svc.eventManager, nil, nil)
			chatpipeline.NewPluginChatCompletionStream(svc.eventManager, models)

			bus := event.NewEventBus()
			var refs []*types.SearchResult
			bus.On(event.EventAgentReferences, func(_ context.Context, evt event.Event) error {
				refs = append(refs, evt.Data.(event.AgentReferencesData).References.([]*types.SearchResult)...)
				return nil
			})
			var answer strings.Builder
			done := make(chan string, 1)
			bus.On(event.EventAgentFinalAnswer, func(_ context.Context, evt event.Event) error {
				data := evt.Data.(event.AgentFinalAnswerData)
				answer.WriteString(data.Content)
				if data.Done {
					done <- answer.String()
				}
				return nil
			})
			require.NoError(t, svc.KnowledgeQA(ctx, &types.QARequest{
				Session: &types.Session{ID: "session-b", TenantID: 2}, TurnLeaseHeld: true,
				Query: "设备六系统包括哪些？",
				CustomAgent: &types.CustomAgent{ID: "equipment", TenantID: 2, Config: types.CustomAgentConfig{
					AgentMode: types.AgentModeQuickAnswer, ModelID: "caller-model", KnowledgeBases: []string{"shared"},
					SystemPrompt: prompt, CitationEnabled: &tc.citations,
				}},
			}, bus))
			select {
			case text := <-done:
				require.Equal(t, tc.first+tc.last, text)
			case <-time.After(3 * time.Second):
				t.Fatal("answer stream did not finish")
			}
			require.Contains(t, model.lastMessages[0].Content, prompt)
			require.Contains(t, model.lastMessages[len(model.lastMessages)-1].Content, result.Content)
			if tc.wantReferences {
				require.Len(t, refs, 1, "references must be delivered before the answer closes")
				require.Equal(t, result.ID, refs[0].ID)
			} else {
				require.Empty(t, refs, "an explicit refusal must not emit unrelated references")
			}
		})
	}
}

type stubModelService struct {
	chatModel       chat.Chat
	modelsByID      map[string]*types.Model
	availableModels []*types.Model
}

func (s *stubModelService) CreateModel(context.Context, *types.Model) error {
	return nil
}

func (s *stubModelService) CopyModel(context.Context, string, string) (*types.Model, error) {
	return nil, nil
}

func (s *stubModelService) GetModelByID(_ context.Context, id string) (*types.Model, error) {
	return s.modelsByID[id], nil
}

func (s *stubModelService) ListModels(context.Context) ([]*types.Model, error) {
	return s.availableModels, nil
}

func (s *stubModelService) UpdateModel(context.Context, *types.Model) error {
	return nil
}

func (s *stubModelService) DeleteModel(context.Context, string) error {
	return nil
}

func (s *stubModelService) UpdateModelCredentials(
	context.Context, string, *string, *string,
) (*types.Model, error) {
	return nil, nil
}

func (s *stubModelService) ClearModelCredential(context.Context, string, string) error {
	return nil
}

func (s *stubModelService) GetEmbeddingModel(context.Context, string) (embedding.Embedder, error) {
	return nil, nil
}

func (s *stubModelService) GetEmbeddingModelForTenant(context.Context, string, uint64) (embedding.Embedder, error) {
	return nil, nil
}

func (s *stubModelService) GetRerankModel(context.Context, string) (rerank.Reranker, error) {
	return nil, nil
}

func (s *stubModelService) GetChatModel(context.Context, string) (chat.Chat, error) {
	return s.chatModel, nil
}

func (s *stubModelService) GetVLMModel(context.Context, string) (vlm.VLM, error) {
	return nil, nil
}

func (s *stubModelService) GetASRModel(context.Context, string) (asr.ASR, error) {
	return nil, nil
}

func TestHandleModelFallback_IncludesHistoryMessages(t *testing.T) {
	chatModel := &captureChatModel{}
	svc := &sessionService{
		modelService: &stubModelService{chatModel: chatModel},
	}

	bus := event.NewEventBus()
	cm := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			SessionID:      "session-1",
			Query:          "现在还能继续讲吗？",
			ChatModelID:    "chat-model",
			FallbackPrompt: "Answer the latest user question: {{query}}",
			SummaryConfig: types.SummaryConfig{
				Temperature: 0.2,
			},
			Language: "zh-CN",
		},
		PipelineState: types.PipelineState{
			History: []*types.History{
				{
					Query:  "先介绍一下 WeKnora",
					Answer: "WeKnora 是一个知识库问答系统。",
				},
			},
		},
		PipelineContext: types.PipelineContext{
			EventBus: bus.AsEventBusInterface(),
		},
	}

	svc.handleModelFallback(context.Background(), cm)

	// Corrected fallback shape: a system message carries the fallback
	// instruction, history is replayed in the middle, and the turn ends on the
	// user's question. Previously the system message was dropped entirely.
	require.Len(t, chatModel.lastMessages, 4)
	assert.Equal(t, "system", chatModel.lastMessages[0].Role)
	assert.Contains(t, chatModel.lastMessages[0].Content, "Answer the latest user question")
	assert.Equal(t, "user", chatModel.lastMessages[1].Role)
	assert.Equal(t, "先介绍一下 WeKnora", chatModel.lastMessages[1].Content)
	assert.Equal(t, "assistant", chatModel.lastMessages[2].Role)
	assert.Equal(t, "WeKnora 是一个知识库问答系统。", chatModel.lastMessages[2].Content)
	assert.Equal(t, "user", chatModel.lastMessages[3].Role)
	assert.Contains(t, chatModel.lastMessages[3].Content, "现在还能继续讲吗？")
}
