package repository

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestEvaluationCorpusRepositoryCannotPublishRetainedData(t *testing.T) {
	db := setupKBTestDB(t)
	require.NoError(t, db.Exec("CREATE TABLE evaluation_runs(tenant_id INTEGER,kb_id TEXT)").Error)
	var err error
	db, err = types.EnableEvaluationCorpusGuards(db)
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = pool.Close() })
	repo := NewKnowledgeBaseRepository(db)
	ctx := types.WithExecutionTenant(t.Context(), 1)
	kb := makeKB(nil)
	kb.Type, kb.IsTemporary = types.KnowledgeBaseTypeEvaluation, true
	require.ErrorIs(t, repo.CreateKnowledgeBase(ctx, kb), types.ErrPrivateKnowledgeBase)
	creation := types.WithEvaluationCorpusCreation(ctx, 1)
	require.NoError(t, repo.CreateKnowledgeBase(creation, kb))
	stale := *kb
	stale.Type, stale.IsTemporary = "document", false
	require.ErrorIs(t, repo.UpdateKnowledgeBase(ctx, &stale), types.ErrPrivateKnowledgeBase)
	scoped := types.WithEvaluationCorpusAccess(ctx, 1, kb.ID)
	require.NoError(t, repo.UpdateKnowledgeBase(scoped, &stale))
	require.Equal(t, types.KnowledgeBaseTypeEvaluation, stale.Type)
	require.True(t, stale.IsTemporary)
	var stored struct {
		Type        string
		IsTemporary bool
	}
	require.NoError(t, db.Raw("SELECT type,is_temporary FROM knowledge_bases WHERE id=?", kb.ID).Scan(&stored).Error)
	require.Equal(t, types.KnowledgeBaseTypeEvaluation, stored.Type)
	require.True(t, stored.IsTemporary)
	stale.TenantID = 2
	require.ErrorIs(t, repo.UpdateKnowledgeBase(scoped, &stale), types.ErrPrivateKnowledgeBase)
	stale.TenantID = 1
	stale.ID = "missing"
	require.ErrorIs(t, repo.UpdateKnowledgeBase(scoped, &stale), ErrKnowledgeBaseNotFound)
}
