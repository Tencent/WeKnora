package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/testutil/syncdb"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type reparseSyntheticSQLFailure struct{ state string }

func (e reparseSyntheticSQLFailure) Error() string    { return "SYNTHETIC_SECRET must never persist" }
func (e reparseSyntheticSQLFailure) SQLState() string { return e.state }

func TestSourceDocumentReparseFailureFacts(t *testing.T) {
	ctx := context.Background()
	require.True(t, ctx == WithSourceDocumentReparseFailure(ctx, nil, false))
	for _, state := range []string{"23505", "password=synthetic-secret", "ab123"} {
		captured := WithSourceDocumentReparseFailure(ctx,
			fmt.Errorf("synthetic wrapper: %w", reparseSyntheticSQLFailure{state: state}), false)
		facts := captured.Value(sourceReparseFailureKey{}).(sourceReparseFailureFacts)
		payload, err := json.Marshal(facts)
		require.NoError(t, err)
		require.NotContains(t, string(payload), "SYNTHETIC_SECRET")
		require.NotContains(t, string(payload), "password")
		require.Len(t, facts.Fingerprint, 64)
		if state == "23505" {
			require.Equal(t, state, facts.SQLState)
		} else {
			require.Empty(t, facts.SQLState)
		}
	}
	large := WithSourceDocumentReparseFailure(ctx, errors.New(strings.Repeat("x", 1<<20)), true)
	facts := large.Value(sourceReparseFailureKey{}).(sourceReparseFailureFacts)
	require.True(t, facts.FingerprintTruncated)
	require.True(t, facts.BudgetBusy)
	timed := WithSourceDocumentReparseFailure(ctx, fmt.Errorf("synthetic: %w", context.DeadlineExceeded), false)
	require.True(t, timed.Value(sourceReparseFailureKey{}).(sourceReparseFailureFacts).Timeout)
	canceled := WithSourceDocumentReparseFailure(ctx, context.Canceled, false)
	require.True(t, canceled.Value(sourceReparseFailureKey{}).(sourceReparseFailureFacts).Canceled)
}

func TestSourceDocumentReparseFailureCodePersistence(t *testing.T) {
	db := syncdb.Open(t, "sqlite")
	require.NoError(t, db.AutoMigrate(&types.TaskPendingOp{}))
	oldPayload := json.RawMessage(`{"attempts":4,"error_code":"retry_exhausted"}`)
	old := &types.TaskPendingOp{
		TenantID: 1, TaskType: sourceDocumentReparseTask,
		Scope: sourceDocumentReparseScope, ScopeID: "source", DedupKey: "old-document",
		Op: "failed", Payload: oldPayload,
	}
	require.NoError(t, db.Create(old).Error)
	ctx := WithSourceDocumentReparseFailure(context.Background(),
		fmt.Errorf("SYNTHETIC_SECRET: %w", context.DeadlineExceeded), false)
	for i, tc := range []struct{ input, want string }{
		{"DOCREADER_TIMEOUT", "DOCREADER_TIMEOUT"},
		{"DOCREADER_UNAVAILABLE", "DOCREADER_UNAVAILABLE"},
		{"DOCREADER_PARSE_FAILED", "DOCREADER_PARSE_FAILED"},
		{"embedding_stage_timeout", "embedding_stage_timeout"},
		{"embedding_stage_failed", "embedding_stage_failed"},
		{"SYNTHETIC_SECRET", "unclassified_processing_error"},
		{"password=synthetic-secret", "unclassified_processing_error"},
		{"DOCREADER_TIMEOUT leaked", "unclassified_processing_error"},
	} {
		request := &types.FeishuDocumentReparse{
			ID:           fmt.Sprintf("request-%d", i),
			DataSourceID: "source", TenantID: 1, KnowledgeID: "new-document", Attempts: 3,
		}
		require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
			return recordSourceDocumentReparseFailure(ctx, tx,
				&types.DataSource{ID: "source", TenantID: 1}, request, tc.input, false)
		}))
		var recorded types.TaskPendingOp
		require.NoError(t, db.Where("scope=? AND scope_id=?",
			sourceReparseFailureScope, request.ID).First(&recorded).Error)
		var payload map[string]any
		require.NoError(t, json.Unmarshal(recorded.Payload, &payload))
		require.Equal(t, tc.want, payload["failure_code"])
		require.NotContains(t, string(recorded.Payload), "SYNTHETIC_SECRET")
		require.NotContains(t, string(recorded.Payload), "password=")
		require.Equal(t, 3, request.Attempts)
	}
	var retained types.TaskPendingOp
	require.NoError(t, db.First(&retained, old.ID).Error)
	require.Equal(t, "failed", retained.Op)
	require.JSONEq(t, string(oldPayload), string(retained.Payload))
}
