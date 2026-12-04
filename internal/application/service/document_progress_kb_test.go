package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestDocumentProgressKnowledgeBaseDetailFencesHistory(t *testing.T) {
	db := progressTestDB(t)
	seedProgressDocument(t, db, "doc", true)
	addProgressSpan(t, db, "doc", 1, "postprocess.wiki", types.SpanStatusFailed)
	dead := types.TaskDeadLetter{
		TenantID: 1, TaskType: types.TypeWikiIngest, Scope: types.TaskScopeKnowledgeBase,
		ScopeID: "kb", RelatedID: "doc", FailedAt: time.Now(), FailCount: 2,
		Payload:   json.RawMessage(`{"private":"PRIVATE_PAYLOAD"}`),
		LastError: "PRIVATE_SOURCE_BODY forbidden PRIVATE_CREDENTIAL",
	}
	require.NoError(t, db.Create(&dead).Error)
	s := NewDocumentProgressService(db, &progressTestQueue{})
	ctx := context.Background()
	got, err := s.DetailForKnowledgeBase(ctx, "different-kb", "doc")
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	require.Nil(t, got)
	got, err = s.DetailForKnowledgeBase(ctx, "kb", "doc")
	require.NoError(t, err)
	require.Equal(t, "kb", got.Document.KnowledgeBaseID)
	require.Len(t, got.Failures, 1)
	require.Equal(t, "permission_denied", got.Failures[0].ErrorCode)
	raw, err := json.Marshal(got)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "PRIVATE_")
	var original types.TaskDeadLetter
	require.NoError(t, db.First(&original, dead.ID).Error)
	require.Equal(t, dead.LastError, original.LastError)
	require.JSONEq(t, string(dead.Payload), string(original.Payload))
	_, err = s.DetailForKnowledgeBase(ctx, "", "doc")
	require.Error(t, err)
}

func TestDocumentProgressKnowledgeBaseStartRetainsForeignAndOriginalWork(t *testing.T) {
	db := progressTestDB(t)
	seedProgressDocument(t, db, "local", true)
	addProgressSpan(t, db, "local", 1, types.StageDocReader, types.SpanStatusDone)
	local := addProgressPending(t, db, "local", 1)
	require.NoError(t, db.Create(&types.Tenant{ID: 2, Name: "other tenant"}).Error)
	kb := types.KnowledgeBase{ID: "foreign-kb", TenantID: 2, Name: "other knowledge base"}
	kb.IndexingStrategy.WikiEnabled = true
	require.NoError(t, db.Create(&kb).Error)
	require.NoError(t, db.Create(&types.Knowledge{
		ID: "foreign", TenantID: 2, KnowledgeBaseID: kb.ID, Type: "file", ParseStatus: types.ParseStatusCompleted,
	}).Error)
	payload, err := json.Marshal(WikiPendingOp{Op: WikiOpIngest, KnowledgeID: "foreign", Language: "zh-CN"})
	require.NoError(t, err)
	foreign := &types.TaskPendingOp{
		TenantID: 2, TaskType: types.TypeWikiIngest, Scope: types.TaskScopeKnowledgeBase,
		ScopeID: kb.ID, Op: WikiOpIngest, DedupKey: "foreign", Payload: payload, FailCount: 3, EnqueuedAt: time.Now(),
	}
	require.NoError(t, db.Create(foreign).Error)
	queue := &progressTestQueue{}
	s := NewDocumentProgressService(db, queue)
	ctx := context.Background()
	page, err := s.List(ctx, DocumentProgressFilter{KnowledgeBaseID: "kb", Status: "all", Page: 1, PageSize: 25})
	require.NoError(t, err)
	require.Len(t, page.Documents, 1)
	require.Equal(t, "local", page.Documents[0].ID)
	result, err := s.StartWiki(ctx, DocumentWikiStartRequest{KnowledgeBaseID: "kb", KnowledgeID: "foreign", Count: 1})
	require.NoError(t, err)
	require.Zero(t, result.Started)
	require.Empty(t, queue.tasks)
	result, err = s.StartWiki(ctx, DocumentWikiStartRequest{KnowledgeBaseID: "kb", Count: 100})
	require.NoError(t, err)
	require.Equal(t, 1, result.Started)
	require.Len(t, queue.tasks, 1)
	var scheduled WikiIngestPayload
	require.NoError(t, json.Unmarshal(queue.tasks[0].Payload(), &scheduled))
	require.Equal(t, "local", scheduled.KnowledgeID)
	require.Equal(t, "kb", scheduled.KnowledgeBaseID)
	require.EqualValues(t, 1, scheduled.TenantID)
	for _, original := range []*types.TaskPendingOp{local, foreign} {
		var retained types.TaskPendingOp
		require.NoError(t, db.First(&retained, original.ID).Error)
		require.Equal(t, original.FailCount, retained.FailCount)
		require.JSONEq(t, string(original.Payload), string(retained.Payload))
		require.Nil(t, retained.ClaimedAt)
	}
}
