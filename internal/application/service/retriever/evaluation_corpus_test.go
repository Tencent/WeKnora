package retriever

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type evaluationRemoteProbe struct {
	interfaces.RetrieveEngineService
	calls chan types.RetrieveParams
}

func (*evaluationRemoteProbe) EngineType() types.RetrieverEngineType {
	return types.QdrantRetrieverEngineType
}

func (*evaluationRemoteProbe) Support() []types.RetrieverType {
	return []types.RetrieverType{types.VectorRetrieverType}
}

func (p *evaluationRemoteProbe) Retrieve(
	_ context.Context, params types.RetrieveParams,
) ([]*types.RetrieveResult, error) {
	p.calls <- params
	return nil, nil
}

func TestEvaluationCorpusRemoteDispatchKeepsIsolationAcrossViews(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "scope.db")), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = pool.Close() })
	for _, statement := range []string{
		"CREATE TABLE knowledge_bases(id TEXT,tenant_id INTEGER,type TEXT)",
		"CREATE TABLE evaluation_runs(tenant_id INTEGER,kb_id TEXT)",
		"INSERT INTO knowledge_bases VALUES('public',1,'document'),('private',1,'evaluation')",
	} {
		require.NoError(t, db.Exec(statement).Error)
	}
	db, err = types.EnableEvaluationCorpusGuards(db)
	require.NoError(t, err)
	registry := NewRetrieveEngineRegistry(nil, nil, db).(*RetrieveEngineRegistry)
	remote := &evaluationRemoteProbe{calls: make(chan types.RetrieveParams, 8)}
	require.NoError(t, registry.Register(remote))
	registry.RegisterWithStoreID("bound", remote)
	ordinary, err := NewCompositeRetrieveEngine(registry, []types.RetrieverEngineParams{{
		RetrieverEngineType: types.QdrantRetrieverEngineType, RetrieverType: types.VectorRetrieverType,
	}})
	require.NoError(t, err)
	view, err := ordinary.WithRetrieverTypes(types.VectorRetrieverType)
	require.NoError(t, err)
	ctx := types.WithExecutionTenant(t.Context(), 1)
	bound, err := resolveBoundEngine(ctx, registry, &fakeOwnership{owned: map[string]uint64{"bound": 1}}, 1, "bound")
	require.NoError(t, err)
	for _, engine := range []*CompositeRetrieveEngine{ordinary, view, bound} {
		params := types.RetrieveParams{RetrieverType: types.VectorRetrieverType, KnowledgeBaseIDs: []string{"private"}}
		_, err = engine.Retrieve(ctx, []types.RetrieveParams{params})
		require.ErrorIs(t, err, types.ErrPrivateKnowledgeBase)
		require.Empty(t, remote.calls, "denied corpus must never reach a remote provider")
		params.KnowledgeBaseIDs = []string{"public", "private"}
		_, err = engine.Retrieve(ctx, []types.RetrieveParams{params})
		require.NoError(t, err)
		require.Equal(t, []string{"public"}, (<-remote.calls).KnowledgeBaseIDs)
		params.KnowledgeBaseIDs = []string{"private"}
		internal := types.WithEvaluationCorpusAccess(ctx, 1, "private")
		_, err = engine.Retrieve(internal, []types.RetrieveParams{params})
		require.NoError(t, err)
		require.Equal(t, []string{"private"}, (<-remote.calls).KnowledgeBaseIDs)
	}
}
