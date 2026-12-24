package service

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

type questionTaskModels struct {
	*reparseModelCatalog
	model chat.Chat
}

func (m questionTaskModels) GetChatModel(context.Context, string) (chat.Chat, error) {
	return m.model, nil
}

func questionGenerationTask(t *testing.T, payload types.QuestionGenerationPayload) *asynq.Task {
	t.Helper()
	data, err := json.Marshal(payload)
	require.NoError(t, err)
	return asynq.NewTask(types.TypeQuestionGeneration, data)
}

// Exercise the worker through its wire format. Existing deliveries may name
// one chunk or omit chunk IDs entirely, even after the switch to batches.
func TestProcessQuestionGenerationPayloads(t *testing.T) {
	first, second := uuid.NewString(), uuid.NewString()
	for _, tc := range []struct {
		name       string
		id         string
		ids        []string
		count      int
		disabled   bool
		superseded bool
		want       map[string]int
	}{
		{name: "whole document defaults to three", want: map[string]int{first: 3, second: 3}},
		{name: "single chunk", id: second, count: 1, want: map[string]int{second: 1}},
		{name: "batch", ids: []string{first, second}, count: 2, want: map[string]int{first: 2, second: 2}},
		{
			name: "batch takes precedence and caps at ten", ids: []string{first}, id: second, count: 11,
			want: map[string]int{first: 10},
		},
		{name: "disabled after enqueue", disabled: true},
		{name: "batch disabled after enqueue", ids: []string{first}, disabled: true},
		{name: "superseded batch", ids: []string{first}, superseded: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newReparseE2EHarness(t)
			doc := &types.Knowledge{
				ID: uuid.NewString(), TenantID: h.tenant.ID, KnowledgeBaseID: h.kb.ID, Title: "知识库使用指南",
				ParseStatus: types.ParseStatusFinalizing, PendingSubtasksCount: 1,
				Metadata: types.JSON(legacyUploadMetadata),
			}
			require.NoError(t, h.db.Create(doc).Error)
			for i, id := range []string{first, second} {
				require.NoError(t, h.db.Create(&types.Chunk{
					ID: id, TenantID: doc.TenantID, KnowledgeID: doc.ID, KnowledgeBaseID: h.kb.ID,
					ChunkType: types.ChunkTypeText, Content: "文档正文", ChunkIndex: i, StartAt: i * 4, ContentRevision: 2,
				}).Error)
			}
			model := &budgetCaptureChatModel{}
			for i := 1; i <= 11; i++ {
				model.response += fmt.Sprintf("如何使用功能 %d？\n", i)
			}
			h.svc.modelService = questionTaskModels{h.models, model}
			h.svc.config = newQuestionBudgetService().config
			require.NoError(t, h.db.Model(h.kb).UpdateColumn("summary_model_id", model.GetModelID()).Error)
			qg := &types.QuestionGenerationConfig{Enabled: !tc.disabled, QuestionCount: tc.count}
			require.NoError(t, h.db.Model(h.kb).UpdateColumn("question_generation_config", qg).Error)
			ctx := context.Background()
			payload := types.QuestionGenerationPayload{
				TenantID: doc.TenantID, KnowledgeBaseID: h.kb.ID, KnowledgeID: doc.ID,
				ChunkID: tc.id, ChunkIDs: tc.ids, QuestionCount: 7, // stale enqueue-time value
			}
			if tc.superseded {
				_, attempt, err := h.svc.spanTracker.OpenAttempt(ctx, doc.ID, "")
				require.NoError(t, err)
				payload.Attempt = attempt
				_, _, err = h.svc.spanTracker.OpenAttempt(ctx, doc.ID, "")
				require.NoError(t, err)
			}
			require.NoError(t, h.svc.ProcessQuestionGeneration(ctx, questionGenerationTask(t, payload)))
			require.Len(t, model.options, len(tc.want))

			saved, err := h.svc.repo.GetKnowledgeByID(ctx, doc.TenantID, doc.ID)
			require.NoError(t, err)
			if tc.superseded {
				require.Equal(t, types.ParseStatusFinalizing, saved.ParseStatus)
				require.Equal(t, 1, saved.PendingSubtasksCount)
			} else {
				require.Equal(t, types.ParseStatusCompleted, saved.ParseStatus)
				require.Zero(t, saved.PendingSubtasksCount)
			}
			for _, id := range []string{first, second} {
				chunk, err := h.svc.chunkRepo.GetChunkByID(ctx, doc.TenantID, id)
				require.NoError(t, err)
				meta, err := chunk.DocumentMetadata()
				require.NoError(t, err)
				var sources []string
				require.NoError(t, h.db.Table("lite_embeddings").Where("chunk_id = ?", id).
					Pluck("source_id", &sources).Error)
				if tc.want[id] == 0 {
					require.Nil(t, meta)
					require.Empty(t, sources)
					continue
				}
				require.NotNil(t, meta)
				require.Len(t, meta.GeneratedQuestions, tc.want[id])
				require.Equal(t, 2, meta.GeneratedQuestionsRevision)
				require.Len(t, sources, tc.want[id])
				for _, q := range meta.GeneratedQuestions {
					require.NotNil(t, q.ContentRevision)
					require.Equal(t, 2, *q.ContentRevision)
					source := types.GeneratedQuestionSourceID(id, q.ID)
					require.LessOrEqual(t, len(source), 64)
					require.Contains(t, sources, source)
				}
			}
		})
	}
}
