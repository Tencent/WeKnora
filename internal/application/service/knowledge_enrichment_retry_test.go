package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

// Summary and question tasks call the LLM before indexing its output. These
// tests pin that an index failure neither replays the LLM on retry nor keeps
// retrying a permanent embedding rejection.

// countingChatModel answers every call with the same reply and counts calls.
type countingChatModel struct {
	mu        sync.Mutex
	reply     string
	callCount int
}

func (m *countingChatModel) Chat(context.Context, []chat.Message, *chat.ChatOptions) (*types.ChatResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.callCount++
	return &types.ChatResponse{Content: m.reply}, nil
}

func (m *countingChatModel) ChatStream(
	context.Context, []chat.Message, *chat.ChatOptions,
) (<-chan types.StreamResponse, error) {
	return nil, nil
}
func (m *countingChatModel) GetModelName() string { return "counting-chat" }
func (m *countingChatModel) GetModelID() string   { return "counting-chat" }

func (m *countingChatModel) calls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.callCount
}

// rejectingEmbedder fails every call with the configured provider error.
type rejectingEmbedder struct {
	*deterministicTestEmbedder
	rejection error
}

func (e *rejectingEmbedder) Embed(context.Context, string) ([]float32, error) {
	return nil, e.rejection
}

func (e *rejectingEmbedder) BatchEmbed(context.Context, []string) ([][]float32, error) {
	return nil, e.rejection
}

func (e *rejectingEmbedder) BatchEmbedWithPool(context.Context, embedding.Embedder, []string) ([][]float32, error) {
	return nil, e.rejection
}

// enrichmentModels serves one chat model and one embedder for every model ID.
type enrichmentModels struct {
	*reparseModelCatalog
	chatModel chat.Chat
	embedder  embedding.Embedder
}

func (m enrichmentModels) GetChatModel(context.Context, string) (chat.Chat, error) {
	return m.chatModel, nil
}

func (m enrichmentModels) GetEmbeddingModel(context.Context, string) (embedding.Embedder, error) {
	return m.embedder, nil
}

func (m enrichmentModels) GetEmbeddingModelForTenant(context.Context, string, uint64) (embedding.Embedder, error) {
	return m.embedder, nil
}

// failFirstIndexEngine fails the first BatchIndex with a transient error
// (as a vector store or embedding outage would) and delegates afterwards.
type failFirstIndexEngine struct {
	interfaces.RetrieveEngineService
	mu       sync.Mutex
	failNext error
}

func (e *failFirstIndexEngine) BatchIndex(
	ctx context.Context, embedder embedding.Embedder, infos []*types.IndexInfo, retrieverTypes []types.RetrieverType,
) error {
	e.mu.Lock()
	failure := e.failNext
	e.failNext = nil
	e.mu.Unlock()
	if failure != nil {
		return failure
	}
	return e.RetrieveEngineService.BatchIndex(ctx, embedder, infos, retrieverTypes)
}

// singleEngineRegistry resolves every engine type to one wrapped engine.
type singleEngineRegistry struct {
	interfaces.RetrieveEngineRegistry
	engine interfaces.RetrieveEngineService
}

func (r singleEngineRegistry) GetRetrieveEngineService(
	types.RetrieverEngineType,
) (interfaces.RetrieveEngineService, error) {
	return r.engine, nil
}

func (r singleEngineRegistry) GetAllRetrieveEngineServices() []interfaces.RetrieveEngineService {
	return []interfaces.RetrieveEngineService{r.engine}
}

// failFirstIndexWrite makes the harness's first index write fail transiently.
func failFirstIndexWrite(t *testing.T, h *reparseE2EHarness) {
	t.Helper()
	engine, err := h.svc.retrieveEngine.GetRetrieveEngineService(types.SQLiteRetrieverEngineType)
	require.NoError(t, err)
	h.svc.retrieveEngine = singleEngineRegistry{
		RetrieveEngineRegistry: h.svc.retrieveEngine,
		engine: &failFirstIndexEngine{
			RetrieveEngineService: engine,
			failNext:              errors.New("503 service unavailable from embedding provider"),
		},
	}
}

var unauthorizedEmbedding = &api.HTTPError{StatusCode: http.StatusUnauthorized, Body: "invalid api key"}

// enrichmentFixture is one document in the finalizing state with two text
// chunks, waiting on a single enrichment subtask.
type enrichmentFixture struct {
	harness   *reparseE2EHarness
	knowledge *types.Knowledge
	chunkIDs  []string
	attempt   int
	chatModel *countingChatModel
}

func newEnrichmentFixture(t *testing.T, chatReply string, embedder embedding.Embedder) *enrichmentFixture {
	t.Helper()
	h := newReparseE2EHarness(t)
	knowledge := &types.Knowledge{
		ID: uuid.NewString(), TenantID: h.tenant.ID, KnowledgeBaseID: h.kb.ID, Title: "接入指南",
		ParseStatus: types.ParseStatusFinalizing, SummaryStatus: types.SummaryStatusPending,
		PendingSubtasksCount: 1, Metadata: types.JSON(legacyUploadMetadata),
	}
	require.NoError(t, h.db.Create(knowledge).Error)
	chunkIDs := []string{uuid.NewString(), uuid.NewString()}
	body := strings.Repeat("这份文档说明如何接入知识库并配置检索参数。", 20)
	for i, id := range chunkIDs {
		require.NoError(t, h.db.Create(&types.Chunk{
			ID: id, TenantID: knowledge.TenantID, KnowledgeID: knowledge.ID, KnowledgeBaseID: h.kb.ID,
			ChunkType: types.ChunkTypeText, Content: body, ChunkIndex: i, StartAt: i * len(body),
			ContentRevision: 2, IsEnabled: true,
		}).Error)
	}

	chatModel := &countingChatModel{reply: chatReply}
	if embedder == nil {
		embedder = h.models.models[h.kb.EmbeddingModelID]
	}
	h.svc.modelService = enrichmentModels{reparseModelCatalog: h.models, chatModel: chatModel, embedder: embedder}
	h.svc.config = &config.Config{Conversation: &config.ConversationConfig{
		GenerateSummaryPrompt:   "Summarize:\n{{content}}",
		GenerateQuestionsPrompt: "Generate {{question_count}} questions:\n{{content}}",
	}}
	require.NoError(t, h.db.Model(h.kb).Updates(map[string]any{
		"summary_model_id": chatModel.GetModelID(),
		"question_generation_config": &types.QuestionGenerationConfig{
			Enabled: true, QuestionCount: 2,
		},
	}).Error)

	_, attempt, err := h.svc.spanTracker.OpenAttempt(context.Background(), knowledge.ID, "")
	require.NoError(t, err)
	return &enrichmentFixture{
		harness: h, knowledge: knowledge, chunkIDs: chunkIDs, attempt: attempt, chatModel: chatModel,
	}
}

func (f *enrichmentFixture) runSummary(retried int) error {
	payload, err := json.Marshal(types.SummaryGenerationPayload{
		TenantID: f.knowledge.TenantID, KnowledgeID: f.knowledge.ID,
		KnowledgeBaseID: f.knowledge.KnowledgeBaseID, Attempt: f.attempt,
	})
	if err != nil {
		return err
	}
	ctx := types.WithTaskRetryMetadata(context.Background(), retried, 3)
	return f.harness.svc.ProcessSummaryGeneration(ctx, asynq.NewTask(types.TypeSummaryGeneration, payload))
}

func (f *enrichmentFixture) runQuestions(retried int) error {
	payload, err := json.Marshal(types.QuestionGenerationPayload{
		TenantID: f.knowledge.TenantID, KnowledgeID: f.knowledge.ID,
		KnowledgeBaseID: f.knowledge.KnowledgeBaseID, ChunkIDs: f.chunkIDs, Attempt: f.attempt,
	})
	if err != nil {
		return err
	}
	ctx := types.WithTaskRetryMetadata(context.Background(), retried, 3)
	return f.harness.svc.ProcessQuestionGeneration(ctx, asynq.NewTask(types.TypeQuestionGeneration, payload))
}

func (f *enrichmentFixture) pendingSubtasks(t *testing.T) int {
	t.Helper()
	saved, err := f.harness.svc.repo.GetKnowledgeByID(context.Background(), f.knowledge.TenantID, f.knowledge.ID)
	require.NoError(t, err)
	return saved.PendingSubtasksCount
}

func (f *enrichmentFixture) summaryChunks(t *testing.T) []*types.Chunk {
	t.Helper()
	var chunks []*types.Chunk
	require.NoError(t, f.harness.db.Where("knowledge_id = ? AND chunk_type = ?",
		f.knowledge.ID, types.ChunkTypeSummary).Find(&chunks).Error)
	return chunks
}

func (f *enrichmentFixture) indexedSourceIDs(t *testing.T, chunkID string) []string {
	t.Helper()
	var sourceIDs []string
	require.NoError(t, f.harness.db.Table("lite_embeddings").Where("chunk_id = ?", chunkID).
		Pluck("source_id", &sourceIDs).Error)
	return sourceIDs
}

func (f *enrichmentFixture) storedQuestions(t *testing.T, chunkID string) []types.GeneratedQuestion {
	t.Helper()
	chunk, err := f.harness.svc.chunkRepo.GetChunkByID(context.Background(), f.knowledge.TenantID, chunkID)
	require.NoError(t, err)
	metadata, err := chunk.DocumentMetadata()
	require.NoError(t, err)
	require.NotNil(t, metadata)
	return metadata.GeneratedQuestions
}

const summaryReply = "本文档说明如何接入知识库并配置检索参数。"

// A rejected embedding key (401 Unauthorized) cannot recover by replaying, so
// the first attempt stops the retries and still releases its finalizing slot.
func TestSummaryGenerationStopsRetryOnPermanentEmbeddingError(t *testing.T) {
	f := newEnrichmentFixture(t, summaryReply, &rejectingEmbedder{rejection: unauthorizedEmbedding})

	err := f.runSummary(0)

	require.ErrorIs(t, err, asynq.SkipRetry)
	require.ErrorIs(t, err, retriever.ErrPermanentEmbedding)
	require.Equal(t, 1, f.chatModel.calls())
	require.Zero(t, f.pendingSubtasks(t), "a SkipRetry exit is terminal and must drain the subtask slot")
}

// A transient index failure (503 Service Unavailable) is retried, but the
// retry reuses the summary already saved instead of calling the LLM again.
func TestSummaryGenerationRetryReindexesWithoutCallingLLM(t *testing.T) {
	f := newEnrichmentFixture(t, summaryReply, nil)
	failFirstIndexWrite(t, f.harness)

	err := f.runSummary(0)
	require.Error(t, err)
	require.NotErrorIs(t, err, asynq.SkipRetry)
	require.Equal(t, 1, f.pendingSubtasks(t), "a retryable failure must keep the slot for the retry")

	require.NoError(t, f.runSummary(1))

	require.Equal(t, 1, f.chatModel.calls(), "the retry must not regenerate the summary")
	summaries := f.summaryChunks(t)
	require.Len(t, summaries, 1, "the retry must not add a second summary chunk")
	require.Len(t, f.indexedSourceIDs(t, summaries[0].ID), 1)
	require.Zero(t, f.pendingSubtasks(t))
	saved, err := f.harness.svc.repo.GetKnowledgeByID(context.Background(), f.knowledge.TenantID, f.knowledge.ID)
	require.NoError(t, err)
	require.Equal(t, types.SummaryStatusCompleted, saved.SummaryStatus)
	require.Equal(t, summaryReply, saved.Description)
}

// An admin re-running the archived task after fixing a rejected embedding key
// starts again at retry count zero. The run still reuses the saved summary
// and only writes the missing index entry.
func TestSummaryGenerationManualRerunAfterPermanentFailureReusesSummary(t *testing.T) {
	f := newEnrichmentFixture(t, summaryReply, &rejectingEmbedder{rejection: unauthorizedEmbedding})
	require.ErrorIs(t, f.runSummary(0), asynq.SkipRetry)

	h := f.harness
	h.svc.modelService = enrichmentModels{
		reparseModelCatalog: h.models, chatModel: f.chatModel, embedder: h.models.models[h.kb.EmbeddingModelID],
	}
	require.NoError(t, h.db.Model(f.knowledge).UpdateColumn("pending_subtasks_count", 1).Error)

	require.NoError(t, f.runSummary(0))

	require.Equal(t, 1, f.chatModel.calls(), "the rerun must not regenerate the summary")
	summaries := f.summaryChunks(t)
	require.Len(t, summaries, 1, "the rerun must not add a second summary chunk")
	require.Len(t, f.indexedSourceIDs(t, summaries[0].ID), 1)
}

// A new summary task starts from "pending", as post-processing and summary
// refresh set it before queuing, so it generates again even when an earlier
// summary is stored.
func TestSummaryGenerationFreshDeliveryRegenerates(t *testing.T) {
	f := newEnrichmentFixture(t, summaryReply, nil)
	require.NoError(t, f.runSummary(0))
	require.NoError(t, f.harness.db.Model(f.knowledge).Updates(map[string]any{
		"pending_subtasks_count": 1, "summary_status": types.SummaryStatusPending,
	}).Error)

	require.NoError(t, f.runSummary(0))

	require.Equal(t, 2, f.chatModel.calls())
}

const questionReply = "如何接入知识库？\n如何配置检索参数？\n"

func TestQuestionGenerationStopsRetryOnPermanentEmbeddingError(t *testing.T) {
	f := newEnrichmentFixture(t, questionReply, &rejectingEmbedder{rejection: unauthorizedEmbedding})

	err := f.runQuestions(0)

	require.ErrorIs(t, err, asynq.SkipRetry)
	require.ErrorIs(t, err, retriever.ErrPermanentEmbedding)
	require.Equal(t, len(f.chunkIDs), f.chatModel.calls(), "one LLM call per chunk, no replay")
	require.Zero(t, f.pendingSubtasks(t), "a SkipRetry exit is terminal and must drain the subtask slot")
}

func TestQuestionGenerationRetryReindexesWithoutCallingLLM(t *testing.T) {
	f := newEnrichmentFixture(t, questionReply, nil)
	failFirstIndexWrite(t, f.harness)

	err := f.runQuestions(0)
	require.Error(t, err)
	require.NotErrorIs(t, err, asynq.SkipRetry)
	require.Equal(t, 1, f.pendingSubtasks(t))
	firstRunQuestions := map[string][]types.GeneratedQuestion{}
	for _, id := range f.chunkIDs {
		firstRunQuestions[id] = f.storedQuestions(t, id)
		require.Len(t, firstRunQuestions[id], 2)
	}

	require.NoError(t, f.runQuestions(1))

	require.Equal(t, len(f.chunkIDs), f.chatModel.calls(), "the retry must not regenerate questions")
	require.Zero(t, f.pendingSubtasks(t))
	for _, id := range f.chunkIDs {
		stored := f.storedQuestions(t, id)
		require.Equal(t, firstRunQuestions[id], stored, "the retry indexes the questions it already stored")
		sourceIDs := f.indexedSourceIDs(t, id)
		require.Len(t, sourceIDs, len(stored))
		for _, question := range stored {
			require.Contains(t, sourceIDs, types.GeneratedQuestionSourceID(id, question.ID))
		}
	}
}
