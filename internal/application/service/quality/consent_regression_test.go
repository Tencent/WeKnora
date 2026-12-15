package quality

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	repo "github.com/Tencent/WeKnora/internal/application/repository/quality"
	"github.com/Tencent/WeKnora/internal/retrieval/trace"
	"github.com/Tencent/WeKnora/internal/types"
)

// Only submissions with the same confirmed diagnostic scope can merge.
func incidentSubmissions(t *testing.T, s *Service, db *gorm.DB, a Actor, question string) func(string) repo.Source {
	t.Helper()
	ctx := t.Context()
	_, err := s.SetSampling(ctx, a, Write{"optin", 0}, Sampling{"summary"})
	require.NoError(t, err)
	origin := context.WithValue(ctx, types.TenantIDContextKey, a.Tenant)
	origin = types.WithPrincipal(origin, types.Principal{Type: types.PrincipalWebUser, ID: a.User})
	origin = types.WithPrincipalAuthSource(origin, types.AuthSourceWeb)
	session := &types.Session{ID: "s", TenantID: a.Tenant, UserID: a.User}
	c := s.deps.Collector
	return func(message string) repo.Source {
		t.Helper()
		if message != "m" {
			require.NoError(t, db.Exec(`INSERT INTO messages (id,request_id,session_id,role,content,is_completed)
				VALUES (?,?,'s','assistant','answer',true)`, message, uuid.NewString()).Error)
		}
		call, capture := c.Begin(ctx, origin, session, message, question, false)
		require.NotNil(t, capture)
		trace.Scope(call, "kb", []string{"kb"}, 1)
		capture.Finish("completed")
		require.Len(t, c.q, 1)
		c.flush(ctx, <-c.q)
		p, err := s.PreviewShare(ctx, a, "s", message)
		require.NoError(t, err)
		require.True(t, p.Available)
		feedback, err := s.SetFeedback(ctx, a, Write{"vote-" + message, 0}, "s", message, &Vote{
			Vote: "down", Share: Share{Enabled: true, Question: question, Include: true, ScopeHash: p.ScopeHash},
		})
		require.NoError(t, err)
		var src repo.Source
		require.NoError(t, db.Where("feedback_id=?", feedback.ID).Take(&src).Error)
		return src
	}
}

func TestQuestionConsentSurvivesCaseSourcePageLimit(t *testing.T) {
	s, db, a := qualityFixture(t)
	s.deps.KBs = kbStub{}
	ctx := t.Context()
	spec := Spec{
		Question: "差旅标准", Scope: Scope{KBs: []string{"kb"}}, Cohort: "incident",
		Severity: "normal", Expect: Expectation{Behavior: "clarify"},
	}
	submit := incidentSubmissions(t, s, db, a, spec.Question)
	first := submit("m")
	input := TestInput{Spec: spec, Case: first.CaseID, Source: first.ID}
	test, err := s.SaveTest(ctx, a, Write{"initial", 0}, "", input)
	require.NoError(t, err)
	for range 99 {
		require.Equal(t, first.CaseID, submit(uuid.NewString()).CaseID)
	}
	_, err = s.Test(ctx, a, test.ID, 1)
	require.NoError(t, err, "100 sources")
	last := submit(uuid.NewString())
	require.Equal(t, first.CaseID, last.CaseID)
	detail, err := s.Test(ctx, a, test.ID, 1)
	require.NoError(t, err, "101 sources")
	require.Equal(t, first.ID, detail.Version.SourceID)
	_, err = s.SaveTest(ctx, a, Write{"edit", test.Version}, test.ID, input)
	require.NoError(t, err, "the original source can still authorize a new revision")
	_, err = s.SetFeedback(ctx, a, Write{"withdraw", 1}, "s", "m", nil)
	require.NoError(t, err)
	_, err = s.Test(ctx, a, test.ID, 1)
	require.ErrorIs(t, err, ErrMissing)
	_, err = s.SaveTest(ctx, a, Write{"reuse", 0}, "", input)
	require.ErrorIs(t, err, ErrMissing)
}

func TestQuestionRevisionCannotSwitchConsentWithinCase(t *testing.T) {
	s, db, a := qualityFixture(t)
	s.deps.KBs = kbStub{}
	ctx := t.Context()
	spec := Spec{
		Question: "住宿上限", Scope: Scope{KBs: []string{"kb"}}, Cohort: "incident",
		Severity: "normal", Expect: Expectation{Behavior: "clarify"},
	}
	submit := incidentSubmissions(t, s, db, a, spec.Question)
	first, second := submit("m"), submit(uuid.NewString())
	require.Equal(t, first.CaseID, second.CaseID)
	input := TestInput{Spec: spec, Case: first.CaseID, Source: first.ID}
	test, err := s.SaveTest(ctx, a, Write{"original", 0}, "", input)
	require.NoError(t, err)
	input.Source = second.ID
	_, err = s.SaveTest(ctx, a, Write{"swap", test.Version}, test.ID, input)
	require.ErrorIs(t, err, ErrConflict)
	forged := input
	forged.Derived = &Member{ID: test.ID, Rev: test.Version}
	_, err = s.SaveTest(ctx, a, Write{"swap-copy", 0}, "", forged)
	require.ErrorIs(t, err, ErrConflict)
	input.Source = first.ID
	input.Question += "是多少？"
	input.Independent = true
	_, err = s.SaveTest(ctx, a, Write{"detach", test.Version}, test.ID, input)
	require.ErrorIs(t, err, ErrConflict)
	input.Independent = false
	_, err = s.SaveTest(ctx, a, Write{"edit", test.Version}, test.ID, input)
	require.NoError(t, err)
	_, err = s.SetFeedback(ctx, a, Write{"withdraw", 1}, "s", "m", nil)
	require.NoError(t, err)
	for _, rev := range []int{1, 2} {
		_, err = s.Test(ctx, a, test.ID, rev)
		require.ErrorIs(t, err, ErrMissing)
	}
}
