package service

import (
	"context"
	"errors"
	"os"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/evaluation/runs"
	"github.com/Tencent/WeKnora/internal/models/limiter"
	"github.com/Tencent/WeKnora/internal/testutil/syncdb"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type evaluationCenterKnowledge struct {
	interfaces.KnowledgeService
	calls            atomic.Int32
	requireAdmission bool
}

func (s *evaluationCenterKnowledge) CreateKnowledgeFromPassageSync(
	ctx context.Context,
	_ string,
	_ []string,
	_ string,
) (*types.Knowledge, error) {
	if s.requireAdmission {
		if err := checkEvaluationAdmissionPolicy(ctx); err != nil {
			return nil, err
		}
	}
	s.calls.Add(1)
	return &types.Knowledge{
		ID:              "retained",
		KnowledgeBaseID: "isolated",
		ParseStatus:     types.ParseStatusCompleted,
	}, nil
}

func (s *evaluationCenterKnowledge) GetKnowledgeByID(
	context.Context,
	string,
) (*types.Knowledge, error) {
	return &types.Knowledge{
		ID:              "retained",
		KnowledgeBaseID: "isolated",
		ParseStatus:     types.ParseStatusCompleted,
	}, nil
}

type evaluationCenterSession struct {
	interfaces.SessionService
	calls            atomic.Int32
	mode             string
	err              error
	requireAdmission bool
}

func (s *evaluationCenterSession) KnowledgeQAByEvent(
	ctx context.Context,
	cm *types.ChatManage,
	events []types.EventType,
) error {
	if s.requireAdmission {
		if err := checkEvaluationAdmissionPolicy(ctx); err != nil {
			return err
		}
	}
	s.calls.Add(1)
	if !types.IsBackgroundTask(ctx) {
		return errors.New("missing background governor")
	}
	if cm.DisableVectorMatch != (s.mode == "bm25") ||
		cm.DisableKeywordsMatch != (s.mode == "vector") {
		return errors.New("incorrect native retrieval flags")
	}
	expected := 1
	if s.mode == "rerank" {
		expected = 2
		cm.RerankDiagnostics = &types.RerankDiagnostics{
			ModelID: cm.RerankModelID, Outcome: types.RerankOutcomeOK, Applied: true,
			CandidateCount: 1, ResultCount: 1,
		}
	}
	if s.mode == "rag" {
		expected = len(types.Pipline["rag"])
	}
	if len(events) != expected {
		return errors.New("incorrect native pipeline")
	}
	if s.mode == "rag" {
		cm.ChatResponse = &types.ChatResponse{Content: "answer"}
	}
	cm.SearchResult = []*types.SearchResult{{Content: "evidence", ChunkIndex: 0}}
	return s.err
}

func TestEvaluationCenterRetainsActualResultsWithoutReplayingPipeline(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := syncdb.Open(t, dialect)
			directory := "sqlite"
			if dialect == "postgres" {
				directory = "versioned"
			}
			raw, err := os.ReadFile(
				"../../../migrations/" + directory + "/003057_evaluation_runs.up.sql",
			)
			require.NoError(t, err)
			require.NoError(t, db.Exec(string(raw)).Error)
			for _, mode := range []string{"bm25", "vector", "hybrid", "rerank", "rag"} {
				t.Run(mode, func(t *testing.T) {
					ctx := types.WithExecutionTenant(t.Context(), 1)
					store := runs.New(db)
					row, err := store.Create(
						ctx,
						1,
						"center-"+mode,
						map[string]string{"mode": mode},
						1,
						2,
					)
					require.NoError(t, err)
					row, err = store.Claim(ctx, 1, row.ID)
					require.NoError(t, err)
					b := &evaluationRunBinding{
						row:    row,
						config: interfaces.EvaluationRunConfig{Mode: mode, TopK: 5, RerankModelID: "fixture-rerank"},
					}
					ctx = context.WithValue(ctx, evaluationRunKey{}, b)
					knowledge := &evaluationCenterKnowledge{requireAdmission: true}
					session := &evaluationCenterSession{mode: mode, requireAdmission: true}
					detail := &types.EvaluationDetail{
						Task: &types.EvaluationTask{
							ID:        row.ID,
							TenantID:  1,
							DatasetID: "fixture",
						},
						Params: &types.ChatManage{},
					}
					memory := newEvaluationMemoryStorage()
					memory.register(detail)
					svc := &EvaluationService{
						runStore: store, evaluationMemoryStorage: memory,
						knowledgeService: knowledge, sessionService: session,
						dataset: evaluationDatasetStub{
							pairs: []*types.QAPair{
								{
									QID:      0,
									Question: "question",
									Answer:   "answer",
									PIDs:     []int{0},
									Passages: []string{"evidence"},
								},
							},
						},
					}
					require.NoError(t, svc.EvalDataset(ctx, detail, "isolated"))
					persisted, err := store.Get(ctx, 1, row.ID)
					require.NoError(t, err)
					retained := decodeEvaluationSnapshot(persisted.SnapshotJSON)
					require.NotNil(t, retained)
					svc.evaluationMemoryStorage = newEvaluationMemoryStorage()
					svc.evaluationMemoryStorage.register(retained)
					// Fresh runtime state, exact saved receipts: index and model calls stay 1.
					svc.runStore = runs.New(db)
					require.NoError(t, svc.EvalDataset(ctx, retained, "isolated"))
					require.EqualValues(t, 1, knowledge.calls.Load())
					require.EqualValues(t, 1, session.calls.Load())
					items, err := store.Items(ctx, 1, row.ID)
					require.NoError(t, err)
					require.Len(t, items, 2)
					require.NoError(t, store.Finish(ctx, 1, row.ID, row.Owner, true))
					finished, err := store.Get(ctx, 1, row.ID)
					require.NoError(t, err)
					require.Equal(t, "succeeded", finished.State)
					// Completion outcome is durable; retrieval-only runs do not fabricate an answer.
					if mode != "rag" {
						require.Contains(t, items[1].OutcomeJSON, `"generation_executed":false`)
					}
				})
			}
		})
	}
}

// An empty model key can never reserve capacity, even with a configured backend.
// This checks policy propagation through corpus and per-question task contexts.
func checkEvaluationAdmissionPolicy(ctx context.Context) error {
	release, err := limiter.AcquireNamedN(ctx, "", "", 0)
	release()
	if !errors.Is(err, limiter.ErrAdmissionUnavailable) {
		return errors.New("evaluation center lost required model admission policy")
	}
	return nil
}

func TestEvaluationCenterUnknownInvocationCannotChargeAgain(t *testing.T) {
	db := syncdb.Open(t, "sqlite")
	raw, err := os.ReadFile("../../../migrations/sqlite/003057_evaluation_runs.up.sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(raw)).Error)
	ctx := types.WithExecutionTenant(t.Context(), 1)
	store := runs.New(db)
	row, err := store.Create(ctx, 1, "unknown-pipeline", map[string]string{}, 1, 2)
	require.NoError(t, err)
	row, err = store.Claim(ctx, 1, row.ID)
	require.NoError(t, err)
	b := &evaluationRunBinding{
		row:    row,
		config: interfaces.EvaluationRunConfig{Mode: "hybrid", TopK: 5},
	}
	ctx = context.WithValue(ctx, evaluationRunKey{}, b)
	ctx = types.WithBackgroundTask(ctx)
	session := &evaluationCenterSession{mode: "hybrid", err: context.DeadlineExceeded}
	svc := &EvaluationService{runStore: store, sessionService: session}
	qa := &types.QAPair{Question: "question"}
	require.ErrorIs(
		t,
		svc.executeEvaluationQuestion(ctx, 0, qa, &types.ChatManage{}),
		context.DeadlineExceeded,
	)
	require.ErrorIs(
		t,
		svc.executeEvaluationQuestion(ctx, 0, qa, &types.ChatManage{}),
		runs.ErrUnknown,
	)
	require.EqualValues(t, 1, session.calls.Load())
}
