package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync/atomic"
	"testing"

	chatpipeline "github.com/Tencent/WeKnora/internal/application/service/chat_pipeline"
	"github.com/Tencent/WeKnora/internal/evaluation/runs"
	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/testutil/syncdb"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type evaluationRerankProbeSession struct {
	interfaces.SessionService
	calls          atomic.Int32
	diagnostic     *types.RerankDiagnostics
	nativeFallback bool
	zeroResult     bool
	emptyRecall    bool
}

type evaluationUnavailableRerank struct{ interfaces.ModelService }

func (evaluationUnavailableRerank) GetRerankModel(context.Context, string) (rerank.Reranker, error) {
	return nil, errors.New("private-provider-key-do-not-persist")
}

func (s *evaluationRerankProbeSession) KnowledgeQAByEvent(
	ctx context.Context, cm *types.ChatManage, _ []types.EventType,
) error {
	s.calls.Add(1)
	cm.SearchResult = []*types.SearchResult{{ID: "evidence", Content: "retained evidence", ChunkIndex: 0}}
	if s.emptyRecall {
		cm.SearchResult = nil
	}
	if s.nativeFallback {
		plugin := chatpipeline.NewPluginRerank(chatpipeline.NewEventManager(), evaluationUnavailableRerank{}, nil)
		if err := plugin.OnEvent(
			ctx, types.CHUNK_RERANK, cm, func() *chatpipeline.PluginError { return nil },
		); err != nil {
			if err.Err != nil {
				return err.Err
			}
			return errors.New("native rerank stage failed")
		}
		return nil
	}
	if s.diagnostic != nil {
		snapshot := *s.diagnostic
		cm.RerankDiagnostics = &snapshot
		if snapshot.Applied && !s.zeroResult {
			cm.RerankResult = cm.SearchResult
		}
	}
	if s.zeroResult {
		cm.ChatResponse = &types.ChatResponse{Content: "fixture answer"}
	}
	return nil
}

func evaluationRerankFixture(t *testing.T, dialect string, session *evaluationRerankProbeSession) (
	context.Context, *EvaluationService, *runs.Run,
) {
	t.Helper()
	db := syncdb.Open(t, dialect)
	directory := "sqlite"
	if dialect == "postgres" {
		directory = "versioned"
	}
	raw, err := os.ReadFile("../../../migrations/" + directory + "/003057_evaluation_runs.up.sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(raw)).Error)
	ctx := types.WithExecutionTenant(t.Context(), 1)
	store := runs.New(db)
	row, err := store.Create(ctx, 1, "rerank-outcome", map[string]string{"mode": "rerank"}, 1, 2)
	require.NoError(t, err)
	row, err = store.Claim(ctx, 1, row.ID)
	require.NoError(t, err)
	ctx = context.WithValue(ctx, evaluationRunKey{}, &evaluationRunBinding{
		row: row, config: interfaces.EvaluationRunConfig{Mode: "rerank", TopK: 5, RerankModelID: "frozen"},
	})
	return ctx, &EvaluationService{runStore: store, sessionService: session}, row
}

func evaluationRerankChat() *types.ChatManage {
	return &types.ChatManage{PipelineRequest: types.PipelineRequest{
		KnowledgeBaseIDs: []string{"isolated"}, RerankModelID: "frozen",
	}}
}

func TestEvaluationCenterRerankFallbackCannotBeRecordedAsSuccess(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			for _, outcome := range []types.RerankOutcome{
				types.RerankOutcomeModelError, types.RerankOutcomeModelUnavailable, types.RerankOutcomeNoModel,
				types.RerankOutcomeDisabled, "missing",
			} {
				t.Run(string(outcome), func(t *testing.T) {
					session := &evaluationRerankProbeSession{diagnostic: &types.RerankDiagnostics{
						ModelID: "frozen", Outcome: outcome, CandidateCount: 1, ResultCount: 1,
						Error: "private-provider-key-do-not-persist",
					}}
					if outcome == "missing" {
						session.diagnostic = nil
					}
					ctx, svc, row := evaluationRerankFixture(t, dialect, session)
					qa := &types.QAPair{Question: "fixture question"}
					require.Error(t, svc.executeEvaluationQuestion(ctx, 0, qa, evaluationRerankChat()),
						"explicit rerank evaluation must reject retrieval-order fallback")
					items, err := svc.runStore.Items(ctx, 1, row.ID)
					require.NoError(t, err)
					require.Len(t, items, 1)
					require.Equal(t, "unknown", items[0].State, "retain conservative invocation settlement")
					require.Contains(t, items[0].OutcomeJSON, "retained evidence")
					require.Contains(t, items[0].OutcomeJSON, "failure_reason")
					require.NotContains(t, items[0].OutcomeJSON, "private-provider-key")
					require.ErrorIs(
						t,
						svc.executeEvaluationQuestion(ctx, 0, qa, evaluationRerankChat()),
						runs.ErrUnknown,
					)
					require.EqualValues(t, 1, session.calls.Load(), "no replay after an uncertain pipeline")
				})
			}
		})
	}
}

func TestEvaluationCenterRerankDiagnosticsSurviveRuntimeRecreation(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			session := &evaluationRerankProbeSession{diagnostic: &types.RerankDiagnostics{
				ModelID: "frozen", Outcome: types.RerankOutcomeThresholdDegraded, Applied: true,
				Threshold: .5, EffectiveThreshold: .35, CandidateCount: 1, ResultCount: 1,
			}}
			ctx, svc, _ := evaluationRerankFixture(t, dialect, session)
			qa := &types.QAPair{Question: "fixture question"}
			require.NoError(t, svc.executeEvaluationQuestion(ctx, 0, qa, evaluationRerankChat()))
			fresh := &EvaluationService{runStore: svc.runStore, sessionService: session}
			cm := evaluationRerankChat()
			require.NoError(t, fresh.executeEvaluationQuestion(ctx, 0, qa, cm))
			require.NotNil(t, cm.RerankDiagnostics, "retained receipts must preserve the actual ranking outcome")
			require.Equal(t, types.RerankOutcomeThresholdDegraded, cm.RerankDiagnostics.Outcome)
			require.Equal(t, .35, cm.RerankDiagnostics.EffectiveThreshold)
			require.EqualValues(t, 1, session.calls.Load())
		})
	}
}

func TestEvaluationCenterRerankLegacyReceiptIsRetainedWithoutReplay(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			session := &evaluationRerankProbeSession{}
			ctx, svc, row := evaluationRerankFixture(t, dialect, session)
			qa := &types.QAPair{Question: "fixture question"}
			raw, err := json.Marshal(qa)
			require.NoError(t, err)
			item, _, err := svc.runStore.Begin(ctx, 1, row.ID, row.Owner, 0, string(raw))
			require.NoError(t, err)
			legacy := `{"search":[{"content":"retained legacy evidence"}]}`
			require.NoError(t, svc.runStore.Complete(ctx, item, legacy, nil))
			require.Error(t, svc.executeEvaluationQuestion(ctx, 0, qa, evaluationRerankChat()),
				"a retained result without diagnostics cannot prove the configured rerank ran")
			require.Zero(t, session.calls.Load(), "do not repair historical evidence by charging again")
			items, err := svc.runStore.Items(ctx, 1, row.ID)
			require.NoError(t, err)
			require.Equal(t, legacy, items[0].OutcomeJSON)
			require.Equal(t, "completed", items[0].State, "never rewrite a historical receipt")
		})
	}
}

func TestEvaluationCenterNativeRerankFallbackRemainsInteractiveOnly(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			session := &evaluationRerankProbeSession{nativeFallback: true}
			ctx, svc, row := evaluationRerankFixture(t, dialect, session)
			cm := evaluationRerankChat()
			require.Error(t, svc.executeEvaluationQuestion(ctx, 0, &types.QAPair{Question: "fixture question"}, cm),
				"native fallback cannot be scored as rerank execution")
			require.NotEmpty(t, cm.SearchResult, "the native interactive fallback still retains retrieval results")
			require.NotNil(t, cm.RerankDiagnostics)
			require.Equal(t, types.RerankOutcomeModelUnavailable, cm.RerankDiagnostics.Outcome)
			items, err := svc.runStore.Items(ctx, 1, row.ID)
			require.NoError(t, err)
			require.Contains(t, items[0].OutcomeJSON, "rerank_model_unavailable")
			require.NotContains(t, items[0].OutcomeJSON, "private-provider-key")
		})
	}
}

func TestEvaluationCenterRerankEmptyFinalRankingDoesNotScoreInitialRecall(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			session := &evaluationRerankProbeSession{
				zeroResult: true,
				diagnostic: &types.RerankDiagnostics{
					ModelID: "frozen", Applied: true,
					Outcome: types.RerankOutcomeAllBelowThreshold, CandidateCount: 1,
				},
			}
			ctx, svc, row := evaluationRerankFixture(t, dialect, session)
			svc.knowledgeService = &evaluationCenterKnowledge{}
			svc.dataset = evaluationDatasetStub{pairs: []*types.QAPair{{
				Question: "fixture question", Answer: "fixture answer",
				PIDs: []int{0}, Passages: []string{"retained evidence"},
			}}}
			svc.evaluationMemoryStorage = newEvaluationMemoryStorage()
			detail := &types.EvaluationDetail{Task: &types.EvaluationTask{
				ID: row.ID, TenantID: 1,
				DatasetID: "fixture",
			}, Params: evaluationRerankChat()}
			svc.evaluationMemoryStorage.register(detail)
			require.NoError(t, svc.EvalDataset(ctx, detail, "isolated"))
			snapshot, err := svc.evaluationMemoryStorage.get(row.ID)
			require.NoError(t, err)
			require.NotNil(t, snapshot.Metric)
			require.Zero(t, snapshot.Metric.RetrievalMetrics.Precision,
				"final ranking metrics must not reuse initial recall")
			require.Zero(t, snapshot.Metric.RetrievalMetrics.Recall,
				"a model-rejected ranking must not inherit perfect recall from the search stage")
			require.Zero(t, snapshot.Metric.GenerationMetrics.BLEU1,
				"retrieval-only mode must not score a fixed fallback as a model answer")
		})
	}
}

func TestEvaluationCenterRerankRetrievalOnlyDoesNotInheritModelFallback(t *testing.T) {
	session := &evaluationRerankProbeSession{diagnostic: &types.RerankDiagnostics{
		ModelID: "frozen", Outcome: types.RerankOutcomeOK, Applied: true, CandidateCount: 1, ResultCount: 1,
	}}
	ctx, svc, _ := evaluationRerankFixture(t, "sqlite", session)
	cm := evaluationRerankChat()
	cm.FallbackStrategy = types.FallbackStrategyModel
	require.NoError(t, svc.executeEvaluationQuestion(ctx, 0, &types.QAPair{Question: "fixture question"}, cm))
	require.Equal(t, types.FallbackStrategyFixed, cm.FallbackStrategy,
		"retrieval-only run must not inherit model fallback")
}

func TestEvaluationCenterRerankEmptyRecallRemainsObservableAndReusable(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			session := &evaluationRerankProbeSession{emptyRecall: true}
			ctx, svc, row := evaluationRerankFixture(t, dialect, session)
			qa := &types.QAPair{Question: "fixture question"}
			require.NoError(t, svc.executeEvaluationQuestion(ctx, 0, qa, evaluationRerankChat()))
			items, err := svc.runStore.Items(ctx, 1, row.ID)
			require.NoError(t, err)
			require.Contains(t, items[0].OutcomeJSON, `"rerank_skipped_no_candidates":true`,
				"empty recall must be explicitly observed, not inferred as a model run")
			cm := evaluationRerankChat()
			require.NoError(t, svc.executeEvaluationQuestion(ctx, 0, qa, cm))
			require.Empty(t, cm.SearchResult)
			require.Nil(t, cm.RerankDiagnostics, "no model execution diagnostic was invented")
			require.EqualValues(t, 1, session.calls.Load())
		})
	}
}
