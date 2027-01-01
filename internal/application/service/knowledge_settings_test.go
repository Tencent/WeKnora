package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/vlm"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

// Shape written by the pre-delta upload dialog. Use the original stored JSON
// so the test also covers records predating the current writer.
const legacyUploadMetadata = `{"source":"使用手册","process_overrides":{
  "summary_enabled":false,
  "chunking_config":{"chunk_size":512,"parser_engine_rules":[{"file_types":["md"],"engine":"old"}]},
  "parser_engine_rules":[{"file_types":["md"],"engine":"old"}],
  "parser_engine_overrides":{"pdf_force_scanned":"true"},
  "enable_multimodel":true,"vlm_config":{"enabled":true,"model_id":"retired"},
  "image_pipeline":"smartocr","image_vector_enabled":true,
  "asr_config":{"enabled":true,"model_id":"retired"},
  "question_generation_config":{"enabled":true,"question_count":6},
  "graph_enabled":false,"extract_config":{"enabled":false}
}}`

type settingsBatchRepo struct{ *replaceFileRepo }

func (r settingsBatchRepo) GetKnowledgeBatch(context.Context, uint64, []string) ([]*types.Knowledge, error) {
	return []*types.Knowledge{&r.row}, nil
}

func TestReparseInheritsCurrentKBSettings(t *testing.T) {
	for _, mode := range []string{"file", "url", "file_url", "batch"} {
		t.Run(mode, func(t *testing.T) {
			h := newReparseHarness(t, types.ParseStatusFailed)
			h.repo.row.Metadata = types.JSON(legacyUploadMetadata)
			kb := h.svc.kbService.(*reparseFailureKBService).kb
			kb.ChunkingConfig.ChunkSize = 800
			if mode == "batch" {
				h.svc.repo = settingsBatchRepo{h.repo}
				h.svc.tenantRepo = &inlineImageTenantRepo{tenant: &types.Tenant{ID: 7}}
				data, err := json.Marshal(types.KnowledgeListReparsePayload{
					KnowledgeIDs: []string{h.original.ID}, TenantID: 7, KnowledgeBaseID: kb.ID,
				})
				require.NoError(t, err)
				task := asynq.NewTask(types.TypeKnowledgeListReparse, data)
				require.NoError(t, h.svc.ProcessKnowledgeListReparse(h.ctx, task))
			} else {
				if mode == "url" {
					h.svc.documentReader = &spanRetryDocReader{}
				}
				if mode != "file" {
					h.repo.row.Type, h.repo.row.FilePath, h.repo.row.Source = mode, "", "https://example.com/doc.md"
				}
				_, err := h.svc.ReparseKnowledge(h.ctx, h.original.ID, nil)
				require.NoError(t, err)
			}
			require.Len(t, h.tasks.payloads, 1)
			require.False(t, h.tasks.payloads[0].EnableMultimodel)
			if mode == "url" || mode == "file_url" {
				require.True(t, h.tasks.payloads[0].MultimodalFromDocument)
			}
			require.False(t, h.tasks.payloads[0].EnableQuestionGeneration)
			overrides, err := h.repo.row.ProcessOverrides()
			require.NoError(t, err)
			eff := ResolveProcessConfig(kb, overrides)
			require.Equal(t, 800, eff.ChunkingConfig.ChunkSize)
			require.Empty(t, eff.ChunkingConfig.ParserEngineRules)
			require.False(t, eff.ImageVectorEnabled)
			require.False(t, eff.ASRConfig.Enabled)
			require.False(t, eff.SummaryEnabled)
			require.Equal(t, "true", overrides.ParserEngineOverrides["pdf_force_scanned"])
			require.Equal(t, "使用手册", h.repo.row.GetMetadata()["source"])
		})
	}
}

func TestReparsePreservesExplicitSettingsUntilReset(t *testing.T) {
	h := newReparseHarness(t, types.ParseStatusCompleted)
	h.repo.row.Metadata = types.JSON(legacyUploadMetadata)
	overrides := &types.KnowledgeProcessOverrides{
		EnableMultimodel:  processConfigBoolPtr(true),
		VLMConfig:         &types.VLMConfigOverride{Enabled: new(true), ModelID: "chosen"},
		ParserEngineRules: []types.ParserEngineRule{},
	}
	for i, request := range []*types.KnowledgeProcessOverrides{overrides, nil, {}} {
		_, err := h.svc.ReparseKnowledge(h.ctx, h.original.ID, &types.ReparseKnowledgeOptions{ProcessConfig: request})
		require.NoError(t, err)
		require.Equal(t, i < 2, h.tasks.payloads[i].EnableMultimodel)
		require.Equal(t, "使用手册", h.repo.row.GetMetadata()["source"])
	}
	require.NotContains(t, string(h.repo.row.Metadata), "process_overrides")
}

func TestQueuedImageAfterKBDisable(t *testing.T) {
	doc := &types.Knowledge{
		ID: "pending-image", TenantID: 1, KnowledgeBaseID: "kb", Metadata: types.JSON(legacyUploadMetadata),
	}
	kb := &types.KnowledgeBase{ID: "kb", TenantID: 1}
	model := &resolveVLMTestModelService{errors: map[string]error{"retired": &api.HTTPError{StatusCode: 429}}}
	queue := &orphanTaskEnqueuer{}
	worker := &ImageMultimodalService{
		knowledgeRepo: &orphanKnowledgeRepo{knowledge: doc}, kbService: &orphanKBService{kb: kb},
		modelService: model, taskEnqueuer: queue,
	}
	key := useLiteCounter(t, doc.ID)
	liteMultimodalSet(key, 1)
	data, err := json.Marshal(types.ImageMultimodalPayload{KnowledgeID: doc.ID, KnowledgeBaseID: kb.ID, TenantID: 1})
	require.NoError(t, err)
	err = worker.Handle(t.Context(), asynq.NewTask(types.TypeImageMultimodal, data))
	require.NoError(t, err)
	require.Empty(t, model.calls)
	require.Len(t, postProcessPayloads(t, queue.enqueued), 1)
}

func TestImage429DrainsOnlyOnLastAttempt(t *testing.T) {
	doc := &types.Knowledge{ID: "rate-limited", TenantID: 1, KnowledgeBaseID: "kb"}
	kb := &types.KnowledgeBase{ID: "kb", TenantID: 1, VLMConfig: types.VLMConfig{Enabled: true, ModelID: "vision"}}
	worker := newAttrsTestService(&attrsFileService{body: testPNG(t)}, &attrsChunkRepo{})
	worker.knowledgeRepo = &orphanKnowledgeRepo{knowledge: doc}
	worker.kbService = &orphanKBService{kb: kb}
	limited := &api.HTTPError{StatusCode: 429}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	model := &attrsFakeVLM{reply: func(string, int) (string, error) {
		calls++
		if calls == 2 {
			cancel()
		}
		return "", limited
	}}
	worker.modelService = &resolveVLMTestModelService{models: map[string]vlm.VLM{"vision": model}}
	attempts := 0
	worker.taskEnqueuer = generationEnqueueFunc(func(task *asynq.Task) error {
		require.Equal(t, types.TypeKnowledgePostProcess, task.Type())
		attempts++
		if attempts == 1 {
			return errors.New("temporary queue failure")
		}
		return nil
	})
	key := useLiteCounter(t, doc.ID)
	liteMultimodalSet(key, 1)
	data, err := json.Marshal(types.ImageMultimodalPayload{
		KnowledgeID: doc.ID, KnowledgeBaseID: kb.ID, TenantID: 1, ImageURL: "local://test.png",
	})
	require.NoError(t, err)
	task := asynq.NewTask(types.TypeImageMultimodal, data)
	err = worker.Handle(types.WithTaskRetryMetadata(ctx, 2, 3), task)
	require.ErrorIs(t, err, limited)
	require.NotErrorIs(t, err, asynq.SkipRetry)
	require.Zero(t, attempts)
	require.Equal(t, 1, calls, "do not immediately send OCR to a throttled model")
	err = worker.Handle(types.WithTaskRetryMetadata(ctx, 3, 3), task)
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, 2, attempts)
	_, exists := liteCounter(doc.ID)
	require.False(t, exists)
}

func TestExistingKnowledgeBaseUsesUpdatedModelCompatibility(t *testing.T) {
	withSSRFWhitelist(t, "127.0.0.1")
	requests := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		requests <- string(body)
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"正确描述"}}]}`)
	}))
	defer server.Close()
	row := &types.Model{
		ID: "vision", Source: types.ModelSourceRemote, Name: "test-vision",
		Parameters: types.ModelParameters{
			Provider: "openai", BaseURL: server.URL, APIKey: "test", SupportsVision: true,
			Spec: &types.ModelSpecOverride{Compat: map[string]any{"supports_multi_content": false}},
		},
	}
	kb := &types.KnowledgeBase{ID: "kb", VLMConfig: types.VLMConfig{Enabled: true, ModelID: row.ID}}
	doc := &types.Knowledge{ID: "document", KnowledgeBaseID: kb.ID, Metadata: types.JSON(legacyUploadMetadata)}
	worker := &ImageMultimodalService{
		knowledgeRepo: &orphanKnowledgeRepo{knowledge: doc}, kbService: &orphanKBService{kb: kb},
		modelService: &modelService{repo: &stubModelRepoForDelete{model: row}},
	}
	ctx := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(1))
	predict := func() (string, error) {
		model, _, err := worker.resolveVLM(ctx, kb.ID, doc.ID)
		require.NoError(t, err)
		return model.Predict(ctx, [][]byte{testPNG(t)}, "描述")
	}
	_, err := predict()
	require.ErrorContains(t, err, "supports_multi_content")
	require.True(t, isPermanentVLMFailure(err))
	require.Empty(t, requests)
	row.Parameters.Spec = &types.ModelSpecOverride{Compat: map[string]any{"supports_multi_content": true}}
	caption, err := predict()
	require.NoError(t, err)
	require.Equal(t, "正确描述", caption)
	require.Len(t, requests, 1)
	require.Contains(t, <-requests, "data:image/png;base64,")
}

func TestReparseChecksMissingInheritedModelBeforeReplacingIndex(t *testing.T) {
	h := newReparseHarness(t, types.ParseStatusCompleted)
	require.NoError(t, h.repo.row.SetProcessOverrides(&types.KnowledgeProcessOverrides{EnableMultimodel: new(true)}))
	_, err := h.svc.ReparseKnowledge(h.ctx, h.original.ID, nil)
	require.ErrorContains(t, err, "VLM")
	require.Empty(t, h.tasks.payloads)
	require.Equal(t, types.ParseStatusCompleted, h.repo.row.ParseStatus)
}

func TestQueuedImageRejectionDoesNotRetryAsOCR(t *testing.T) {
	for _, pipeline := range []types.ImagePipelineID{types.ImagePipelineDefault, types.ImagePipelineSmartOCR} {
		t.Run(string(pipeline), func(t *testing.T) {
			doc := &types.Knowledge{ID: "image", TenantID: 1, KnowledgeBaseID: "kb"}
			kb := &types.KnowledgeBase{ID: "kb", VLMConfig: types.VLMConfig{Enabled: true, ModelID: "vision"}}
			worker := newAttrsTestService(&attrsFileService{body: testPNG(t)}, &attrsChunkRepo{})
			worker.knowledgeRepo = &orphanKnowledgeRepo{knowledge: doc}
			worker.kbService = &orphanKBService{kb: kb}
			calls := 0
			model := &attrsFakeVLM{reply: func(string, int) (string, error) {
				calls++
				return "", &api.HTTPError{StatusCode: 400, Body: "image input unsupported"}
			}}
			worker.modelService = &resolveVLMTestModelService{models: map[string]vlm.VLM{"vision": model}}
			queue := &orphanTaskEnqueuer{}
			worker.taskEnqueuer = queue
			if pipeline == types.ImagePipelineDefault {
				worker.taskEnqueuer = generationEnqueueFunc(func(*asynq.Task) error {
					return errors.New("broker unavailable")
				})
			}
			key := useLiteCounter(t, doc.ID)
			liteMultimodalSet(key, 1)
			data, err := json.Marshal(types.ImageMultimodalPayload{
				KnowledgeID: doc.ID, KnowledgeBaseID: kb.ID, TenantID: 1,
				ImageURL: "local://test.png", ImagePipelineID: pipeline,
			})
			require.NoError(t, err)
			task := asynq.NewTask(types.TypeImageMultimodal, data)
			err = worker.Handle(t.Context(), task)
			if pipeline == types.ImagePipelineDefault {
				require.ErrorIs(t, err, ErrImagePostProcessHandoff)
				require.NotErrorIs(t, err, asynq.SkipRetry)
				worker.taskEnqueuer = queue
				require.NoError(t, worker.Handle(types.WithTaskRetryMetadata(t.Context(), 1, 3), task))
			} else {
				require.ErrorIs(t, err, asynq.SkipRetry)
			}
			require.Equal(t, 1, calls)
			require.Len(t, postProcessPayloads(t, queue.enqueued), 1)
		})
	}
}

func TestMissingVisionModelAfterEnqueueMarksImageFailed(t *testing.T) {
	doc := &types.Knowledge{ID: "pending-image", TenantID: 1, KnowledgeBaseID: "kb"}
	require.NoError(t, doc.SetProcessOverrides(&types.KnowledgeProcessOverrides{EnableMultimodel: new(true)}))
	tracker, db := setupSpanTrackerTest(t)
	_, attempt, err := tracker.OpenAttempt(t.Context(), doc.ID, "model-removed")
	require.NoError(t, err)
	tracker.BeginStage(t.Context(), doc.ID, attempt, types.StageMultimodal, nil)
	queue := &orphanTaskEnqueuer{}
	worker := &ImageMultimodalService{
		knowledgeRepo: &orphanKnowledgeRepo{knowledge: doc}, spanTracker: tracker, taskEnqueuer: queue,
		kbService: &orphanKBService{kb: &types.KnowledgeBase{ID: "kb", TenantID: 1}},
	}
	liteMultimodalSet(useLiteCounter(t, doc.ID), 1)
	data, err := json.Marshal(types.ImageMultimodalPayload{
		KnowledgeID: doc.ID, KnowledgeBaseID: "kb", TenantID: 1, Attempt: attempt,
	})
	require.NoError(t, err)
	err = worker.Handle(t.Context(), asynq.NewTask(types.TypeImageMultimodal, data))
	require.ErrorIs(t, err, asynq.SkipRetry)
	var span types.KnowledgeProcessingSpan
	require.NoError(t, db.Where("name = ?", "multimodal.image[0]").First(&span).Error)
	require.Equal(t, types.SpanStatusFailed, span.Status)
	require.Equal(t, "VLM_RESOLUTION_FAILED", span.ErrorCode)
	require.Len(t, postProcessPayloads(t, queue.enqueued), 1)
}

func TestQueuedURLKeepsLegacyOptOut(t *testing.T) {
	kb := &types.KnowledgeBase{VLMConfig: types.VLMConfig{Enabled: true, ModelID: "vision"}}
	for _, job := range []types.DocumentProcessPayload{
		{URL: "https://example.com"}, {FileURL: "https://example.com/report.pdf"},
	} {
		doc := &types.Knowledge{}
		enabled := func() bool {
			o, err := doc.QueuedProcessOverrides(&job)
			require.NoError(t, err)
			return ResolveProcessConfig(kb, o).EnableMultimodel
		}
		require.False(t, enabled())
		doc.Metadata = types.JSON(`{"process_overrides":{"summary_enabled":false}}`)
		require.False(t, enabled())
		doc.Metadata = types.JSON(legacyUploadMetadata)
		require.True(t, enabled())
		job.MultimodalFromDocument = true
		doc.Metadata = nil
		require.True(t, enabled())
		require.NoError(t, doc.SetProcessOverrides(&types.KnowledgeProcessOverrides{EnableMultimodel: new(false)}))
		require.False(t, enabled())
	}
}

func TestLegacyVisionSwitchSurvivesModelChange(t *testing.T) {
	kb := &types.KnowledgeBase{
		VLMConfig: types.VLMConfig{ModelName: "old", BaseURL: "https://example.com", APIKey: "oldkey"},
	}
	o := &types.KnowledgeProcessOverrides{VLMConfig: &types.VLMConfigOverride{ModelID: "current"}}
	require.NoError(t, ValidateProcessOverrides(t.Context(), kb, o, []string{"pdf"}))
	eff := ResolveProcessConfig(kb, o)
	require.True(t, eff.VLMConfig.IsEnabled())
	require.Empty(t, eff.VLMConfig.APIKey)
	require.Empty(t, eff.VLMConfig.BaseURL)
}

type settingsWriteRepo struct {
	*embedFailureKnowledgeRepo
	failure error
}

func (r *settingsWriteRepo) UpdateKnowledge(ctx context.Context, k *types.Knowledge) error {
	if k.ParseStatus == types.ParseStatusFailed && r.failure != nil {
		return r.failure
	}
	return r.embedFailureKnowledgeRepo.UpdateKnowledge(ctx, k)
}

func TestProcessDocumentRetriesFailedSettingsWrite(t *testing.T) {
	doc := &types.Knowledge{
		ID: "missing-vision", TenantID: 1, KnowledgeBaseID: "kb",
		ParseStatus: types.ParseStatusPending, FilePath: "input.pdf",
	}
	require.NoError(t, doc.SetProcessOverrides(&types.KnowledgeProcessOverrides{EnableMultimodel: new(true)}))
	tracker, db := setupSpanTrackerTest(t)
	_, attempt, err := tracker.OpenAttempt(t.Context(), doc.ID, "removed")
	require.NoError(t, err)
	repo := &settingsWriteRepo{&embedFailureKnowledgeRepo{knowledge: doc}, errors.New("database unavailable")}
	svc := &knowledgeService{
		repo:          repo,
		spanTracker:   tracker,
		kbService:     &reparseFailureKBService{kb: &types.KnowledgeBase{ID: "kb", TenantID: 1}},
		tenantRepo:    &inlineImageTenantRepo{tenant: &types.Tenant{ID: 1}},
		tenantService: &inlineImageTenantService{},
	}
	payload := types.DocumentProcessPayload{
		TenantID: 1, KnowledgeBaseID: "kb", KnowledgeID: doc.ID,
		Attempt: attempt, FilePath: doc.FilePath, FileType: "pdf",
	}
	task := asynq.NewTask(types.TypeDocumentProcess, mustMarshalDocumentPayload(t, payload))
	require.ErrorIs(t, svc.ProcessDocument(t.Context(), task), repo.failure)
	*doc = repo.updates[len(repo.updates)-1]
	require.Equal(t, types.ParseStatusProcessing, doc.ParseStatus)
	repo.failure = nil
	require.NoError(t, svc.ProcessDocument(t.Context(), task))
	require.Equal(t, types.ParseStatusFailed, doc.ParseStatus)
	var root types.KnowledgeProcessingSpan
	require.NoError(t, db.Where("kind = ?", types.SpanKindRoot).First(&root).Error)
	require.Equal(t, types.SpanStatusFailed, root.Status)
}
