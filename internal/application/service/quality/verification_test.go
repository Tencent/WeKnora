package quality

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	repo "github.com/Tencent/WeKnora/internal/application/repository/quality"
	"github.com/Tencent/WeKnora/internal/retrieval"
	"github.com/Tencent/WeKnora/internal/retrieval/trace"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type answerModels struct{ modelStub }

func (m answerModels) GetModelByID(ctx context.Context, id string) (*types.Model, error) {
	if id == "answer" {
		return &types.Model{ID: id, Type: types.ModelTypeKnowledgeQA, TenantID: 41}, nil
	}
	return m.modelStub.GetModelByID(ctx, id)
}

type answerFixture struct {
	fixtureRunner
	generation string
	model      string
	text       string
}

func (f *answerFixture) DefaultAnswerModel(context.Context, string) (string, error) {
	if f.model != "" {
		return f.model, nil
	}
	return "answer", nil
}

func (f *answerFixture) GenerationHash() string { return f.generation }
func (f *answerFixture) Answer(ctx context.Context, p Plan, model string, effective bool) (Answer, error) {
	if !types.PrivateEvaluation(ctx) || model != "answer" || effective {
		return Answer{}, ErrDenied
	}
	retrieval.ObserveScope(ctx, p.Targets, p.Effective)
	rows := []*types.SearchResult{{ID: "clause", KnowledgeID: "doc", KnowledgeBaseID: "kb", ContentRevision: 3}}
	retrieval.Rows(ctx, "final", rows)
	retrieval.Rows(ctx, "context_prepared", rows)
	trace.Mark(ctx, "model_context_sent", "ok", 1, 1)
	return Answer{Text: f.text}, nil
}

type evidenceFixture struct{ interfaces.ChunkService }

func (evidenceFixture) GetChunkByID(_ context.Context, id string) (*types.Chunk, error) {
	return &types.Chunk{
		ID: id, TenantID: 41, KnowledgeBaseID: "kb", KnowledgeID: "doc", Content: "财务特批",
		ContentRevision: 3, StartAt: 3, EndAt: 7, IsEnabled: true,
	}, nil
}

func TestIncidentRepairAndAnswerVerification(t *testing.T) {
	t.Setenv("WEKNORA_QUALITY_ANSWERS", "41")
	s, db, a := qualityFixture(t)
	ctx := context.Background()
	s.deps.KBs = kbStub{}
	s.deps.Tenants = tenantStub{}
	s.deps.Documents = docStub{}
	s.deps.Chunks = evidenceFixture{}
	s.deps.Users = userStub{}
	s.deps.Members = memberStub{}
	s.deps.Models = answerModels{}
	q := &queueStub{}
	s.deps.Tasks = q
	runner := &answerFixture{generation: "policy1", text: `需经财务特批。<kb kb_id="kb" chunk_id="clause"/>`}
	s.deps.Runner = runner
	share := Share{Enabled: true, Target: "kb", Question: "主办方订房，超标部分可否报销？"}
	submit := incidentSubmissions(t, s, db, a, share.Question)
	first := submit("m")
	inbox, err := s.Cases(ctx, a, Filter{KB: "kb"})
	require.NoError(t, err)
	require.Len(t, inbox.Rows, 1)
	id := inbox.Rows[0].ID
	view := func() Detail {
		c, err := s.Case(ctx, a, id, false)
		require.NoError(t, err)
		return c
	}
	step := func(to, ref string) {
		_, err := s.TransitionCase(
			ctx,
			a,
			Write{"transition-" + to, view().Case.Version},
			id,
			Transition{To: to, Ref: ref},
		)
		require.NoError(t, err, to)
	}
	d := "answer"
	expected := []Anchor{{Document: "doc", Chunk: "clause"}}
	_, err = s.Triage(
		ctx,
		a,
		Write{"triage", view().Case.Version},
		id,
		Triage{Diagnosis: &d, Assignee: &a.User, Expected: &expected},
	)
	require.NoError(t, err)
	c := view()
	var pinned []Anchor
	require.NoError(t, json.Unmarshal(c.Case.Expected, &pinned))
	require.Equal(t, 3, *pinned[0].Revision)
	require.Equal(t, quoteHash("财务特批"), pinned[0].QuoteHash)
	step("triaged", "")
	step("fixing", "")
	spec := Spec{
		Question: share.Question, Scope: Scope{KBs: []string{"kb"}}, Cohort: "incident", Severity: "critical",
		Expect: Expectation{
			Behavior: "answer", Facts: []string{"需要财务特批"}, Forbidden: []string{"一律可以报销"},
			Evidence: EvidenceSet{All: []Group{{Any: pinned}}},
		},
	}
	test, err := s.SaveTest(ctx, a, Write{"test", 0}, "", TestInput{Spec: spec, Case: id, Source: c.Sources[0].ID})
	require.NoError(t, err)
	// The case remains visible if the required question's original source is withdrawn.
	require.Equal(t, first.CaseID, submit("also").CaseID)
	require.Len(t, view().Sources, 2)
	members := []Member{{ID: test.ID, Rev: 1, Required: true}}
	suite, err := s.SaveSuite(ctx, a, Write{"suite", 0}, "", SuiteInput{Name: "财务制度", KB: "kb", Members: members})
	require.NoError(t, err)
	rep, err := s.Propose(ctx, a, Write{"proposal", view().Case.Version}, id, Proposal{
		Kind: "policy", Target: "kb", Tests: members, Text: "提高召回数", Evidence: pinned,
	})
	require.NoError(t, err)
	t.Run("a surviving submission cannot expose an expired draft", func(t *testing.T) {
		tx := db.Begin()
		require.NoError(t, tx.Error)
		defer tx.Rollback()
		deps := s.deps
		deps.Store = repo.New(tx)
		svc := New(deps)
		require.NoError(t, tx.Exec("UPDATE messages SET deleted_at=CURRENT_TIMESTAMP WHERE id='m'").Error)
		rows, err := svc.Repairs(ctx, a, id)
		require.NoError(t, err)
		require.Len(t, rows, 1)
		require.Empty(t, rows[0].Repair.Draft)
		_, err = svc.TransitionRepair(ctx, a, Write{"invalid-review", rows[0].Repair.Version}, rep.ID,
			Approval{To: "reviewed", Revision: rows[0].Current.Revision})
		require.ErrorIs(t, err, ErrMissing)
	})
	advance := func(to string) error {
		list, err := s.Repairs(ctx, a, id)
		require.NoError(t, err)
		require.Len(t, list, 1)
		_, err = s.TransitionRepair(ctx, a, Write{"action-" + to, list[0].Repair.Version}, rep.ID,
			Approval{To: to, Revision: list[0].Current.Revision})
		return err
	}
	require.NoError(t, advance("reviewed"))
	require.ErrorIs(t, advance("applied"), ErrConflict)
	require.NoError(t, db.Exec(`UPDATE tenants SET retrieval_config='{"embedding_top_k":40}' WHERE id=41`).Error)
	require.NoError(t, advance("applied"))
	step("verifying", rep.ID)
	// Explicitly reapprove a new anchor after a source edit. Prior suites
	// remain intact and cannot satisfy the new verification requirement.
	spec.Expect.Evidence.All[0].Any = []Anchor{{Document: "doc"}}
	next, err := s.SaveTest(
		ctx,
		a,
		Write{"new-label", 1},
		test.ID,
		TestInput{Spec: spec, Case: id, Source: c.Sources[0].ID},
	)
	require.NoError(t, err)
	members[0].Rev = next.Version
	list, err := s.Repairs(ctx, a, id)
	require.NoError(t, err)
	_, err = s.TransitionRepair(ctx, a, Write{"new-approval", list[0].Repair.Version}, rep.ID,
		Approval{To: "relabel", Revision: list[0].Current.Revision, Relabel: &members[0]})
	require.NoError(t, err)
	// A second required question comes from a different incident. It is not
	// included in the repair's own minimum list.
	require.NoError(t, db.Exec(`INSERT INTO messages (id,request_id,session_id,role,content,is_completed)
		VALUES ('b','other','s','assistant','other',true)`).Error)
	share.Question = "会务安排的住宿也需要审批吗？"
	second, err := s.SetFeedback(ctx, a, Write{"share-b", 0}, "s", "b", &Vote{Vote: "down", Share: share})
	require.NoError(t, err)
	var source repo.Source
	require.NoError(t, db.Where("feedback_id=?", second.ID).Take(&source).Error)
	extra := spec
	extra.Question = share.Question
	secondTest, err := s.SaveTest(
		ctx,
		a,
		Write{"extra", 0},
		"",
		TestInput{Spec: extra, Case: source.CaseID, Source: source.ID},
	)
	require.NoError(t, err)
	members = append(members, Member{ID: secondTest.ID, Rev: 1, Required: true})
	_, err = s.SaveSuite(ctx, a, Write{"new-suite", 1}, suite.ID, SuiteInput{Name: "财务修订", KB: "kb", Members: members})
	require.NoError(t, err)
	start := RunInput{
		Suite: suite.ID, Revision: 1, Profile: retrieval.Quick, Mode: "quick_answer",
		Repeat: 1, Repair: rep.ID, Purpose: "verify",
	}
	_, err = s.StartRun(ctx, a, Write{"wrong-suite", 0}, start)
	require.ErrorIs(t, err, ErrConflict)
	start.Revision = 2
	start.Baseline.Model = "other"
	_, err = s.StartRun(ctx, a, Write{"wrong-model", 0}, start)
	require.ErrorIs(t, err, ErrInvalid)
	start.Baseline.Model = ""
	wrongMode := start
	wrongMode.Mode = "retrieval"
	_, err = s.PreviewRun(ctx, a, wrongMode)
	require.ErrorIs(t, err, ErrConflict)
	optional := append([]Member(nil), members...)
	optional[0].Required = false
	optionalInput := SuiteInput{Name: "非必测", KB: "kb", Members: optional}
	optionalSuite, err := s.SaveSuite(ctx, a, Write{"optional", 0}, "", optionalInput)
	require.NoError(t, err)
	invalid := start
	invalid.Suite, invalid.Revision = optionalSuite.ID, 1
	_, err = s.PreviewRun(ctx, a, invalid)
	require.ErrorIs(t, err, ErrConflict)
	_, err = s.StartRun(ctx, a, Write{"optional-run", 0}, invalid)
	require.ErrorIs(t, err, ErrConflict)
	_, err = s.PreviewRun(ctx, a, start)
	require.NoError(t, err)
	run, err := s.StartRun(ctx, a, Write{"run", 0}, start)
	require.NoError(t, err)
	s.dispatch(ctx)
	require.Len(t, q.tasks, 1)
	require.NoError(t, s.Handle(ctx, q.tasks[0]))
	s.dispatch(ctx)
	require.Len(t, q.tasks, 2)
	require.NoError(t, s.Handle(ctx, q.tasks[1]))
	s.dispatch(ctx)
	progress, err := s.Run(ctx, a, run.ID)
	require.NoError(t, err)
	require.Equal(t, "succeeded", progress.Run.Status)
	require.Equal(t, "inconclusive", progress.Run.Verdict)
	require.ErrorIs(t, advance("verified"), ErrConflict)
	items, err := s.Items(ctx, a, run.ID, Filter{})
	require.NoError(t, err)
	require.Len(t, items.Rows, 2)
	var result Result
	require.NoError(t, json.Unmarshal(items.Rows[0].Result, &result))
	require.Equal(t, "pass", result.Score.Verdict)
	require.Len(t, result.Answer.Citations, 1)
	assess := func(p ReviewInput) error {
		_, err := s.Review(ctx, a, Write{"review", progress.Run.Version}, run.ID, items.Rows[0].ID, p)
		return err
	}
	review := ReviewInput{
		Decision: "pass", Behavior: "answer", Round: 1, Facts: []bool{true}, Grounded: []bool{true},
		Forbidden: []bool{false}, Supported: []bool{true},
	}
	review.Forbidden[0] = true
	require.ErrorIs(t, assess(review), ErrConflict, "correct retrieval cannot excuse a false claim")
	review.Forbidden[0] = false
	review.Supported[0] = false
	require.ErrorIs(t, assess(review), ErrConflict, "a reference can be present without supporting the claim")
	review.Supported[0] = true
	review.Round = 2
	require.ErrorIs(t, assess(review), ErrConflict)
	review.Round = 1
	require.NoError(t, assess(review))
	// Another item can still be reviewed from the same page. Older clients
	// without the item version must first refresh their stale run version.
	secondWrite := Write{"review2", progress.Run.Version}
	_, err = s.Review(ctx, a, secondWrite, run.ID, items.Rows[1].ID, review)
	require.ErrorIs(t, err, ErrStale)
	secondReview := review
	secondReview.ItemVersion = items.Rows[1].Version
	last, err := s.Review(ctx, a, secondWrite, run.ID, items.Rows[1].ID, secondReview)
	require.NoError(t, err)
	removeB := func() {
		require.NoError(t, db.Exec("UPDATE messages SET deleted_at=CURRENT_TIMESTAMP WHERE id='b'").Error)
	}
	restoreB := func() { require.NoError(t, db.Exec("UPDATE messages SET deleted_at=NULL WHERE id='b'").Error) }
	removeB()
	hidden, err := s.Run(ctx, a, run.ID)
	require.NoError(t, err)
	require.Equal(t, "revoked", hidden.Run.Verdict)
	require.Empty(t, hidden.Run.Report)
	history, err := s.Runs(ctx, a, Filter{KB: "kb"})
	require.NoError(t, err)
	require.Equal(t, "revoked", history.Rows[0].Verdict)
	require.ErrorIs(t, advance("verified"), ErrConflict)
	restoreB()
	runner.model = "changed"
	require.ErrorIs(t, advance("verified"), ErrStale)
	runner.model = "answer"
	runner.generation = "policy2"
	require.ErrorIs(t, advance("verified"), ErrStale)
	runner.generation = "policy1"
	require.NoError(t, advance("verified"))
	removeB()
	_, err = s.TransitionCase(ctx, a, Write{"stale", view().Case.Version}, id, Transition{To: "resolved", Ref: rep.ID})
	require.ErrorIs(t, err, ErrConflict)
	restoreB()
	step("resolved", rep.ID)
	closed := view()
	require.Equal(t, "resolved", closed.Case.Status)
	require.NotEmpty(t, closed.Timeline)
	bound := closed.Timeline[0]
	require.Equal(t, "verification_bound", bound.Action)
	require.Equal(t, run.ID, bound.RefID)
	require.Equal(t, "v"+strconv.Itoa(last.Version), bound.ReasonCode)
	t.Run("request verification again after closure", func(t *testing.T) {
		tx := db.Begin()
		require.NoError(t, tx.Error)
		defer tx.Rollback()
		deps := s.deps
		deps.Store = repo.New(tx)
		svc := New(deps)
		repairs, err := svc.Repairs(ctx, a, id)
		require.NoError(t, err)
		_, err = svc.TransitionRepair(ctx, a, Write{"reverify", repairs[0].Repair.Version}, rep.ID,
			Approval{To: "reverify", Revision: repairs[0].Current.Revision})
		require.NoError(t, err)
		pending, err := svc.Case(ctx, a, id, false)
		require.NoError(t, err)
		require.Equal(t, "verifying", pending.Case.Status)
		require.NotNil(t, pending.Case.OpenKey)
		require.Contains(t, pending.Timeline, bound)
	})
	// Roll back each operation to exercise the same resolved case independently.
	for _, tc := range []struct {
		name, withdraw, verdict, repair, status string
	}{
		{"other incident withdrawn", "b", "revoked", "applied", "verifying"},
		{"required source withdrawn", "m", "revoked", "revoked", "fixing"},
		{"same round disagreement", "", "inconclusive", "applied", "verifying"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx := db.Begin()
			require.NoError(t, tx.Error)
			defer tx.Rollback()
			deps := s.deps
			deps.Store = repo.New(tx)
			svc := New(deps)
			if tc.withdraw != "" {
				_, err := svc.SetFeedback(ctx, a, Write{"withdraw", 1}, "s", tc.withdraw, nil)
				require.NoError(t, err)
			} else {
				other := a
				other.User = "admin2"
				require.NoError(t, tx.Exec(`INSERT INTO users (id,username,email,password_hash,tenant_id)
					VALUES ('admin2','admin2','admin2','x',41)`).Error)
				require.NoError(t, tx.Exec(`INSERT INTO tenant_members (user_id,tenant_id,role)
					VALUES ('admin2',41,'admin')`).Error)
				dispute := review
				dispute.Decision = "fail"
				dispute.ItemVersion = items.Rows[0].Version
				w := Write{"dispute", last.Version}
				_, err := svc.Review(ctx, other, w, run.ID, items.Rows[0].ID, dispute)
				require.ErrorIs(t, err, ErrStale)
				latest, err := svc.Items(ctx, other, run.ID, Filter{})
				require.NoError(t, err)
				require.Len(t, latest.Rows, 2)
				require.Equal(t, items.Rows[0].ID, latest.Rows[0].ID)
				require.Equal(t, items.Rows[0].UpdatedAt, latest.Rows[0].UpdatedAt)
				dispute.ItemVersion = latest.Rows[0].Version
				_, err = svc.Review(ctx, other, w, run.ID, items.Rows[0].ID, dispute)
				require.NoError(t, err)
			}
			after, err := svc.Run(ctx, a, run.ID)
			require.NoError(t, err)
			require.Equal(t, tc.verdict, after.Run.Verdict)
			repairs, err := svc.Repairs(ctx, a, id)
			require.NoError(t, err)
			require.Len(t, repairs, 1)
			require.Equal(t, tc.repair, repairs[0].Repair.State)
			reopened, err := svc.Case(ctx, a, id, false)
			require.NoError(t, err)
			require.Equal(t, tc.status, reopened.Case.Status)
			require.NotNil(t, reopened.Case.OpenKey)
			require.Empty(t, repairs[0].Repair.VerificationRunID)
			require.Contains(t, reopened.Timeline, bound)
		})
	}
	_, err = s.TransitionCase(
		ctx,
		a,
		Write{"reopen", view().Case.Version},
		id,
		Transition{To: "open", Reason: "regression"},
	)
	require.NoError(t, err)
	require.Equal(t, "open", view().Case.Status)
	t.Setenv("WEKNORA_QUALITY_FEEDBACK", "")
	require.True(t, s.HasVotes(ctx, a))
	states, err := s.Feedback(ctx, a, "s", []string{"m"})
	require.NoError(t, err)
	require.True(t, states[0].WithdrawOnly)
	_, err = s.SetFeedback(ctx, a, Write{"undo", states[0].Version}, "s", "m", nil)
	require.NoError(t, err)
	_, err = s.Test(ctx, a, test.ID, 1)
	require.ErrorIs(t, err, ErrMissing)
	items, err = s.Items(ctx, a, run.ID, Filter{})
	require.NoError(t, err)
	require.Empty(t, items.Rows[0].Result)
}

func TestReviewRejectsWrongBehaviorAndUnsentCitation(t *testing.T) {
	spec := Spec{Expect: Expectation{Behavior: "clarify"}}
	r := Result{Answer: &Answer{Citations: []trace.Evidence{{Chunk: "ref"}}}}
	require.False(t, reviewed(r, spec, ReviewInput{Decision: "pass", Behavior: "answer", Supported: []bool{true}}))
	runner := &answerFixture{generation: "x", text: `<kb kb_id="other" chunk_id="clause"/><kb chunk_id="invented"/>`}
	s := New(Dependencies{Runner: runner})
	ctx := types.WithCaller(context.Background(), types.Caller{TenantID: 41})
	p := Plan{Profile: retrieval.Quick, Targets: types.SearchTargets{{TenantID: 41, KnowledgeBaseID: "kb"}}}
	spec.Assert = Assertion{Stage: "final", K: 5, Match: "none"}
	got, err := s.runAnswer(
		ctx,
		Actor{Tenant: 41},
		spec,
		p,
		Frozen{Arm: Arm{Model: "answer"}, Generation: "x"},
		[]int{5},
	)
	require.NoError(t, err)
	require.Equal(t, 2, got.Answer.Invalid)
	require.Empty(t, got.Answer.Citations)
	require.False(t, reviewed(got, spec, ReviewInput{Decision: "pass", Behavior: "clarify"}))
}

func TestAnswerPassCannotOverrideRetrievalRequirement(t *testing.T) {
	spec := Spec{Assert: Assertion{Match: "all_groups"}, Expect: Expectation{Behavior: "answer"}}
	reviews := []repo.Review{{Round: 1, ReviewerID: "one", Decision: "pass", Findings: data(ReviewInput{
		Decision: "pass", Behavior: "answer", Supported: []bool{true}, Round: 1,
	})}}
	summary := Summary{Answers: &AnswerMetrics{}}
	for _, verdict := range []string{"fail", "inconclusive", "pass"} {
		r := Result{Score: Score{Verdict: verdict}, Answer: &Answer{Citations: []trace.Evidence{{Chunk: "other"}}}}
		require.Equal(t, verdict, verdictOf(repo.Item{Status: "succeeded"}, r, spec, reviews, &summary))
	}
	require.Equal(t, 3, summary.Answers.Passed)
}

// A second opinion must be able to challenge a passing result. A single
// reviewer cannot override a disagreement by starting a new round.
func TestReviewDisagreementNeedsANewConsensus(t *testing.T) {
	vote := func(user, decision string, round int) repo.Review {
		p := ReviewInput{Decision: decision, Behavior: "clarify", Round: round}
		return repo.Review{ReviewerID: user, Round: round, Decision: decision, Findings: data(p)}
	}
	rows := []repo.Review{vote("a", "pass", 1), vote("b", "fail", 1)}
	item := repo.Item{Status: "succeeded"}
	spec := Spec{Assert: Assertion{Match: "none"}, Expect: Expectation{Behavior: "clarify"}}
	v := Result{Answer: &Answer{}}
	out := Summary{Answers: &AnswerMetrics{}}
	verdict := func() string { return verdictOf(item, v, spec, rows, &out) }
	require.Equal(t, "inconclusive", verdict())
	rows = append(rows, vote("a", "pass", 2))
	require.Equal(t, "inconclusive", verdict())
	rows = append(rows, vote("a", "pass", 2))
	require.Equal(t, "inconclusive", verdict())
	rows[3] = vote("b", "pass", 2)
	require.Equal(t, "pass", verdict())
	require.Equal(t, 1, out.Answers.Reviewed)
	require.Equal(t, 1, out.Answers.Clarified)
	require.Equal(t, 1, out.Answers.NeedsClarification)
}

func TestSentEvidenceCoverageCountsEachConfirmedGroupOnce(t *testing.T) {
	clause := Anchor{Document: "doc", Chunk: "clause"}
	spec := Spec{Assert: Assertion{Match: "all_groups"}, Expect: Expectation{Evidence: EvidenceSet{All: []Group{
		{Any: []Anchor{clause, clause}}, {Any: []Anchor{{Document: "other"}}},
	}}}}
	out := Summary{Answers: &AnswerMetrics{}}
	v := Result{Answer: &Answer{Sources: []trace.Evidence{{Document: "doc", Chunk: "clause"}}}}
	evaluate := func() { verdictOf(repo.Item{Status: "succeeded"}, v, spec, nil, &out) }
	evaluate()
	require.Zero(t, out.Answers.SentGroups)
	v.Answer.Sent = true
	evaluate()
	require.Equal(t, 2, out.Answers.SentGroups)
	require.Equal(t, 1, out.Answers.CoveredGroups)
	require.Zero(t, out.Answers.Reviewed)
}
