package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestDocumentProgressFailurePreviewProtectsOriginalArchive(t *testing.T) {
	db := progressTestDB(t)
	seedProgressDocument(t, db, "private-failure", true)
	secret := "Bearer SECRET_TOKEN private source paragraph"
	row := &types.TaskDeadLetter{
		TenantID: 1, TaskType: types.TypeWikiIngest,
		Scope: types.TaskScopeKnowledgeBase, ScopeID: "kb", RelatedID: "private-failure",
		Payload: []byte(`{"private":"source"}`), LastError: "deadline exceeded " + secret, FailedAt: time.Now(),
	}
	require.NoError(t, db.Create(row).Error)
	result, err := NewDocumentProgressService(db, nil).Detail(context.Background(), "private-failure")
	require.NoError(t, err)
	require.Len(t, result.Failures, 1)
	require.Equal(t, "timeout", result.Failures[0].ErrorCode)
	raw, err := json.Marshal(result)
	require.NoError(t, err)
	require.NotContains(t, string(raw), secret)
	require.NotContains(t, string(raw), "SECRET_TOKEN")
	var stored types.TaskDeadLetter
	require.NoError(t, db.First(&stored, row.ID).Error)
	require.Equal(t, row.LastError, stored.LastError)
	require.JSONEq(t, string(row.Payload), string(stored.Payload))
}
