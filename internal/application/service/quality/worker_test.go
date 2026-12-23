package quality

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	repo "github.com/Tencent/WeKnora/internal/application/repository/quality"
	"github.com/Tencent/WeKnora/internal/infrastructure/chunker"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/retrieval"
	"github.com/Tencent/WeKnora/internal/retrieval/trace"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type kbStub struct {
	interfaces.KnowledgeBaseRepository
}

func (kbStub) GetKnowledgeBaseByIDAndTenant(_ context.Context, id string, t uint64) (*types.KnowledgeBase, error) {
	if id != "kb" || t != 41 {
		return nil, ErrMissing
	}
	return &types.KnowledgeBase{ID: id, TenantID: t, EmbeddingModelID: "e"}, nil
}

type docStub struct{ interfaces.KnowledgeService }

func (docStub) GetKnowledgeBatch(context.Context, uint64, []string) ([]*types.Knowledge, error) {
	return []*types.Knowledge{
		{
			ID:              "doc",
			TenantID:        41,
			KnowledgeBaseID: "kb",
			Type:            "manual",
			ParseStatus:     "completed",
			EnableStatus:    "enabled",
		},
	}, nil
}

func (docStub) GetKnowledgeFile(context.Context, string) (io.ReadCloser, string, error) {
	return io.NopCloser(strings.NewReader(strings.Repeat("差旅住宿标准，特批以外按照财务制度执行。\n", 10))), "demo.md", nil
}

type tenantStub struct{ interfaces.TenantService }

func (tenantStub) GetTenantByID(context.Context, uint64) (*types.Tenant, error) {
	return &types.Tenant{ID: 41}, nil
}

type userStub struct{ interfaces.UserService }

func (userStub) GetUserByID(context.Context, string) (*types.User, error) {
	return &types.User{ID: "user", IsActive: true}, nil
}

type memberStub struct{ interfaces.TenantMemberService }

func (memberStub) GetMembership(context.Context, string, uint64) (*types.TenantMember, error) {
	return &types.TenantMember{Status: types.TenantMemberStatusActive, Role: types.TenantRoleAdmin}, nil
}

type modelStub struct{ interfaces.ModelService }

func (modelStub) GetModelByID(_ context.Context, id string) (*types.Model, error) {
	return &types.Model{ID: id, TenantID: 41, Type: types.ModelTypeEmbedding}, nil
}

func (modelStub) GetEmbeddingModel(context.Context, string) (embedding.Embedder, error) {
	return embedStub{}, nil
}

type embedStub struct{ embedding.Embedder }

func (embedStub) Embed(context.Context, string) ([]float32, error) { return []float32{1, 0, 0, 0}, nil }
func (embedStub) BatchEmbed(_ context.Context, texts []string) ([][]float32, error) {
	var vs [][]float32
	for range texts {
		vs = append(vs, []float32{1, 0, 0, 0})
	}
	return vs, nil
}

type fixtureRunner struct{ calls int }

func (*fixtureRunner) Defaults(context.Context, string, *types.RetrievalConfig) (Policy, error) {
	return Policy{
		Mode: retrieval.Hybrid,
		RetrievalConfig: types.RetrievalConfig{
			EmbeddingTopK:    10,
			RerankTopK:       3,
			RRFK:             60,
			RRFVectorWeight:  1,
			RRFKeywordWeight: 1,
		},
	}, nil
}

func (r *fixtureRunner) Retrieve(ctx context.Context, p Plan) ([]*types.SearchResult, error) {
	if !types.PrivateEvaluation(ctx) {
		return nil, ErrDenied
	}
	r.calls++
	retrieval.ObserveScope(ctx, p.Targets, p.Effective)
	rows := []*types.SearchResult{{ID: "a", KnowledgeBaseID: "kb", KnowledgeID: "other"}}
	if p.Effective.RerankTopK > 3 {
		rows = append(rows, &types.SearchResult{ID: "b", KnowledgeBaseID: "kb", KnowledgeID: "doc"})
	}
	retrieval.Rows(ctx, "final", rows)
	return rows, nil
}

func (*fixtureRunner) Fuse(
	_ context.Context,
	v, k [][]*types.IndexWithScore,
	_ *types.RetrievalConfig,
) []*types.IndexWithScore {
	if len(v) > 0 && len(k) > 0 {
		return v[0]
	}
	return nil
}

type queueStub struct{ tasks []*asynq.Task }

func (q *queueStub) Enqueue(t *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	q.tasks = append(q.tasks, t)
	return &asynq.TaskInfo{}, nil
}

func runFixture(t *testing.T, mode string) (*Service, *gorm.DB, Actor, Receipt) {
	t.Helper()
	ctx := context.Background()
	s, db, a := qualityFixture(t)
	s.deps.KBs = kbStub{}
	s.deps.Tenants = tenantStub{}
	s.deps.Documents = docStub{}
	s.deps.Users = userStub{}
	s.deps.Members = memberStub{}
	s.deps.Models = modelStub{}
	s.deps.Tasks = &queueStub{}
	s.deps.Runner = &fixtureRunner{}
	spec := Spec{
		Question: "住宿标准",
		Scope:    Scope{KBs: []string{"kb"}},
		Cohort:   "holdout",
		Severity: "critical",
		Expect: Expectation{
			Behavior: "answer",
			Evidence: EvidenceSet{All: []Group{{Any: []Anchor{{Document: "doc"}}}}},
		},
	}
	k := 5
	base := Arm{Source: "current"}
	candidate := Arm{Overrides: Overrides{RerankTopK: &k}}
	if mode == "index" {
		t.Setenv("WEKNORA_QUALITY_INDEX", "41")
		spec.Scope.Documents = []string{"doc"}
		base.Index = &IndexPlan{Size: 64, Overlap: 5, Embedding: "e"}
		candidate.Index = &IndexPlan{Size: 85, Overlap: 10, Embedding: "e"}
	}
	td, err := s.SaveTest(ctx, a, Write{"save", 0}, "", TestInput{Spec: spec})
	require.NoError(t, err)
	suite, err := s.SaveSuite(
		ctx,
		a,
		Write{"suite", 0},
		"",
		SuiteInput{KB: "kb", Name: "回归", Members: []Member{{td.ID, td.Version, true}}},
	)
	require.NoError(t, err)
	run, err := s.StartRun(
		ctx,
		a,
		Write{"start", 0},
		RunInput{
			Suite:     suite.ID,
			Revision:  suite.Version,
			Profile:   retrieval.SearchAPI,
			Mode:      mode,
			Baseline:  base,
			Candidate: &candidate,
			Repeat:    1,
		},
	)
	require.NoError(t, err)
	return s, db, a, run
}

func executeFixture(t *testing.T, s *Service, a Actor, receipt Receipt) Summary {
	t.Helper()
	ctx := context.Background()
	s.dispatch(ctx)
	q := s.deps.Tasks.(*queueStub)
	require.Len(t, q.tasks, 1)
	require.NotContains(t, string(q.tasks[0].Payload()), "住宿标准")
	require.NoError(t, s.Handle(ctx, q.tasks[0]))
	require.NoError(t, s.Handle(ctx, q.tasks[0]))
	s.dispatch(ctx)
	progress, err := s.Run(ctx, a, receipt.ID)
	require.NoError(t, err)
	items, err := s.Items(ctx, a, receipt.ID, Filter{})
	require.NoError(t, err)
	require.Equal(t, "succeeded", progress.Run.Status, "%s", data(items))
	require.Equal(t, "passed", progress.Run.Verdict, "%s", data(items))
	var summary Summary
	require.NoError(t, json.Unmarshal(progress.Run.Report, &summary))
	require.Equal(t, 2, summary.Executed)
	return summary
}

func TestPairedWorkerAndRedelivery(t *testing.T) {
	s, _, a, r := runFixture(t, "retrieval")
	out := executeFixture(t, s, a, r)
	require.Equal(t, 1, out.Gains)
	require.Equal(t, 2, s.deps.Runner.(*fixtureRunner).calls)
}

func TestExpiredLeaseAndCancelledWorkerCannotCommit(t *testing.T) {
	s, db, a, r := runFixture(t, "retrieval")
	ctx := context.Background()
	s.dispatch(ctx)
	q := s.deps.Tasks.(*queueStub)
	var ticket ticket
	require.NoError(t, json.Unmarshal(q.tasks[0].Payload(), &ticket))
	capture := func() repo.Item {
		var it repo.Item
		require.NoError(
			t,
			db.Transaction(func(tx *gorm.DB) error { var err error; _, it, err = claim(tx, ticket); return err }),
		)
		return it
	}
	old := capture()
	require.NoError(
		t,
		repo.ByID(db.Model(&repo.Item{}), 41, old.ID).Update("lease_until", time.Now().UTC().Add(-day)).Error,
	)
	next := capture()
	require.NotEqual(t, old.LeaseToken, next.LeaseToken)
	require.ErrorIs(t, commitItem(db, old, Result{}, ""), ErrStale)
	_, err := s.Cancel(ctx, a, Write{"cancel", 2}, r.ID)
	require.NoError(t, err)
	require.ErrorIs(t, commitItem(db, next, Result{}, ""), ErrStale)
	acknowledgeCancellation(db, old)
	s.dispatch(ctx)
	pending, err := s.Run(ctx, a, r.ID)
	require.NoError(t, err)
	require.Equal(t, "cancelling", pending.Run.Status)
	var slots int64
	require.NoError(t, db.Model(&repo.Slot{}).Where("run_id=?", r.ID).Count(&slots).Error)
	require.EqualValues(t, 1, slots)
	acknowledgeCancellation(db, next)
	s.dispatch(ctx)
	status, err := s.Run(ctx, a, r.ID)
	require.NoError(t, err)
	require.Equal(t, "cancelled", status.Run.Status)
}

func TestMapContinuousRange(t *testing.T) {
	rev := 0
	spec := Spec{
		Scope: Scope{KBs: []string{"kb"}, Documents: []string{"doc"}},
		Expect: Expectation{
			Evidence: EvidenceSet{
				All: []Group{
					{
						Any: []Anchor{
							{
								Document:  "doc",
								Chunk:     "x",
								Revision:  &rev,
								Locator:   &Locator{Start: 1, End: 4},
								QuoteHash: quoteHash("乙丙丁"),
							},
						},
					},
				},
			},
		},
	}
	parts := []chunker.Chunk{{Content: "甲乙", End: 2}, {Content: "丙丁", Start: 2, End: 4}}
	rows, err := mapRanges("甲乙丙丁", spec, parts)
	require.NoError(t, err)
	require.Equal(t, trace.Evidence{Document: "doc", Chunk: "x", KB: "kb", Revision: &rev}, rows[1][1])
	_, err = mapRanges("甲乙丙丁乙丙丁", spec, parts)
	require.ErrorIs(t, err, ErrStale)
}
