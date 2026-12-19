//go:build sqlite_fts5

package quality

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	repo "github.com/Tencent/WeKnora/internal/application/repository/quality"
	"github.com/Tencent/WeKnora/internal/models/embedding"
)

func TestPrivateArmsLeaveLiveIndexUntouched(t *testing.T) {
	s, db, a, r := runFixture(t, "index")
	before := db.Migrator().HasTable("lite_embeddings")
	out := executeFixture(t, s, a, r)
	require.Equal(t, 1, out.Comparable)
	require.Equal(t, before, db.Migrator().HasTable("lite_embeddings"))
	var n int64
	require.NoError(t, db.Model(&repo.Resource{}).Count(&n).Error)
	require.Zero(t, n)
}

type countedModel struct {
	modelStub
	calls *countedEmbeddings
}

func (m countedModel) GetEmbeddingModel(context.Context, string) (embedding.Embedder, error) {
	return m.calls, nil
}

type countedEmbeddings struct {
	embedStub
	documents, queries int
}

func (m *countedEmbeddings) BatchEmbed(ctx context.Context, texts []string) ([][]float32, error) {
	m.documents++
	return m.embedStub.BatchEmbed(ctx, texts)
}

func (m *countedEmbeddings) Embed(ctx context.Context, text string) ([]float32, error) {
	m.queries++
	return m.embedStub.Embed(ctx, text)
}

func TestIndexReuseWithinOneRunOnly(t *testing.T) {
	s, _, a, first := runFixture(t, "index")
	ctx := t.Context()
	calls := &countedEmbeddings{}
	s.deps.Models = countedModel{calls: calls}
	progress, err := s.Run(ctx, a, first.ID)
	require.NoError(t, err)
	executeFixture(t, s, a, first)
	require.Equal(t, 2, calls.documents)
	require.Empty(t, s.indexes.idle)
	s.deps.Tasks = &queueStub{}
	second, err := s.StartRun(ctx, a, Write{"repeat", 0}, RunInput{
		Suite: progress.Run.SuiteID, Revision: 1, Profile: "search_api", Mode: "index", Repeat: 2,
		Baseline:  Arm{Source: "current", Index: &IndexPlan{Size: 64, Overlap: 5, Embedding: "e"}},
		Candidate: &Arm{Index: &IndexPlan{Size: 85, Overlap: 10, Embedding: "e"}},
	})
	require.NoError(t, err)
	queue := s.deps.Tasks.(*queueStub)
	for i := range 2 {
		s.dispatch(ctx)
		require.Len(t, queue.tasks, i+1)
		require.NoError(t, s.Handle(ctx, queue.tasks[i]))
	}
	s.dispatch(ctx)
	progress, err = s.Run(ctx, a, second.ID)
	require.NoError(t, err)
	require.Equal(t, "succeeded", progress.Run.Status)
	require.Equal(t, 4, calls.documents, "one document build per run and distinct plan")
	require.Equal(t, 6, calls.queries)
	require.Empty(t, s.indexes.idle)
}
