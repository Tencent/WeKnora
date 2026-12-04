package service

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"

	chatpipeline "github.com/Tencent/WeKnora/internal/application/service/chat_pipeline"
	"github.com/Tencent/WeKnora/internal/evaluation/runs"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type evaluationDegradedSearch struct {
	interfaces.KnowledgeBaseService
	embeddings atomic.Int32
	searches   atomic.Int32
}

func (*evaluationDegradedSearch) GetKnowledgeBasesByIDsOnly(
	context.Context, []string,
) ([]*types.KnowledgeBase, error) {
	return []*types.KnowledgeBase{{
		ID: "isolated", IndexingStrategy: types.DefaultIndexingStrategy(),
	}}, nil
}

func (*evaluationDegradedSearch) ResolveEmbeddingModelKeys(
	context.Context, []*types.KnowledgeBase,
) map[string]string {
	return map[string]string{"isolated": "frozen-embedding"}
}

func (s *evaluationDegradedSearch) GetQueryEmbedding(context.Context, string, string) ([]float32, error) {
	s.embeddings.Add(1)
	return nil, errors.New("private-provider-key-do-not-persist")
}

func (s *evaluationDegradedSearch) HybridSearch(
	context.Context, string, types.SearchParams,
) ([]*types.SearchResult, error) {
	s.searches.Add(1)
	return []*types.SearchResult{{ID: "keyword", Content: "keyword fallback", ChunkIndex: 0}}, nil
}

type evaluationNativeSearchSession struct {
	interfaces.SessionService
	source *evaluationDegradedSearch
}

func (s *evaluationNativeSearchSession) KnowledgeQAByEvent(
	ctx context.Context, cm *types.ChatManage, _ []types.EventType,
) error {
	plugin := chatpipeline.NewPluginSearch(
		chatpipeline.NewEventManager(), s.source, nil, nil, nil, nil, nil, nil, nil, nil,
	)
	err := plugin.OnEvent(ctx, types.CHUNK_SEARCH, cm, func() *chatpipeline.PluginError { return nil })
	if err != nil {
		return err.Err
	}
	return nil
}

func TestEvaluationCenterRequiredSearchRejectsNativeKeywordDegradation(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			ctx, svc, row := evaluationRerankFixture(t, dialect, &evaluationRerankProbeSession{})
			evaluationBinding(ctx).config.Mode = "hybrid"
			source := &evaluationDegradedSearch{}
			svc.sessionService = &evaluationNativeSearchSession{source: source}
			cm := evaluationRerankChat()
			cm.SearchTargets = types.SearchTargets{{
				Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "isolated",
			}}
			cm.RewriteQuery = "specification"
			qa := &types.QAPair{Question: "specification"}
			require.Error(t, svc.executeEvaluationQuestion(ctx, 0, qa, cm),
				"hybrid evaluation must reject native keyword degradation")
			items, err := svc.runStore.Items(ctx, 1, row.ID)
			require.NoError(t, err)
			require.Len(t, items, 1)
			require.Equal(t, "unknown", items[0].State)
			require.NotContains(t, items[0].OutcomeJSON, "private-provider-key")
			require.Empty(t, cm.SearchResult)
			require.EqualValues(t, 1, source.embeddings.Load())
			require.Zero(t, source.searches.Load())
			require.ErrorIs(t, svc.executeEvaluationQuestion(ctx, 0, qa, cm), runs.ErrUnknown)
			require.EqualValues(t, 1, source.embeddings.Load(), "unknown results must not call the provider again")
		})
	}
}

func TestEvaluationCenterRequiredSearchKeepsBM25AndReusesReceipt(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			ctx, svc, row := evaluationRerankFixture(t, dialect, &evaluationRerankProbeSession{})
			evaluationBinding(ctx).config.Mode = "bm25"
			source := &evaluationDegradedSearch{}
			svc.sessionService = &evaluationNativeSearchSession{source: source}
			qa := &types.QAPair{Question: "specification"}
			cm := evaluationRerankChat()
			cm.SearchTargets = types.SearchTargets{{
				Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "isolated",
			}}
			require.NoError(t, svc.executeEvaluationQuestion(ctx, 0, qa, cm))
			require.Len(t, cm.SearchResult, 1)
			require.Zero(t, source.embeddings.Load())
			require.EqualValues(t, 1, source.searches.Load())
			items, err := svc.runStore.Items(ctx, 1, row.ID)
			require.NoError(t, err)
			require.Equal(t, "completed", items[0].State)
			fresh := evaluationRerankChat()
			require.NoError(t, svc.executeEvaluationQuestion(ctx, 0, qa, fresh))
			require.Len(t, fresh.SearchResult, 1)
			require.EqualValues(t, 1, source.searches.Load(), "verified receipts must be reused")
		})
	}
}

func TestEvaluationCenterRequiredSearchRetainsUnverifiedHistoryWithoutReplay(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			session := &evaluationRerankProbeSession{}
			ctx, svc, row := evaluationRerankFixture(t, dialect, session)
			evaluationBinding(ctx).config.Mode = "hybrid"
			qa := &types.QAPair{Question: "specification"}
			raw, err := json.Marshal(qa)
			require.NoError(t, err)
			item, _, err := svc.runStore.Begin(ctx, 1, row.ID, row.Owner, 0, string(raw))
			require.NoError(t, err)
			legacy := `{"search":[{"content":"retained historical evidence"}]}`
			require.NoError(t, svc.runStore.Complete(ctx, item, legacy, nil))
			require.Error(t, svc.executeEvaluationQuestion(ctx, 0, qa, evaluationRerankChat()),
				"unverified search history must not be silently scored or replayed")
			require.Zero(t, session.calls.Load())
			items, err := svc.runStore.Items(ctx, 1, row.ID)
			require.NoError(t, err)
			require.Equal(t, legacy, items[0].OutcomeJSON)
			require.Equal(t, "completed", items[0].State)
		})
	}
}
