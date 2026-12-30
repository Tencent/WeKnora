package router

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type finalizedAttempt struct {
	knowledgeID string
	attempt     int
	status      string
}

// attemptTracker is a SpanTracker stub: only the two methods the dead-letter
// callback uses are implemented; anything else panics via the nil embed.
type attemptTracker struct {
	service.SpanTracker
	latest int

	mu        sync.Mutex
	finalized []finalizedAttempt
}

func (a *attemptTracker) LatestAttempt(context.Context, string) int { return a.latest }

func (a *attemptTracker) FinalizeAttempt(
	_ context.Context, knowledgeID string, attempt int, status string, _ types.JSONMap, _, _ string,
) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.finalized = append(a.finalized, finalizedAttempt{knowledgeID: knowledgeID, attempt: attempt, status: status})
}

func TestDeadLetterCallbackRespectsSupersededAttempt(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "attempt.db")), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&types.Knowledge{}, &types.KnowledgeProcessingSpan{}, &types.TaskPendingOp{}))
	repo := repository.NewKnowledgeRepository(db)

	for _, tc := range []struct {
		id             string
		payloadAttempt int
		latestAttempt  int
		wantFailed     bool
		wantFinalized  []finalizedAttempt
	}{
		{id: "superseded", payloadAttempt: 1, latestAttempt: 2, wantFailed: false},
		{
			id: "latest", payloadAttempt: 2, latestAttempt: 2, wantFailed: true,
			wantFinalized: []finalizedAttempt{{"latest", 2, types.SpanStatusFailed}},
		},
		// Legacy payloads without an attempt cannot be compared, so the row
		// is still failed (and no span is finalized).
		{id: "legacy", payloadAttempt: 0, latestAttempt: 3, wantFailed: true},
		{id: "legacy-over-versioned", payloadAttempt: 0, latestAttempt: 3, wantFailed: false},
		{id: "recoverable", payloadAttempt: 2, latestAttempt: 2, wantFailed: false},
		{id: "individual-image", payloadAttempt: 2, latestAttempt: 2},
		{
			id: "image-handoff", payloadAttempt: 2, latestAttempt: 2, wantFailed: true,
			wantFinalized: []finalizedAttempt{{"image-handoff", 2, types.SpanStatusFailed}},
		},
	} {
		t.Run(tc.id, func(t *testing.T) {
			require.NoError(t, db.Create(&types.Knowledge{
				ID: tc.id, TenantID: 7, KnowledgeBaseID: "kb", ParseStatus: types.ParseStatusProcessing,
			}).Error)
			if tc.id == "legacy-over-versioned" || tc.payloadAttempt > 0 {
				require.NoError(t, db.Create(&types.KnowledgeProcessingSpan{
					KnowledgeID: tc.id, Attempt: tc.latestAttempt, SpanID: "root", Kind: types.SpanKindRoot,
					Metadata: types.JSONMap{"versioned_handoff": true},
				}).Error)
			}
			tracker := &attemptTracker{latest: tc.latestAttempt}
			callback := newDeadLetterKnowledgeFailer(transferFailureKnowledge{repo: repo}, tracker)
			payload, err := json.Marshal(deadLetterKnowledgePayload{
				TenantID: 7, KnowledgeBaseID: "kb", KnowledgeID: tc.id, Attempt: tc.payloadAttempt,
			})
			require.NoError(t, err)

			kind := types.TypeDocumentProcess
			if tc.id == "recoverable" {
				kind = types.TypeKnowledgePostProcess
				require.NoError(t, db.Create(&types.TaskPendingOp{
					TenantID: 7, TaskType: kind, Scope: types.TaskScopeKnowledge, ScopeID: tc.id,
					DedupKey: "2", Op: "publish", Payload: payload,
				}).Error)
			}
			taskErr := errors.New("timeout")
			switch tc.id {
			case "individual-image":
				kind = types.TypeImageMultimodal
			case "image-handoff":
				kind = types.TypeImageMultimodal
				taskErr = errors.Join(taskErr, service.ErrImagePostProcessHandoff)
			}
			callback(context.Background(), asynq.NewTask(kind, payload), taskErr)

			row, err := repo.GetKnowledgeByID(context.Background(), 7, tc.id)
			require.NoError(t, err)
			if tc.wantFailed {
				require.Equal(t, types.ParseStatusFailed, row.ParseStatus)
				require.Contains(t, row.ErrorMessage, "exhausted retries: timeout")
			} else {
				require.Equal(t, types.ParseStatusProcessing, row.ParseStatus)
				require.Empty(t, row.ErrorMessage)
			}
			require.Equal(t, tc.wantFinalized, tracker.finalized)
		})
	}
}
