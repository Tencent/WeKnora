package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	chatpipeline "github.com/Tencent/WeKnora/internal/application/service/chat_pipeline"
	evaldata "github.com/Tencent/WeKnora/internal/evaluation/dataset"
	"github.com/Tencent/WeKnora/internal/evaluation/runs"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type (
	evaluationRunKey     struct{}
	evaluationRunBinding struct {
		row            *runs.Run
		config         interfaces.EvaluationRunConfig
		stop           context.CancelFunc
		resume         *types.EvaluationDetail
		questions      []evaldata.Question
		originManifest *types.EvaluationCorpusManifest
	}
)

func evaluationBinding(ctx context.Context) *evaluationRunBinding {
	b, _ := ctx.Value(evaluationRunKey{}).(*evaluationRunBinding)
	return b
}

type evaluationSnapshot struct {
	Task   *types.EvaluationTask `json:"task"`
	Params types.PipelineRequest `json:"params"`
	Metric *types.MetricResult   `json:"metric,omitempty"`
}

func decodeEvaluationSnapshot(raw string) *types.EvaluationDetail {
	var v evaluationSnapshot
	if json.Unmarshal([]byte(raw), &v) != nil || v.Task == nil {
		return nil
	}
	return &types.EvaluationDetail{
		Task:   v.Task,
		Params: &types.ChatManage{PipelineRequest: v.Params},
		Metric: v.Metric,
	}
}

func evaluationRunView(row *runs.Run) *interfaces.EvaluationRunView {
	v := &interfaces.EvaluationRunView{
		Run:    *row,
		Detail: decodeEvaluationSnapshot(row.SnapshotJSON),
	}
	_ = json.Unmarshal([]byte(row.ConfigJSON), &v.Config)
	return v
}

func normalizeEvaluationRunConfig(c *interfaces.EvaluationRunConfig) error {
	switch c.Mode {
	case "bm25", "vector", "hybrid", "rerank", "rag":
	default:
		return errors.New("unsupported evaluation mode")
	}
	// This is a server-owned execution contract, not a caller override.
	c.RerankDiagnosticsRequired = c.Mode == "rerank"
	c.SearchErrorsRequired = true
	if c.MaxQuestions == 0 {
		c.MaxQuestions = 20
	}
	if c.MaxOutputTokens == 0 {
		c.MaxOutputTokens = 256
	}
	if c.TopK == 0 {
		c.TopK = 5
	}
	if c.TopK < 1 || c.TopK > 20 {
		return errors.New("top_k must be between 1 and 20")
	}
	if c.MaxQuestions < 1 || c.MaxQuestions > 300 || c.MaxOutputTokens < 32 ||
		c.MaxOutputTokens > 1024 {
		return errors.New("evaluation question/output budget outside supported range")
	}
	if !strings.HasPrefix(c.DatasetID, "jsonl:") {
		return errors.New("center requires an immutable JSONL dataset version")
	}
	if c.EngineRevision == "" || c.EngineRevision == "unknown" {
		return errors.New("evaluation requires a reported engine revision")
	}
	if len(c.EngineRevision) > 128 {
		return errors.New("invalid engine revision")
	}
	return nil
}

// StartEvaluationRun admits an immutable, bounded run through the existing evaluator.
func (e *EvaluationService) StartEvaluationRun(
	ctx context.Context,
	request interfaces.EvaluationRunRequest,
) (
	*interfaces.EvaluationRunView, error,
) {
	ctx = logger.WithPrivatePayload(ctx)
	c := request.EvaluationRunConfig
	if err := normalizeEvaluationRunConfig(&c); err != nil {
		return nil, err
	}
	tenant, err := evaluationDatasetTenant(ctx)
	if err != nil {
		return nil, err
	}
	questions, err := e.evaluationRunQuestions(ctx, c)
	if err != nil {
		return nil, err
	}
	c.RetrievalExpectationContract = ""
	if evaluationHasNegative(questions) {
		c.RetrievalExpectationContract = evaluationRetrievalExpectationContract
	}
	pairs, err := e.evaluationDatasetPairs(ctx, c.DatasetID, c.Mode)
	if err != nil {
		return nil, err
	}
	if len(pairs) == 0 || len(pairs) > c.MaxQuestions {
		return nil, errors.New("dataset exceeds configured question budget")
	}
	passages, err := evaluationPassageCorpus(ctx, e.dataset, c.DatasetID, pairs, evaluationHasNegative(questions))
	if err != nil {
		return nil, err
	}
	size := 0
	for _, p := range passages {
		size += len(p)
	}
	if len(passages) == 0 || len(passages) > 1000 || size > 1024*1024 {
		return nil, errors.New("dataset exceeds isolated corpus budget (1000 passages / 1 MiB)")
	}
	if err := e.freezeEvaluationModels(ctx, &c); err != nil {
		return nil, err
	}
	row, err := e.runStore.Create(ctx, tenant, request.IdempotencyKey, c, len(pairs), len(pairs)+1)
	if err != nil {
		return nil, err
	}
	if row.State != "queued" {
		return evaluationRunView(row), nil
	}
	return e.launchEvaluationRun(ctx, row, &c)
}

func (e *EvaluationService) launchEvaluationRun(
	ctx context.Context,
	row *runs.Run,
	c *interfaces.EvaluationRunConfig,
) (
	*interfaces.EvaluationRunView, error,
) {
	ctx = logger.WithPrivatePayload(ctx)
	questions, err := e.evaluationRunQuestions(ctx, *c)
	if err != nil {
		return nil, err
	}
	if evaluationHasNegative(questions) &&
		c.RetrievalExpectationContract != evaluationRetrievalExpectationContract {
		return nil, errors.New("retained_retrieval_expectation_contract_unverified")
	}
	claimed, err := e.runStore.Claim(ctx, row.TenantID, row.ID)
	if errors.Is(err, runs.ErrBusy) {
		fresh, getErr := e.runStore.Get(ctx, row.TenantID, row.ID)
		if getErr != nil {
			return nil, getErr
		}
		return evaluationRunView(fresh), nil
	}
	if err != nil {
		return nil, err
	}
	worker, cancel := context.WithCancel(logger.CloneContext(ctx))
	worker = logger.WithPrivatePayload(worker)
	b := &evaluationRunBinding{row: claimed, config: *c, stop: cancel, questions: questions}
	if row.KBID != "" {
		b.resume = decodeEvaluationSnapshot(row.SnapshotJSON)
		if b.resume == nil && claimed.StepsStarted > 0 {
			cancel()
			_ = e.runStore.Finish(
				context.WithoutCancel(ctx),
				row.TenantID,
				row.ID,
				claimed.Owner,
				false,
			)
			return nil, runs.ErrUnknown
		}
	}
	worker = context.WithValue(worker, evaluationRunKey{}, b)
	go e.heartbeatEvaluationRun(worker, b)
	_, err = e.Evaluation(worker, c.DatasetID, c.KnowledgeBaseID, c.ChatModelID, c.RerankModelID)
	if err != nil {
		_ = e.runStore.Finish(
			context.WithoutCancel(worker),
			row.TenantID,
			row.ID,
			claimed.Owner,
			false,
		)
		cancel()
		return nil, err
	}
	fresh, err := e.runStore.Get(ctx, row.TenantID, row.ID)
	if err != nil {
		return nil, err
	}
	return evaluationRunView(fresh), nil
}

func (e *EvaluationService) heartbeatEvaluationRun(ctx context.Context, b *evaluationRunBinding) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			check, cancel := context.WithTimeout(ctx, 3*time.Second)
			control, err := e.runStore.Heartbeat(check, b.row.TenantID, b.row.ID, b.row.Owner)
			cancel()
			if err != nil || control == "cancel" {
				b.stop()
				return
			}
		}
	}
}

func (e *EvaluationService) beginEvaluationStep(
	ctx context.Context,
	index int,
	input any,
) (*runs.Item, bool, error) {
	b := evaluationBinding(ctx)
	if b == nil {
		return nil, false, nil
	}
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, false, err
	}
	for {
		item, cached, err := e.runStore.Begin(
			ctx,
			b.row.TenantID,
			b.row.ID,
			b.row.Owner,
			index,
			string(raw),
		)
		if !errors.Is(err, runs.ErrPaused) {
			return item, cached, err
		}
		timer := time.NewTimer(250 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, false, ctx.Err()
		case <-timer.C:
		}
	}
}

func (e *EvaluationService) completeEvaluationStep(
	ctx context.Context,
	item *runs.Item,
	outcome any,
	callErr error,
) error {
	if item == nil {
		return callErr
	}
	raw, err := json.Marshal(outcome)
	if err != nil {
		return err
	}
	// Retry only this exact receipt write, never the model/pipeline invocation.
	for attempt := 0; attempt < 3; attempt++ {
		write, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		err = e.runStore.Complete(write, item, string(raw), callErr)
		cancel()
		if err == nil {
			return callErr
		}
		if errors.Is(err, runs.ErrConflict) || errors.Is(err, runs.ErrFence) {
			return err
		}
	}
	return err
}

// ListEvaluationRuns lists private evaluation history in the current workspace.
func (e *EvaluationService) ListEvaluationRuns(
	ctx context.Context,
) ([]interfaces.EvaluationRunView, error) {
	rows, _, err := e.ListEvaluationRunsPage(ctx, "")
	return rows, err
}

// ListEvaluationRunsPage returns a bounded page scoped to the current workspace.
func (e *EvaluationService) ListEvaluationRunsPage(
	ctx context.Context, before string,
) ([]interfaces.EvaluationRunView, string, error) {
	tenant, err := evaluationDatasetTenant(ctx)
	if err != nil {
		return nil, "", err
	}
	rows, next, err := e.runStore.ListPage(ctx, tenant, 100, before)
	if err != nil {
		return nil, "", err
	}
	out := make([]interfaces.EvaluationRunView, 0, len(rows))
	for i := range rows {
		out = append(out, *evaluationRunView(&rows[i]))
	}
	return out, next, nil
}

// GetEvaluationRun returns a run snapshot and a bounded page of actual observations.
func (e *EvaluationService) GetEvaluationRun(ctx context.Context, id string, offset int) (
	*interfaces.EvaluationRunView, []interfaces.EvaluationItemView, error,
) {
	ctx = logger.WithPrivatePayload(ctx)
	tenant, err := evaluationDatasetTenant(ctx)
	if err != nil {
		return nil, nil, err
	}
	row, err := e.runStore.Get(ctx, tenant, id)
	if err != nil {
		return nil, nil, err
	}
	items, err := e.runStore.ItemsPage(ctx, tenant, id, offset)
	if err != nil {
		return nil, nil, err
	}
	out := make([]interfaces.EvaluationItemView, 0, len(items))
	for _, item := range items {
		out = append(out, interfaces.EvaluationItemView{
			Item: item, Input: json.RawMessage(item.InputJSON), Outcome: json.RawMessage(item.OutcomeJSON),
		})
	}
	return evaluationRunView(row), out, nil
}

// ControlEvaluationRun applies administrator lifecycle requests without replaying unknown calls.
func (e *EvaluationService) ControlEvaluationRun(ctx context.Context, id, action, revision string) (
	*interfaces.EvaluationRunView, error,
) {
	ctx = logger.WithPrivatePayload(ctx)
	tenant, err := evaluationDatasetTenant(ctx)
	if err != nil {
		return nil, err
	}
	row, err := e.runStore.Get(ctx, tenant, id)
	if err != nil {
		return nil, err
	}
	view := evaluationRunView(row)
	if action == "resume" && view.Config.EngineRevision != revision {
		return nil, errors.New("engine revision changed; retained run cannot be replayed")
	}
	if action == "resume" {
		current := view.Config
		if err := e.freezeEvaluationModelSelection(ctx, &current, view.Config.EmbeddingModelID); err != nil {
			return nil, err
		}
		if current.ModelConfigHash != view.Config.ModelConfigHash {
			return nil, errors.New("model configuration changed; retained run cannot be replayed")
		}
	}
	if err := e.runStore.Control(ctx, tenant, id, action); err != nil {
		return nil, err
	}
	row, err = e.runStore.Get(ctx, tenant, id)
	if err != nil {
		return nil, err
	}
	if action == "resume" && row.State == "queued" {
		return e.launchEvaluationRun(ctx, row, &view.Config)
	}
	return evaluationRunView(row), nil
}

func (e *EvaluationService) updateEvaluation(
	ctx context.Context,
	id string,
	fn func(*types.EvaluationDetail),
) error {
	b := evaluationBinding(ctx)
	if b == nil {
		return e.evaluationMemoryStorage.update(id, fn)
	}
	m := e.evaluationMemoryStorage
	m.mu.Lock()
	defer m.mu.Unlock()
	old, ok := m.store[id]
	if !ok {
		return errors.New("evaluation task not found")
	}
	snapshot := *old
	task := *old.Task
	snapshot.Task = &task
	if old.Metric != nil {
		metric := *old.Metric
		snapshot.Metric = &metric
	}
	fn(&snapshot)
	raw, err := json.Marshal(
		evaluationSnapshot{
			Task:   snapshot.Task,
			Params: snapshot.Params.PipelineRequest,
			Metric: snapshot.Metric,
		},
	)
	if err != nil {
		return err
	}
	write, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := e.runStore.Update(write, b.row.TenantID, id, b.row.Owner, map[string]any{
		"snapshot_json": string(raw), "finished": snapshot.Task.Finished,
	}); err != nil {
		return err
	}
	m.store[id] = &snapshot
	return nil
}

func evaluationCorpusIdentity(passages []string) string {
	raw, _ := json.Marshal(passages)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (e *EvaluationService) freezeEvaluationModels(
	ctx context.Context,
	c *interfaces.EvaluationRunConfig,
) error {
	// New requests cannot supply the server-owned embedding selection.
	return e.freezeEvaluationModelSelection(ctx, c, "")
}

func (e *EvaluationService) freezeEvaluationModelSelection(
	ctx context.Context,
	c *interfaces.EvaluationRunConfig,
	retainedEmbeddingID string,
) error {
	models, err := e.modelService.ListModels(ctx)
	if err != nil {
		return err
	}
	// Only retained, workspace-scoped run configuration supplies this pin.
	// Fresh model metadata and any KB template are still checked below.
	c.EmbeddingModelID = retainedEmbeddingID
	var material []any
	if e.config != nil {
		material = append(material, map[string]any{"conversation": e.config.Conversation})
	}
	if c.KnowledgeBaseID != "" {
		kb, err := e.knowledgeBaseService.GetKnowledgeBaseByID(ctx, c.KnowledgeBaseID)
		if err != nil {
			return err
		}
		tenant, _ := types.TenantIDFromContext(ctx)
		if kb == nil || kb.TenantID != tenant {
			return errors.New("evaluation template must belong to the current workspace")
		}
		c.EmbeddingModelID = kb.EmbeddingModelID
		material = append(
			material,
			map[string]any{"chunking": kb.ChunkingConfig, "vector_store_id": kb.VectorStoreID},
		)
	}
	slots := []struct {
		id        *string
		modelType types.ModelType
	}{
		{&c.EmbeddingModelID, types.ModelTypeEmbedding},
		{&c.ChatModelID, types.ModelTypeKnowledgeQA},
		{&c.RerankModelID, types.ModelTypeRerank},
	}
	for _, slot := range slots {
		if *slot.id == "" {
			if model := types.PickDefaultModel(models, slot.modelType); model != nil {
				*slot.id = model.ID
			}
		}
	}
	if c.EmbeddingModelID == "" {
		return errors.New("enterprise embedding model is unavailable")
	}
	if c.Mode == "rag" && c.ChatModelID == "" {
		return errors.New("RAG evaluation requires an enterprise chat model")
	}
	if c.Mode == "rerank" && c.RerankModelID == "" {
		return errors.New("rerank evaluation requires a rerank model")
	}
	for _, slot := range slots {
		id := *slot.id
		if id == "" {
			continue
		}
		m, err := e.modelService.GetModelByID(ctx, id)
		if err != nil {
			return err
		}
		if m == nil || m.Status != types.ModelStatusActive || !m.SupportsType(slot.modelType) {
			return errors.New("evaluation model is missing, inactive or incompatible with its role")
		}
		material = append(
			material,
			// Runtime adapters select the remote model and local/remote route
			// from Name and Source, even when the row ID is unchanged. Do not
			// compare or resume results across a changed physical selection.
			map[string]any{
				"id": m.ID, "type": m.Type, "name": m.Name,
				"source": m.Source, "parameters": m.Parameters,
			},
		)
	}
	raw, err := json.Marshal(material)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(raw)
	c.ModelConfigHash = hex.EncodeToString(sum[:])
	return nil
}

type evaluationObservation struct {
	OriginContract            string                             `json:"origin_contract,omitempty"`
	SearchOrigins             []types.EvaluationOriginResolution `json:"search_origins,omitempty"`
	RerankOrigins             []types.EvaluationOriginResolution `json:"rerank_origins,omitempty"`
	CitationOrigins           []types.EvaluationOriginResolution `json:"citation_origins,omitempty"`
	RetrievalExpectation      *types.RetrievalExpectationResult  `json:"retrieval_expectation,omitempty"`
	Search                    []*types.SearchResult              `json:"search"`
	Rerank                    []*types.SearchResult              `json:"rerank"`
	CitationBodies            []*types.SearchResult              `json:"citation_bodies"`
	Answer                    string                             `json:"answer"`
	Usage                     types.TokenUsage                   `json:"usage"`
	UsageObserved             bool                               `json:"usage_observed"`
	GenerationExecuted        bool                               `json:"generation_executed"`
	RerankDiagnostics         *types.RerankDiagnostics           `json:"rerank_diagnostics,omitempty"`
	FailureReason             string                             `json:"failure_reason,omitempty"`
	RerankSkippedNoCandidates bool                               `json:"rerank_skipped_no_candidates,omitempty"`
	SearchErrorsRequired      bool                               `json:"search_errors_required,omitempty"`
}

func (e *EvaluationService) executeEvaluationQuestion(
	ctx context.Context,
	index int,
	qa *types.QAPair,
	cm *types.ChatManage,
) error {
	b := evaluationBinding(ctx)
	if b == nil {
		return e.sessionService.KnowledgeQAByEvent(ctx, cm, types.Pipline["rag"])
	}
	// Refuse unsupported retained configurations before a pipeline/model call.
	if _, err := evaluationNegativeResult(b, index, cm); err != nil {
		return err
	}
	var input any = qa
	if index >= 0 && index < len(b.questions) {
		input = map[string]any{"qa": qa, "standard_evidence": b.questions[index]}
	}
	step, cached, err := e.beginEvaluationStep(ctx, index, input)
	if err != nil {
		return err
	}
	var observed evaluationObservation
	if cached {
		if err := json.Unmarshal([]byte(step.OutcomeJSON), &observed); err != nil {
			return err
		}
		cm.SearchResult = observed.Search
		cm.RerankResult = observed.Rerank
		cm.RerankDiagnostics = evaluationRerankDiagnostic(observed.RerankDiagnostics)
		if observed.GenerationExecuted {
			cm.ChatResponse = &types.ChatResponse{Content: observed.Answer, Usage: observed.Usage}
		}
		if failure := evaluationRerankObservedFailure(
			b.config.Mode, b.config.RerankModelID, cm, observed.RerankSkippedNoCandidates,
		); failure != "" {
			return errors.New(failure)
		}
		if !observed.SearchErrorsRequired {
			return errors.New("retained_search_contract_unverified")
		}
		return validateRetainedEvaluationNegative(b, index, cm, observed)
	}
	cm.DisableVectorMatch = b.config.Mode == "bm25"
	cm.DisableKeywordsMatch = b.config.Mode == "vector"
	cm.EmbeddingTopK = b.config.TopK
	cm.RerankTopK = b.config.TopK
	if b.config.Mode != "rag" {
		// Retrieval-only evaluation must not inherit an answer-model fallback.
		cm.FallbackStrategy = types.FallbackStrategyFixed
	}
	events := []types.EventType{types.CHUNK_SEARCH}
	if b.config.Mode == "rerank" {
		cm.RerankModelID = b.config.RerankModelID
		events = append(events, types.CHUNK_RERANK)
	}
	if b.config.Mode == "rag" {
		events = types.Pipline["rag"]
		observed.GenerationExecuted = true
	}
	observed.SearchErrorsRequired = true
	err = e.sessionService.KnowledgeQAByEvent(chatpipeline.WithRequiredSearch(ctx), cm, events)
	observed.Search = cm.SearchResult
	observed.Rerank = cm.RerankResult
	observed.RerankDiagnostics = evaluationRerankDiagnostic(cm.RerankDiagnostics)
	if err != nil {
		observed.FailureReason = "pipeline_execution_failed"
	}
	if err == nil {
		// Search may stop before rerank when recall is honestly empty. Record
		// that observation explicitly; do not invent a model execution result.
		observed.RerankSkippedNoCandidates = evaluationRerankCanSkipEmpty(b.config.Mode, b.config.RerankModelID, cm)
		observed.FailureReason = evaluationRerankObservedFailure(
			b.config.Mode, b.config.RerankModelID, cm, observed.RerankSkippedNoCandidates,
		)
		if observed.FailureReason != "" {
			err = errors.New(observed.FailureReason)
		}
	}
	for _, result := range append(append([]*types.SearchResult{}, cm.SearchResult...), cm.RerankResult...) {
		if result != nil {
			observed.CitationBodies = append(observed.CitationBodies, result.CitationSources...)
		}
	}
	if b.originManifest != nil {
		observed.OriginContract = evaluationOriginContract
		observed.SearchOrigins = evaluationResultOrigins(b.originManifest, observed.Search)
		observed.RerankOrigins = evaluationResultOrigins(b.originManifest, observed.Rerank)
		observed.CitationOrigins = evaluationResultOrigins(b.originManifest, observed.CitationBodies)
		observed.Search = evaluationOriginReceiptResults(observed.Search)
		observed.Rerank = evaluationOriginReceiptResults(observed.Rerank)
		observed.CitationBodies = evaluationOriginReceiptResults(observed.CitationBodies)
	}
	if cm.ChatResponse != nil {
		observed.Answer = cm.ChatResponse.Content
		observed.Usage = cm.ChatResponse.Usage
		observed.UsageObserved = observed.Usage.TotalTokens > 0 ||
			observed.Usage.PromptTokens > 0 ||
			observed.Usage.CompletionTokens > 0
	}
	if err == nil {
		observed.RetrievalExpectation, err = evaluationNegativeResult(b, index, cm)
	}
	return e.completeEvaluationStep(ctx, step, observed, err)
}

func evaluationIndexingStrategy(ctx context.Context) types.IndexingStrategy {
	b := evaluationBinding(ctx)
	if b == nil {
		return types.IndexingStrategy{}
	}
	return types.IndexingStrategy{
		VectorEnabled:  b.config.Mode != "bm25",
		KeywordEnabled: b.config.Mode != "vector",
	}
}

func evaluationAutoTagConfig(ctx context.Context) *types.AutoTagConfig {
	if evaluationBinding(ctx) == nil {
		return nil
	}
	return &types.AutoTagConfig{Enabled: false}
}

func evaluationQuestionConfig(ctx context.Context) *types.QuestionGenerationConfig {
	if evaluationBinding(ctx) == nil {
		return nil
	}
	return &types.QuestionGenerationConfig{Enabled: false}
}

func (e *EvaluationService) finishEvaluationRun(
	ctx context.Context,
	b *evaluationRunBinding,
	success bool,
) {
	write, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := e.runStore.Finish(write, b.row.TenantID, b.row.ID, b.row.Owner, success); err != nil {
		logger.Errorf(ctx, "Evaluation final receipt not confirmed: %v", err)
		return
	}
	if !success {
		return
	}
	row, err := e.runStore.Get(write, b.row.TenantID, b.row.ID)
	if err != nil || row.State != "succeeded" {
		return
	}
	// Clean only after every receipt and the success snapshot are durable.
	cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer stop()
	if row.KnowledgeID != "" {
		ids := []string{row.KnowledgeID}
		if err := deleteReferencedKnowledge(cleanup, e.knowledgeService, row.KBID, ids); err != nil {
			logger.Errorf(ctx, "Evaluation corpus cleanup failed: %v", err)
			return
		}
	}
	if row.KBID != "" {
		if err := e.knowledgeBaseService.DeleteKnowledgeBase(cleanup, row.KBID); err != nil {
			logger.Errorf(ctx, "Evaluation isolated KB cleanup failed: %v", err)
		}
	}
}

func (e *EvaluationService) evaluationRunQuestions(
	ctx context.Context,
	c interfaces.EvaluationRunConfig,
) ([]evaldata.Question, error) {
	library, ok := e.dataset.(interfaces.EvaluationDatasetLibrary)
	if !ok {
		return nil, errors.New("immutable dataset library unavailable")
	}
	parts := strings.Split(c.DatasetID, ":")
	if len(parts) != 3 || parts[0] != "jsonl" {
		return nil, errors.New("invalid immutable dataset reference")
	}
	bundle, err := library.GetDatasetVersion(ctx, parts[1], parts[2])
	if err != nil {
		return nil, err
	}
	if bundle == nil || len(bundle.Questions) == 0 {
		return nil, errors.New("empty dataset version")
	}
	for _, q := range bundle.Questions {
		if err := validateEvaluationQuestionMode(q, c.Mode); err != nil {
			return nil, err
		}
	}
	return bundle.Questions, nil
}
