package repository

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestQuestionModelUsageRetainsDisabledBindingAndTenantScope(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) { testQuestionModelUsage(t, setupModelUsageTestDB(t)) })
	t.Run("postgres", func(t *testing.T) {
		db := progressPostgresDB(t)
		require.NoError(t, db.AutoMigrate(&types.KnowledgeBase{}))
		testQuestionModelUsage(t, db)
	})
}

func testQuestionModelUsage(t *testing.T, db *gorm.DB) {
	t.Helper()
	repo := NewKnowledgeBaseRepository(db)
	kb := makeKB(nil)
	kb.QuestionGenerationConfig = &types.QuestionGenerationConfig{Enabled: false, ModelID: "questions"}
	require.NoError(t, db.Create(kb).Error)
	foreign := makeKB(nil)
	foreign.TenantID = 2
	foreign.QuestionGenerationConfig = &types.QuestionGenerationConfig{Enabled: true, ModelID: "questions"}
	require.NoError(t, db.Create(foreign).Error)
	ctx := context.Background()
	count, err := repo.CountByModelID(ctx, 1, "questions")
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
	rows, err := repo.ListModelUsages(ctx, 1, "questions")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, kb.ID, rows[0].ID)
	require.Equal(t, []types.ModelUsageBinding{types.ModelUsageBindingQuestionModel}, rows[0].Bindings)
	require.NoError(t, db.Delete(kb).Error)
	count, err = repo.CountByModelID(ctx, 1, "questions")
	require.NoError(t, err)
	require.Zero(t, count, "foreign and soft-deleted bindings do not leak into this workspace")
}
