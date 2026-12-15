package quality

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	chatpipeline "github.com/Tencent/WeKnora/internal/application/service/chat_pipeline"
	"github.com/Tencent/WeKnora/internal/retrieval"
	"github.com/Tencent/WeKnora/internal/retrieval/trace"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type pipelineKB struct {
	interfaces.KnowledgeBaseService
}

func (pipelineKB) GetKnowledgeBasesByIDsOnly(context.Context, []string) ([]*types.KnowledgeBase, error) {
	return []*types.KnowledgeBase{{
		ID: "kb", TenantID: 41, Type: types.KnowledgeBaseTypeDocument, EmbeddingModelID: "e",
		IndexingStrategy: types.DefaultIndexingStrategy(),
	}}, nil
}

func (pipelineKB) ResolveEmbeddingModelKeys(context.Context, []*types.KnowledgeBase) map[string]string {
	return map[string]string{"kb": "e"}
}

func (pipelineKB) GetQueryEmbedding(context.Context, string, string) ([]float32, error) {
	return []float32{1, 0, 0, 0}, nil
}

func (pipelineKB) HybridSearch(context.Context, string, types.SearchParams) ([]*types.SearchResult, error) {
	return []*types.SearchResult{{ID: "clause", KnowledgeBaseID: "kb", KnowledgeID: "doc", Content: "财务特批"}}, nil
}

type pipelineGraph struct {
	interfaces.RetrieveGraphRepository
	failure error
}

func (g pipelineGraph) SearchNode(context.Context, types.NameSpace, []string) (*types.GraphData, error) {
	return nil, g.failure
}

type pipelineAnswer struct {
	answerFixture
	graph pipelineGraph
}

// Keep model output and backend rows deterministic but run the real parallel
// plugins, recorder, worker, persistence, and final report on both arms.
func (f *pipelineAnswer) Answer(ctx context.Context, p Plan, _ string, _ bool) (Answer, error) {
	cm := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			TenantID: 41, Query: p.Query, SearchTargets: p.Targets, EmbeddingTopK: p.Effective.EmbeddingTopK,
		},
		PipelineState: types.PipelineState{RewriteQuery: p.Query},
	}
	cm.Entity = []string{"上海"}
	cm.EntityKBIDs = []string{"kb"}
	plugin := chatpipeline.NewPluginSearchParallel(
		chatpipeline.NewEventManager(), pipelineKB{}, nil, nil, nil, nil, nil, nil, nil, nil, f.graph, nil, nil,
	)
	next := func() *chatpipeline.PluginError { return nil }
	if err := plugin.OnEvent(ctx, types.CHUNK_SEARCH_PARALLEL, cm, next); err != nil {
		return Answer{}, ErrUnavailable
	}
	retrieval.Rows(ctx, "final", cm.SearchResult)
	retrieval.Rows(ctx, "context_prepared", cm.SearchResult)
	trace.Mark(ctx, "model_context_sent", "ok", len(cm.SearchResult), len(cm.SearchResult))
	return Answer{Text: "财务特批"}, nil
}

func TestQuickAnswerEvaluationIncludesParallelSearchOutcome(t *testing.T) {
	for _, tc := range []struct {
		name     string
		failure  error
		degraded int
	}{
		{"healthy search awaiting human review", nil, 0},
		{"graph timed out but text search succeeded", context.DeadlineExceeded, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("WEKNORA_QUALITY_ANSWERS", "41")
			ctx := t.Context()
			s, _, a, first := runFixture(t, "retrieval")
			executeFixture(t, s, a, first)
			progress, err := s.Run(ctx, a, first.ID)
			require.NoError(t, err)
			s.deps.Models = answerModels{}
			s.deps.Runner = &pipelineAnswer{
				answerFixture: answerFixture{generation: "fixed"},
				graph:         pipelineGraph{failure: tc.failure},
			}
			queue := &queueStub{}
			s.deps.Tasks = queue
			next, err := s.StartRun(ctx, a, Write{"pipeline", 0}, RunInput{
				Mode: "quick_answer", Profile: "quick", Suite: progress.Run.SuiteID, Revision: 1, Repeat: 1,
				Baseline:  Arm{Model: "answer"},
				Candidate: &Arm{Model: "answer", Overrides: Overrides{RerankTopK: new(5)}},
			})
			require.NoError(t, err)
			s.dispatch(ctx)
			require.Len(t, queue.tasks, 1)
			require.NoError(t, s.Handle(ctx, queue.tasks[0]))
			s.dispatch(ctx)
			got, err := s.Run(ctx, a, next.ID)
			require.NoError(t, err)
			var out Summary
			require.NoError(t, json.Unmarshal(got.Run.Report, &out))
			require.Equal(t, "inconclusive", got.Run.Verdict)
			require.Equal(t, tc.degraded, out.Degraded)
			require.Equal(t, 2, out.Executed)
			require.Zero(t, out.Judged)
			if tc.failure == nil {
				for _, arm := range []string{"baseline", "candidate"} {
					require.Contains(t, out.Metrics, arm+"@5")
					require.Equal(t, 1, out.Metrics[arm+"@5"].N)
					require.Equal(t, 1.0, out.Metrics[arm+"@5"].Hit)
				}
			} else {
				require.Empty(t, out.Metrics)
			}
		})
	}
}
