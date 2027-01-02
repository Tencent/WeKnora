package repository

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestSaveDownloadedFilePersistsPathAndSizeWithinParseAttempt(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			db := publicationDB(t, backend)
			require.NoError(t, db.AutoMigrate(&types.TaskPendingOp{}, &types.Chunk{}))
			ctx := context.Background()
			repo := NewKnowledgeRepository(db)
			id := uuid.NewString()
			doc := &types.Knowledge{
				ID: id, TenantID: 1, KnowledgeBaseID: uuid.NewString(),
				Type: "file_url", Source: "https://example.com/doc.html",
				ParseStatus: types.ParseStatusProcessing,
			}
			require.NoError(t, repo.CreateKnowledge(ctx, doc))
			seedFinalizerSpan(t, db, id, 1)
			store := repo.(KnowledgeIndexStore)

			const firstPath = "local://1/exports/doc_1.html"
			saved, err := store.SaveDownloadedFile(ctx, doc, 1, firstPath, 37)
			require.NoError(t, err)
			require.True(t, saved)
			current, err := repo.GetKnowledgeByID(ctx, 1, id)
			require.NoError(t, err)
			require.Equal(t, firstPath, current.FilePath)
			require.EqualValues(t, 37, current.FileSize)

			for _, tc := range []struct {
				name     string
				snapshot *types.Knowledge
				attempt  int
			}{
				{name: "stale attempt", snapshot: current, attempt: 0},
				{name: "stale source snapshot", snapshot: doc, attempt: 1},
			} {
				t.Run(tc.name, func(t *testing.T) {
					saved, err := store.SaveDownloadedFile(
						ctx, tc.snapshot, tc.attempt, "local://1/exports/other.html", 99)
					require.NoError(t, err)
					require.False(t, saved)
				})
			}

			unchanged, err := repo.GetKnowledgeByID(ctx, 1, id)
			require.NoError(t, err)
			require.Equal(t, firstPath, unchanged.FilePath)
			require.EqualValues(t, 37, unchanged.FileSize)

			// Later parse progress writes still match the now-persisted path.
			unchanged.ParseStatus = types.ParseStatusFailed
			saved, err = store.SaveParseProgress(ctx, unchanged, 1)
			require.NoError(t, err)
			require.True(t, saved)
			reloaded, err := repo.GetKnowledgeByID(ctx, 1, id)
			require.NoError(t, err)
			require.Equal(t, types.ParseStatusFailed, reloaded.ParseStatus)
			require.Equal(t, firstPath, reloaded.FilePath)
			require.EqualValues(t, 37, reloaded.FileSize)
		})
	}
}
