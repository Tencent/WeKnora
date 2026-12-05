package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/evaluation/runs"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/limiter"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/internal/utils"
	"golang.org/x/sync/errgroup"
	"gorm.io/gorm"
)

// Evaluation calls remote models and creates isolated temporary knowledge.
// Host CPU count must not turn one admin request into unbounded model traffic.
const evaluationWorkerLimit = 2

/*
corpus: pid -> content
queries: qid -> content
answers: aid -> content
qrels: qid -> pid
arels: qid -> aid
*/

// EvaluationService handles evaluation tasks for knowledge base and chat models
type EvaluationService struct {
	config               *config.Config                  // Application configuration
	dataset              interfaces.DatasetService       // Service for dataset operations
	knowledgeBaseService interfaces.KnowledgeBaseService // Service for knowledge base operations
	knowledgeService     interfaces.KnowledgeService     // Service for knowledge operations
	sessionService       interfaces.SessionService       // Service for chat sessions
	modelService         interfaces.ModelService         // Service for model operations

	evaluationMemoryStorage *evaluationMemoryStorage // In-memory storage for evaluation tasks
	runStore                *runs.Store
}

func NewEvaluationService(
	config *config.Config,
	dataset interfaces.DatasetService,
	knowledgeBaseService interfaces.KnowledgeBaseService,
	knowledgeService interfaces.KnowledgeService,
	sessionService interfaces.SessionService,
	modelService interfaces.ModelService,
	db *gorm.DB,
) interfaces.EvaluationService {
	evaluationMemoryStorage := newEvaluationMemoryStorage()
	return &EvaluationService{
		config:                  config,
		dataset:                 dataset,
		knowledgeBaseService:    knowledgeBaseService,
		knowledgeService:        knowledgeService,
		sessionService:          sessionService,
		modelService:            modelService,
		evaluationMemoryStorage: evaluationMemoryStorage,
		runStore:                runs.New(db),
	}
}

// evaluationMemoryStorage stores evaluation tasks in memory with thread-safe access
type evaluationMemoryStorage struct {
	store map[string]*types.EvaluationDetail // Map of taskID to evaluation details
	mu    *sync.RWMutex                      // Read-write lock for concurrent access
}

func newEvaluationMemoryStorage() *evaluationMemoryStorage {
	res := &evaluationMemoryStorage{
		store: make(map[string]*types.EvaluationDetail),
		mu:    &sync.RWMutex{},
	}
	return res
}

func (e *evaluationMemoryStorage) register(params *types.EvaluationDetail) {
	e.mu.Lock()
	defer e.mu.Unlock()
	logger.Infof(context.Background(), "Registering evaluation task: %s", params.Task.ID)
	e.store[params.Task.ID] = params
}

func (e *evaluationMemoryStorage) get(taskID string) (*types.EvaluationDetail, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	logger.Infof(context.Background(), "Getting evaluation task: %s", taskID)
	res, ok := e.store[taskID]
	if !ok {
		return nil, errors.New("task not found")
	}
	snapshot := *res
	if res.Task != nil {
		task := *res.Task
		snapshot.Task = &task
	}
	if res.Params != nil {
		snapshot.Params = res.Params.Clone()
	}
	if res.Metric != nil {
		metric := *res.Metric
		if metric.RetrievalNegativeMetrics != nil {
			negative := *metric.RetrievalNegativeMetrics
			if negative.FalsePositiveRate != nil {
				rate := *negative.FalsePositiveRate
				negative.FalsePositiveRate = &rate
			}
			metric.RetrievalNegativeMetrics = &negative
		}
		if metric.PositiveMetricsApplicable != nil {
			applicable := *metric.PositiveMetricsApplicable
			metric.PositiveMetricsApplicable = &applicable
		}
		snapshot.Metric = &metric
	}
	return &snapshot, nil
}

func (e *evaluationMemoryStorage) update(
	taskID string,
	fn func(params *types.EvaluationDetail),
) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	params, ok := e.store[taskID]
	if !ok {
		return errors.New("task not found")
	}
	fn(params)
	return nil
}

// EvaluationResult loads a tenant-scoped snapshot, including retained center runs after restart.
func (e *EvaluationService) EvaluationResult(
	ctx context.Context,
	taskID string,
) (*types.EvaluationDetail, error) {
	logger.Info(ctx, "Start getting evaluation result")
	logger.Infof(ctx, "Task ID: %s", taskID)

	detail, err := e.evaluationMemoryStorage.get(taskID)
	if err != nil && e.runStore != nil {
		row, loadErr := e.runStore.Get(ctx, types.MustTenantIDFromContext(ctx), taskID)
		if loadErr == nil {
			detail = decodeEvaluationSnapshot(row.SnapshotJSON)
			if detail != nil {
				err = nil
			}
		}
	}
	if err != nil {
		logger.Errorf(ctx, "Failed to get evaluation task: %v", err)
		return nil, err
	}

	tenantID := types.MustTenantIDFromContext(ctx)
	logger.Infof(
		ctx,
		"Checking tenant ID match, task tenant ID: %d, current tenant ID: %d",
		detail.Task.TenantID, tenantID,
	)

	if tenantID != detail.Task.TenantID {
		logger.Error(ctx, "Tenant ID mismatch")
		return nil, errors.New("tenant ID does not match")
	}

	logger.Info(ctx, "Evaluation result retrieved successfully")
	return detail, nil
}

// Evaluation starts a new evaluation task with given parameters
// datasetID: ID of the dataset to evaluate against
// knowledgeBaseID: ID of the knowledge base to use (empty to create new)
// chatModelID: ID of the chat model to evaluate
// rerankModelID: ID of the rerank model to evaluate
func (e *EvaluationService) Evaluation(ctx context.Context,
	datasetID string, knowledgeBaseID string, chatModelID string, rerankModelID string,
) (*types.EvaluationDetail, error) {
	if b := evaluationBinding(ctx); b != nil && b.resume != nil {
		ctx = types.WithEvaluationCorpusAccess(ctx, b.row.TenantID, b.row.KBID)
		// Resume only an existing isolated corpus and immutable parameters.
		kb, err := e.knowledgeBaseService.GetKnowledgeBaseByID(ctx, b.row.KBID)
		if err != nil {
			return nil, err
		}
		if kb == nil || kb.TenantID != b.row.TenantID {
			return nil, errors.New("retained evaluation corpus is unavailable")
		}
		if kb.Type != types.KnowledgeBaseTypeEvaluation || !kb.IsTemporary {
			// The exact retained-run association authorizes this adoption;
			// it must survive later run maintenance without publishing data.
			if err := e.runStore.SealCorpus(ctx, b.row.TenantID, b.row.ID, b.row.Owner, b.row.KBID); err != nil {
				return nil, err
			}
		}
		e.evaluationMemoryStorage.register(b.resume)
		return e.launchEvaluation(ctx, b.resume, b.row.KBID)
	}
	logger.Info(ctx, "Start evaluation")
	logger.Infof(
		ctx,
		"Dataset ID: %s, Knowledge Base ID: %s, Chat Model ID: %s, Rerank Model ID: %s",
		datasetID,
		knowledgeBaseID,
		chatModelID,
		rerankModelID,
	)

	// Get tenant ID from context for multi-tenancy support
	tenantID := types.MustTenantIDFromContext(ctx)
	logger.Infof(ctx, "Tenant ID: %d", tenantID)
	binding := evaluationBinding(ctx)
	needsChat := binding == nil || binding.config.Mode == "rag"
	if evaluationBinding(ctx) == nil {
		if admission, ok := e.dataset.(interfaces.EvaluationDatasetAdmission); ok {
			if err := admission.ValidateDatasetForEvaluation(ctx, datasetID); err != nil {
				return nil, err
			}
		}
	}
	ctx = types.WithEvaluationCorpusCreation(ctx, tenantID)
	// Setup can fail before EvalDataset takes ownership of its temporary KB.
	// Never use the caller's source KB ID as the cleanup target.
	var temporaryKBID string
	backgroundStarted := false
	defer func() {
		if temporaryKBID == "" || backgroundStarted {
			return
		}
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if err := e.knowledgeBaseService.DeleteKnowledgeBase(cleanupCtx, temporaryKBID); err != nil {
			logger.Errorf(ctx, "Failed to clean up evaluation setup KB %s: %v", temporaryKBID, err)
		}
	}()

	// Handle knowledge base creation if not provided
	if knowledgeBaseID == "" {
		logger.Info(ctx, "No knowledge base ID provided, creating new knowledge base")
		// Create new knowledge base with default evaluation settings
		// 获取默认的嵌入模型和LLM模型
		models, err := e.modelService.ListModels(ctx)
		if err != nil {
			logger.Errorf(ctx, "Failed to list models: %v", err)
			return nil, err
		}

		var embeddingModelID, llmModelID string
		for _, model := range models {
			if model == nil {
				continue
			}
			if model.Type == types.ModelTypeEmbedding {
				embeddingModelID = model.ID
			}
			if model.Type == types.ModelTypeKnowledgeQA {
				llmModelID = model.ID
			}
		}

		if b := binding; b != nil {
			embeddingModelID = b.config.EmbeddingModelID
			llmModelID = b.config.ChatModelID
		}
		if embeddingModelID == "" || (needsChat && llmModelID == "") {
			return nil, fmt.Errorf("no default models found for evaluation")
		}

		kb, err := e.knowledgeBaseService.CreateKnowledgeBase(ctx, &types.KnowledgeBase{
			Type:                     types.KnowledgeBaseTypeEvaluation,
			IsTemporary:              true,
			Name:                     "evaluation",
			Description:              "evaluation",
			EmbeddingModelID:         embeddingModelID,
			SummaryModelID:           llmModelID,
			IndexingStrategy:         evaluationIndexingStrategy(ctx),
			AutoTagConfig:            evaluationAutoTagConfig(ctx),
			QuestionGenerationConfig: evaluationQuestionConfig(ctx),
		})
		if err != nil {
			logger.Errorf(ctx, "Failed to create knowledge base: %v", err)
			return nil, err
		}
		if kb == nil || kb.ID == "" {
			return nil, errors.New("evaluation knowledge base creation returned no ID")
		}
		temporaryKBID = kb.ID
		ctx = types.WithEvaluationCorpusAccess(ctx, tenantID, kb.ID)
		if b := evaluationBinding(ctx); b != nil {
			if err := e.runStore.Update(ctx, b.row.TenantID, b.row.ID, b.row.Owner, map[string]any{
				"kb_id": kb.ID, "stage": "setup",
			}); err != nil {
				return nil, err
			}
			b.row.KBID = kb.ID
		}
		knowledgeBaseID = temporaryKBID
		logger.Infof(ctx, "Created new knowledge base with ID: %s", knowledgeBaseID)
	} else {
		logger.Infof(ctx, "Using existing knowledge base ID: %s", knowledgeBaseID)
		// Create evaluation-specific knowledge base based on existing one
		kb, err := e.knowledgeBaseService.GetKnowledgeBaseByID(ctx, knowledgeBaseID)
		if err != nil {
			logger.Errorf(ctx, "Failed to get knowledge base: %v", err)
			return nil, err
		}
		if kb == nil {
			return nil, errors.New("evaluation source knowledge base was not found")
		}
		if b := evaluationBinding(ctx); b != nil && kb.EmbeddingModelID != b.config.EmbeddingModelID {
			return nil, runs.ErrConflict
		}

		template := &types.KnowledgeBase{
			Type:                     types.KnowledgeBaseTypeEvaluation,
			IsTemporary:              true,
			Name:                     "evaluation",
			Description:              "evaluation",
			EmbeddingModelID:         kb.EmbeddingModelID,
			SummaryModelID:           kb.SummaryModelID,
			IndexingStrategy:         evaluationIndexingStrategy(ctx),
			AutoTagConfig:            evaluationAutoTagConfig(ctx),
			QuestionGenerationConfig: evaluationQuestionConfig(ctx),
		}
		if evaluationBinding(ctx) != nil {
			template.ChunkingConfig = kb.ChunkingConfig
			template.VectorStoreID = kb.VectorStoreID
		}
		kb, err = e.knowledgeBaseService.CreateKnowledgeBase(ctx, template)
		if err != nil {
			logger.Errorf(ctx, "Failed to create knowledge base: %v", err)
			return nil, err
		}
		if kb == nil || kb.ID == "" {
			return nil, errors.New("evaluation knowledge base creation returned no ID")
		}
		temporaryKBID = kb.ID
		ctx = types.WithEvaluationCorpusAccess(ctx, tenantID, kb.ID)
		if b := evaluationBinding(ctx); b != nil {
			if err := e.runStore.Update(ctx, b.row.TenantID, b.row.ID, b.row.Owner, map[string]any{
				"kb_id": kb.ID, "stage": "setup",
			}); err != nil {
				return nil, err
			}
			b.row.KBID = kb.ID
		}
		knowledgeBaseID = temporaryKBID
		logger.Infof(ctx, "Created new knowledge base with ID: %s based on existing one", knowledgeBaseID)
	}

	// Set default values for optional parameters
	if datasetID == "" {
		datasetID = "default"
		logger.Info(ctx, "Using default dataset")
	}

	if rerankModelID == "" {
		// 获取默认的重排模型
		models, err := e.modelService.ListModels(ctx)
		if err == nil {
			for _, model := range models {
				if model == nil {
					continue
				}
				if model.Type == types.ModelTypeRerank {
					rerankModelID = model.ID
					break
				}
			}
		}
		if rerankModelID == "" {
			logger.Warnf(ctx, "No rerank model found, skipping rerank")
		} else {
			logger.Infof(ctx, "Using default rerank model: %s", rerankModelID)
		}
	}

	if chatModelID == "" && needsChat {
		// 获取默认的LLM模型
		models, err := e.modelService.ListModels(ctx)
		if err == nil {
			for _, model := range models {
				if model == nil {
					continue
				}
				if model.Type == types.ModelTypeKnowledgeQA {
					chatModelID = model.ID
					break
				}
			}
		}
		if chatModelID == "" {
			return nil, fmt.Errorf("no default chat model found")
		}
		logger.Infof(ctx, "Using default chat model: %s", chatModelID)
	}

	// Create evaluation task with unique ID
	logger.Info(ctx, "Creating evaluation task")
	taskID := utils.GenerateTaskID("evaluation", tenantID, datasetID)
	if b := evaluationBinding(ctx); b != nil {
		taskID = b.row.ID
	}
	logger.Infof(ctx, "Generated task ID: %s", taskID)

	// Prepare evaluation detail with all parameters
	detail := &types.EvaluationDetail{
		Task: &types.EvaluationTask{
			ID:        taskID,
			TenantID:  tenantID,
			DatasetID: datasetID,
			Status:    types.EvaluationStatuePending,
			StartTime: time.Now(),
		},
		Params: &types.ChatManage{
			PipelineRequest: types.PipelineRequest{
				VectorThreshold:  e.config.Conversation.VectorThreshold,
				KeywordThreshold: e.config.Conversation.KeywordThreshold,
				EmbeddingTopK:    e.config.Conversation.EmbeddingTopK,
				MaxRounds:        e.config.Conversation.MaxRounds,
				RerankModelID:    rerankModelID,
				RerankTopK:       e.config.Conversation.RerankTopK,
				RerankThreshold:  e.config.Conversation.RerankThreshold,
				ChatModelID:      chatModelID,
				SummaryConfig: types.SummaryConfig{
					MaxTokens:           e.config.Conversation.Summary.MaxTokens,
					RepeatPenalty:       e.config.Conversation.Summary.RepeatPenalty,
					TopK:                e.config.Conversation.Summary.TopK,
					TopP:                e.config.Conversation.Summary.TopP,
					Prompt:              e.config.Conversation.Summary.Prompt,
					ContextTemplate:     e.config.Conversation.Summary.ContextTemplate,
					FrequencyPenalty:    e.config.Conversation.Summary.FrequencyPenalty,
					PresencePenalty:     e.config.Conversation.Summary.PresencePenalty,
					NoMatchPrefix:       e.config.Conversation.Summary.NoMatchPrefix,
					Temperature:         e.config.Conversation.Summary.Temperature,
					Seed:                e.config.Conversation.Summary.Seed,
					MaxCompletionTokens: e.config.Conversation.Summary.MaxCompletionTokens,
				},
				FallbackResponse:    e.config.Conversation.FallbackResponse,
				RewritePromptSystem: e.config.Conversation.RewritePromptSystem,
				RewritePromptUser:   e.config.Conversation.RewritePromptUser,
			},
		},
	}

	// Store evaluation task in memory storage
	if b := evaluationBinding(ctx); b != nil {
		detail.Params.EmbeddingTopK = b.config.TopK
		detail.Params.RerankTopK = b.config.TopK
		detail.Params.SummaryConfig.MaxTokens = b.config.MaxOutputTokens
		detail.Params.SummaryConfig.MaxCompletionTokens = b.config.MaxOutputTokens
	}
	logger.Info(ctx, "Registering evaluation task")
	e.evaluationMemoryStorage.register(detail)
	if err := e.updateEvaluation(ctx, taskID, func(*types.EvaluationDetail) {}); err != nil {
		return nil, err
	}
	backgroundStarted = true
	return e.launchEvaluation(ctx, detail, knowledgeBaseID)
}

func (e *EvaluationService) launchEvaluation(
	ctx context.Context,
	detail *types.EvaluationDetail,
	knowledgeBaseID string,
) (*types.EvaluationDetail, error) {
	taskID := detail.Task.ID

	// Start evaluation in background goroutine
	logger.Info(ctx, "Starting evaluation in background")
	go func() {
		// Create new context with logger for background task
		newCtx := logger.CloneContext(ctx)
		b := evaluationBinding(ctx)
		if b != nil {
			newCtx = ctx // Keep the worker's cancellation and lease-loss signal.
			newCtx = context.WithValue(newCtx, evaluationRunKey{}, b)
			defer b.stop()
		}
		logger.Infof(newCtx, "Background evaluation started for task ID: %s", taskID)

		// Update task status to running
		if err := e.updateEvaluation(newCtx, taskID, func(stored *types.EvaluationDetail) {
			stored.Task.Status = types.EvaluationStatueRunning
		}); err != nil {
			logger.Errorf(newCtx, "Cannot mark evaluation running: %v", err)
			if b != nil {
				e.finishEvaluationRun(newCtx, b, false)
			}
			return
		}
		logger.Info(newCtx, "Evaluation task status set to running")

		// Execute actual evaluation
		if err := e.EvalDataset(newCtx, detail, knowledgeBaseID); err != nil {
			failureCtx := context.WithoutCancel(newCtx)
			if statusErr := e.updateEvaluation(failureCtx, taskID, func(stored *types.EvaluationDetail) {
				stored.Task.Status = types.EvaluationStatueFailed
				stored.Task.ErrMsg = err.Error()
				if b != nil {
					stored.Task.ErrMsg = "execution failed; retained invocation diagnostics available"
				}
			}); statusErr != nil {
				logger.Errorf(newCtx, "Cannot persist evaluation failure: %v", statusErr)
			}
			logger.Errorf(newCtx, "Evaluation task failed: %v, task ID: %s", err, taskID)
			if b != nil {
				e.finishEvaluationRun(newCtx, b, false)
			}
			return
		}

		// Mark task as completed successfully
		logger.Infof(newCtx, "Evaluation task completed successfully, task ID: %s", taskID)
		statusErr := e.updateEvaluation(newCtx, taskID, func(stored *types.EvaluationDetail) {
			stored.Task.Status = types.EvaluationStatueSuccess
		})
		if err := statusErr; err != nil {
			logger.Errorf(newCtx, "Cannot mark evaluation complete: %v", err)
		}
		if b != nil {
			e.finishEvaluationRun(newCtx, b, statusErr == nil)
		}
	}()

	logger.Infof(ctx, "Evaluation task created successfully, task ID: %s", taskID)
	return e.evaluationMemoryStorage.get(taskID)
}

// EvalDataset performs the actual evaluation of a dataset
// Processes each QA pair in parallel and records metrics
func (e *EvaluationService) EvalDataset(
	ctx context.Context,
	detail *types.EvaluationDetail,
	knowledgeBaseID string,
) error {
	// Evaluations run outside Asynq's background middleware. Preserve its model
	// governance contract for both corpus indexing and QA across concurrent runs.
	ctx = types.WithBackgroundTask(ctx)
	if evaluationBinding(ctx) != nil {
		// Durable center runs must not bypass shared capacity during a Redis
		// outage. Existing receipts retain failed/unknown work without replay.
		ctx = limiter.WithRequiredAdmission(ctx)
	}
	logger.Info(ctx, "Start evaluating dataset")
	logger.Infof(ctx, "Task ID: %s, Dataset ID: %s", detail.Task.ID, detail.Task.DatasetID)

	// This KB was created for this evaluation. Register cleanup before loading
	// the dataset or indexing so failed setup cannot leak isolated resources.
	var knowledge *types.Knowledge
	defer func() {
		if evaluationBinding(ctx) != nil {
			return
		}
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if knowledge != nil {
			logger.Infof(ctx, "Cleaning up resources - deleting knowledge: %s", knowledge.ID)
			if err := deleteReferencedKnowledge(cleanupCtx,
				e.knowledgeService,
				knowledgeBaseID,
				[]string{knowledge.ID}); err != nil {
				logger.Errorf(
					ctx,
					"Failed to delete knowledge: %v, knowledge ID: %s",
					err,
					knowledge.ID,
				)
			}
		}

		logger.Infof(ctx, "Cleaning up resources - deleting knowledge base: %s", knowledgeBaseID)
		if err := e.knowledgeBaseService.DeleteKnowledgeBase(cleanupCtx, knowledgeBaseID); err != nil {
			logger.Errorf(
				ctx,
				"Failed to delete knowledge base: %v, knowledge base ID: %s",
				err, knowledgeBaseID,
			)
		}
	}()

	// Retrieve dataset from storage
	mode := ""
	requireComplete := false
	if b := evaluationBinding(ctx); b != nil {
		mode = b.config.Mode
		requireComplete = evaluationHasNegative(b.questions)
	}
	dataset, err := e.evaluationDatasetPairs(ctx, detail.Task.DatasetID, mode)
	if err != nil {
		logger.Errorf(ctx, "Failed to get dataset: %v", err)
		return err
	}
	logger.Infof(ctx, "Dataset retrieved successfully with %d QA pairs", len(dataset))
	if len(dataset) == 0 {
		return errors.New("evaluation dataset is empty")
	}

	// Update total QA pairs count in task details
	if err := e.updateEvaluation(ctx, detail.Task.ID, func(params *types.EvaluationDetail) {
		params.Task.Total = len(dataset)
		logger.Infof(ctx, "Updated task total to %d QA pairs", params.Task.Total)
	}); err != nil {
		return err
	}

	// Extract and organize passages from dataset
	material, err := evaluationCorpusMaterial(ctx, e.dataset, detail.Task.DatasetID, dataset, requireComplete)
	if err != nil {
		return err
	}
	passages := material.text
	logger.Infof(ctx, "Creating knowledge from %d passages", len(passages))

	// Create knowledge base from passages (sync: wait for indexing to complete before querying)
	indexStep, cached, indexErr := e.beginEvaluationStep(
		ctx,
		-1,
		map[string]any{"corpus_sha256": evaluationCorpusIdentity(passages)},
	)
	if indexErr != nil {
		return indexErr
	}
	if cached {
		var receipt struct {
			KnowledgeID string                          `json:"knowledge_id"`
			Manifest    *types.EvaluationCorpusManifest `json:"origin_manifest,omitempty"`
		}
		if json.Unmarshal([]byte(indexStep.OutcomeJSON), &receipt) != nil ||
			receipt.KnowledgeID == "" {
			return runs.ErrUnknown
		}
		if receipt.Manifest != nil {
			if err := validateEvaluationManifest(ctx, receipt.Manifest, knowledgeBaseID,
				receipt.KnowledgeID, detail.Task.DatasetID, material.origins); err != nil {
				return err
			}
			if b := evaluationBinding(ctx); b != nil {
				b.originManifest = receipt.Manifest
			}
		}
		knowledge, err = e.knowledgeService.GetKnowledgeByID(ctx, receipt.KnowledgeID)
		if err == nil &&
			(knowledge == nil || knowledge.KnowledgeBaseID != knowledgeBaseID ||
				knowledge.ParseStatus != types.ParseStatusCompleted) {
			err = errors.New("retained evaluation corpus is unavailable; automatic reindex refused")
		}
	} else {
		var manifest *types.EvaluationCorpusManifest
		if typed, ok := e.knowledgeService.(interfaces.EvaluationKnowledgeCorpusCreator); ok &&
			len(material.origins) > 0 && evaluationBinding(ctx) != nil {
			knowledge, manifest, err = typed.CreateEvaluationCorpus(
				ctx, knowledgeBaseID, detail.Task.DatasetID, material.origins)
		} else {
			knowledge, err = e.knowledgeService.CreateKnowledgeFromPassageSync(ctx, knowledgeBaseID, passages, "")
		}
		if err == nil && knowledge == nil {
			err = errors.New("synchronous passage creation returned no knowledge")
		}
		id := ""
		if knowledge != nil {
			id = knowledge.ID
		}
		if err == nil && manifest != nil {
			err = validateEvaluationManifest(ctx, manifest, knowledgeBaseID, id,
				detail.Task.DatasetID, material.origins)
		}
		outcome := map[string]any{"knowledge_id": id}
		if manifest != nil {
			outcome["origin_manifest"] = manifest
		}
		err = e.completeEvaluationStep(ctx, indexStep, outcome, err)
		if err == nil {
			if b := evaluationBinding(ctx); b != nil {
				b.originManifest = manifest
			}
		}
	}
	if err != nil {
		logger.Errorf(ctx, "Failed to create knowledge from passages: %v", err)
		return err
	}
	if knowledge == nil {
		return errors.New("synchronous passage creation returned no knowledge")
	}
	logger.Infof(ctx, "Knowledge created and indexed successfully, ID: %s", knowledge.ID)
	if b := evaluationBinding(ctx); b != nil {
		if err := e.runStore.Update(ctx, b.row.TenantID, b.row.ID, b.row.Owner, map[string]any{
			"knowledge_id": knowledge.ID, "stage": "questions",
		}); err != nil {
			return err
		}
	}

	// Initialize parallel evaluation metrics
	var finished int
	var mu sync.Mutex
	g, evaluationCtx := errgroup.WithContext(ctx)
	metricHook := NewHookMetric(len(dataset))

	g.SetLimit(evaluationWorkerLimit)
	logger.Infof(ctx, "Starting evaluation with %d parallel workers", evaluationWorkerLimit)

	// Process each QA pair in parallel
	for i, qaPair := range dataset {
		qaPair := qaPair
		i := i
		g.Go(func() error {
			if err := evaluationCtx.Err(); err != nil {
				return err
			}
			logger.Infof(ctx, "Processing QA pair %d, question: %s", i, qaPair.Question)

			// Prepare chat management parameters for this QA pair
			chatManage := detail.Params.Clone()
			chatManage.Query = qaPair.Question
			chatManage.RewriteQuery = qaPair.Question
			// Set knowledge base ID and search targets for this evaluation
			chatManage.KnowledgeBaseIDs = []string{knowledgeBaseID}
			chatManage.SearchTargets = types.SearchTargets{
				&types.SearchTarget{
					Type:            types.SearchTargetTypeKnowledgeBase,
					KnowledgeBaseID: knowledgeBaseID,
				},
			}

			// Execute knowledge QA pipeline
			logger.Infof(ctx, "Running knowledge QA for question: %s", qaPair.Question)
			if err := e.executeEvaluationQuestion(evaluationCtx, i, qaPair, chatManage); err != nil {
				logger.Errorf(ctx, "Failed to process question %d: %v", i, err)
				return err
			}

			// Record evaluation metrics
			logger.Infof(ctx, "Recording metrics for QA pair %d", i)
			metricHook.recordInit(i)
			metricHook.recordQaPair(i, qaPair)
			metricSearch := chatManage.SearchResult
			metricResponse := chatManage.ChatResponse
			if binding := evaluationBinding(evaluationCtx); binding != nil {
				metricSearch = evaluationMetricSearch(binding.config.Mode, chatManage)
				if binding.config.Mode != "rag" {
					metricResponse = nil
				}
			}
			metricHook.recordSearchResult(i, metricSearch)
			metricHook.recordRerankResult(i, chatManage.RerankResult)
			metricHook.recordChatResponse(i, metricResponse)
			negative, err := evaluationNegativeResult(evaluationBinding(evaluationCtx), i, chatManage)
			if err != nil {
				return err
			}
			metricHook.recordRetrievalExpectation(i, negative)
			metricHook.recordFinish(i)

			// Update progress metrics
			mu.Lock()
			finished += 1
			metricResult := metricHook.MetricResult()
			updateErr := e.updateEvaluation(
				evaluationCtx,
				detail.Task.ID,
				func(params *types.EvaluationDetail) {
					params.Metric = metricResult
					params.Task.Finished = finished
					logger.Infof(
						ctx,
						"Updated task progress: %d/%d completed",
						finished,
						params.Task.Total,
					)
				},
			)
			mu.Unlock()
			return updateErr
		})
	}

	// Wait for all parallel evaluations to complete
	logger.Info(ctx, "Waiting for all evaluation tasks to complete")
	if err := g.Wait(); err != nil {
		logger.Errorf(ctx, "Evaluation error: %v", err)
		return err
	}

	// Final update of evaluation metrics
	if err := e.updateEvaluation(ctx, detail.Task.ID, func(params *types.EvaluationDetail) {
		params.Metric = metricHook.MetricResult()
		params.Task.Finished = finished
	}); err != nil {
		return err
	}

	logger.Infof(ctx, "Dataset evaluation completed successfully, task ID: %s", detail.Task.ID)
	return nil
}
