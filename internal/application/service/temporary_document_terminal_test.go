package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

func TestTemporaryDocumentTerminalState(t *testing.T) {
	db := stagingTempDocDB(t)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	ctx := t.Context()
	repo := repository.NewTemporaryDocumentRepository(db)
	svc := &temporaryDocumentService{
		repo: repo, fileService: parserResultFiles{}, documentReader: parserResultReader{},
		tenantService: parserResultTenants{},
	}
	create := func(t *testing.T, id string) *asynq.Task {
		t.Helper()
		require.NoError(t, repo.Create(ctx, &types.TemporaryDocument{
			ID: id, TenantID: 7, Status: types.TemporaryDocumentStatusProcessing, FileType: ".pdf",
		}))
		payload := fmt.Sprintf(`{"tenant_id":7,"document_id":%q}`, id)
		return asynq.NewTask(types.TypeTemporaryDocumentProcess, []byte(payload))
	}
	get := func(t *testing.T, id string) *types.TemporaryDocument {
		t.Helper()
		doc, err := repo.GetByID(ctx, 7, id)
		require.NoError(t, err)
		require.NotNil(t, doc)
		return doc
	}

	ready := func(id, content string) error {
		return repo.MarkReady(ctx, 7, id, content,
			types.JSON("[]"), types.JSON("[]"), types.JSON("{}"), 1, 1, time.Now())
	}
	for _, id := range []string{"canceled", "expired"} {
		t.Run(id, func(t *testing.T) {
			task := create(t, id)
			deadline := time.Now().Add(time.Hour)
			if id == "expired" {
				deadline = time.Now().Add(-time.Second)
			}
			attempt, cancel := context.WithDeadline(ctx, deadline)
			cancel()
			require.ErrorIs(t, svc.Process(attempt, task), attempt.Err())
			doc := get(t, id)
			require.Equal(t, types.TemporaryDocumentStatusFailed, doc.Status)
			require.NotEmpty(t, doc.ErrorMessage)
			require.NoError(t, repo.MarkProcessing(ctx, 7, id, time.Now()))
			require.NoError(t, ready(id, "late"))
			require.NoError(t, repo.MarkFailed(ctx, 7, id, "late failure"))
			require.Equal(t, doc, get(t, id))
		})
	}
	t.Run("ready wins", func(t *testing.T) {
		create(t, "done")
		require.NoError(t, ready("done", "first"))
		require.NoError(t, repo.MarkFailed(ctx, 7, "done", "late failure"))
		doc := get(t, "done")
		require.Equal(t, types.TemporaryDocumentStatusReady, doc.Status)
		require.Equal(t, "first", doc.Content)
		require.Empty(t, doc.ErrorMessage)
	})
	t.Run("retry exhaustion", func(t *testing.T) {
		task := create(t, "retry")
		require.NoError(t, repo.MarkFailed(ctx, 8, "retry", "wrong tenant"))
		require.Error(t, svc.Process(types.WithTaskRetryMetadata(ctx, 0, 1), task))
		require.Equal(t, types.TemporaryDocumentStatusProcessing, get(t, "retry").Status)
		require.Error(t, svc.Process(types.WithTaskRetryMetadata(ctx, 1, 1), task))
		require.Equal(t, types.TemporaryDocumentStatusFailed, get(t, "retry").Status)
		require.NoError(t, svc.Process(ctx, task))
	})
}
