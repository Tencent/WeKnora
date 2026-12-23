package quality

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	repo "github.com/Tencent/WeKnora/internal/application/repository/quality"
	"github.com/Tencent/WeKnora/internal/database"
	"github.com/Tencent/WeKnora/internal/retrieval/trace"
	"github.com/Tencent/WeKnora/internal/types"
)

func qualityFixture(t *testing.T) (*Service, *gorm.DB, Actor) {
	t.Helper()
	t.Setenv("WEKNORA_QUALITY_FEEDBACK", "41")
	t.Setenv("WEKNORA_QUALITY_STUDIO", "41")
	t.Setenv("WEKNORA_QUALITY_EVALUATION", "41")
	t.Setenv("WEKNORA_QUALITY_FINGERPRINT_KEY", strings.Repeat("k", 32))
	path := filepath.Join(t.TempDir(), "测试.sqlite")
	require.NoError(t, database.RunMigrationsWithOptions("", database.MigrationOptions{SQLiteDBPath: path}))
	db, err := database.OpenSQLite(path, &gorm.Config{})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, database.CloseDB(db)) })
	for _, stmt := range []string{
		"INSERT INTO tenants (id,name,business) VALUES (41,'demo','test')",
		"INSERT INTO users (id,username,email,password_hash,tenant_id) VALUES ('user','tester','local','x',41)",
		"INSERT INTO tenant_members (user_id,tenant_id,role) VALUES ('user',41,'admin')",
		"INSERT INTO sessions (id,tenant_id,user_id,owner_auth_source) VALUES ('s',41,'user','web')",
		"INSERT INTO messages (id,request_id,session_id,role,content,is_completed) " +
			"VALUES " +
			"('m','r','s','assistant','never-copy',true),('u','r','s','user','secret'," +
			"true),('i','r','s','assistant','pending',false)",
		"INSERT INTO knowledge_bases " +
			"(id,name,tenant_id,embedding_model_id,summary_model_id) VALUES " +
			"('kb','kb',41,'e','s')",
	} {
		require.NoError(t, db.Exec(stmt).Error)
	}
	store := repo.New(db)
	svc := New(Dependencies{Store: store, Collector: NewCollector(store)})
	return svc, db, Actor{Tenant: 41, User: "user", Role: types.TenantRoleAdmin}
}

func TestConsentReceiptAndWithdrawal(t *testing.T) {
	s, db, a := qualityFixture(t)
	ctx := context.Background()
	states, err := s.Feedback(ctx, a, "s", []string{"m"})
	require.NoError(t, err)
	require.Zero(t, states[0].Version)
	for _, id := range []string{"u", "missing", "i"} {
		_, err := s.Feedback(ctx, a, "s", []string{"m", id})
		require.ErrorIs(t, err, ErrMissing)
	}
	stranger := a
	stranger.User = "stranger"
	_, err = s.Feedback(ctx, stranger, "s", []string{"m"})
	require.ErrorIs(t, err, ErrMissing)
	w := Write{"request-1", 0}
	vote := Vote{Vote: "down", Reasons: []string{"outdated"}}
	r, err := s.SetFeedback(ctx, a, w, "s", "m", &vote)
	require.NoError(t, err)
	retry, err := s.SetFeedback(ctx, a, w, "s", "m", &vote)
	require.NoError(t, err)
	require.Equal(t, r, retry)
	var n int64
	require.NoError(t, db.Model(&repo.Case{}).Count(&n).Error)
	require.Zero(t, n)
	vote.Share = Share{Enabled: true, Question: "出差住宿上限 🏠", Target: "kb"}
	_, err = s.SetFeedback(ctx, a, w, "s", "m", &vote)
	require.ErrorIs(t, err, ErrConflict)
	_, err = s.SetFeedback(ctx, a, Write{"2", 0}, "s", "m", &vote)
	require.ErrorIs(t, err, ErrStale)
	r, err = s.SetFeedback(ctx, a, Write{"3", 1}, "s", "m", &vote)
	require.NoError(t, err)
	require.Equal(t, 2, r.Version)
	cases, err := s.Cases(ctx, a, Filter{KB: "kb"})
	require.NoError(t, err)
	require.Len(t, cases.Rows, 1)
	id := cases.Rows[0].ID
	detail, err := s.Case(ctx, a, id, false)
	require.NoError(t, err)
	require.Contains(t, string(data(detail)), vote.Share.Question)
	require.NotContains(t, string(data(detail)), "never-copy")
	_, err = s.SetFeedback(ctx, a, Write{"delete", 2}, "s", "m", nil)
	require.NoError(t, err)
	_, err = s.Case(ctx, a, id, false)
	require.ErrorIs(t, err, ErrMissing)
	var src repo.Source
	require.NoError(t, db.Take(&src).Error)
	require.Empty(t, src.Submission)
	require.Empty(t, src.SharedProjection)
	require.NotNil(t, src.RevokedAt)
	second, err := s.SetFeedback(ctx, a, Write{"delete-again", 3}, "s", "m", nil)
	require.NoError(t, err)
	require.Equal(t, 3, second.Version)
	require.NoError(t, sweepExpired(db, time.Now().UTC().Add(100*day)))
}

func TestProjectTraceAndEraseDeletedMessage(t *testing.T) {
	s, db, a := qualityFixture(t)
	ctx := context.Background()
	_, err := s.SetSampling(ctx, a, Write{"optin", 0}, Sampling{"summary"})
	require.NoError(t, err)
	q := s.deps.Collector
	tr, r := trace.Start(ctx, TraceKey(a.Tenant), false, false)
	tr = trace.Begin(tr, "quick", "not-persisted")
	trace.Scope(tr, "kb", []string{"kb"}, 1)
	capture := &Capture{
		collector: q,
		recorder:  r,
		row:       repo.Trace{Row: repo.NewRow(41), Source: "web", ActorKey: a.key(), SessionID: "s", MessageID: "m"},
	}
	capture.Finish("completed")
	capture.Finish("failed")
	require.Len(t, q.q, 1)
	b := <-q.q
	require.NotContains(t, string(b.row.Summary), "not-persisted")
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error { return persistTrace(tx, &b) }))
	p, err := s.PreviewShare(ctx, a, "s", "m")
	require.NoError(t, err)
	require.True(t, p.Available)
	v := Vote{Vote: "down", Share: Share{Enabled: true, Question: "我要分享的", Include: true, ScopeHash: p.ScopeHash}}
	_, err = s.SetFeedback(ctx, a, Write{"1", 0}, "s", "m", &v)
	require.NoError(t, err)
	var c repo.Case
	require.NoError(t, db.Take(&c).Error)
	detail, err := s.Case(ctx, a, c.ID, true)
	require.NoError(t, err)
	require.NotContains(t, string(data(detail)), "query_fingerprint")
	require.NotEmpty(t, detail.Sources[0].Projection)
	require.NoError(t, db.Exec("UPDATE messages SET deleted_at=CURRENT_TIMESTAMP WHERE id='m'").Error)
	_, err = s.Case(ctx, a, c.ID, true)
	require.ErrorIs(t, err, ErrMissing)
	require.NoError(t, sweepExpired(db, time.Now().UTC()))
	var n int64
	require.NoError(t, db.Model(&repo.Trace{}).Count(&n).Error)
	require.Zero(t, n)
}

func TestResumeDoesNotShareMoreThanThePreview(t *testing.T) {
	s, db, a := qualityFixture(t)
	ctx := context.Background()
	_, err := s.SetSampling(ctx, a, Write{"sample", 0}, Sampling{"sampled"})
	require.NoError(t, err)
	q := s.deps.Collector
	add := func(detail bool) {
		c, r := trace.Start(ctx, TraceKey(a.Tenant), detail, false)
		c = trace.Begin(c, "agent_tool", "secret")
		trace.Scope(c, "kb", []string{"kb"}, 1)
		trace.Record(c, trace.Stage{Kind: "vector", Input: 1, Output: 1}, 1, func(int) trace.Node {
			return trace.Node{Score: trace.Score(.81), Out: 1}
		}, nil)
		h := Capture{
			collector: q,
			recorder:  r,
			row: repo.Trace{
				Row:       repo.NewRow(a.Tenant),
				Source:    "web",
				ActorKey:  a.key(),
				SessionID: "s",
				MessageID: "m",
			},
		}
		h.Finish("completed")
		q.flush(ctx, <-q.q)
	}
	add(true)
	initial, projection, err := previewFor(db, a, "s", "m")
	require.NoError(t, err)
	require.Equal(t, "detail", initial.Coverage)
	require.Contains(t, string(projection), "0.81")
	add(false)
	mixed, projection, err := previewFor(db, a, "s", "m")
	require.NoError(t, err)
	require.Equal(t, "summary", mixed.Coverage)
	require.NotContains(t, string(projection), "nodes")
	require.NotContains(t, string(projection), "0.81")
	require.NotEqual(t, initial.ScopeHash, mixed.ScopeHash)
}

// With no drain, the producer must stop at the queue limit without doing I/O.
// Losing the diagnostic store later must not affect an already completed answer.
func TestCollectorDropsWithoutBlockingAndRecovers(t *testing.T) {
	s, db, a := qualityFixture(t)
	ctx := t.Context()
	_, err := s.SetSampling(ctx, a, Write{"start", 0}, Sampling{"summary"})
	require.NoError(t, err)
	c := s.deps.Collector
	finish := func() {
		call, rec := trace.Start(ctx, TraceKey(a.Tenant), false, false)
		call = trace.Begin(call, "quick", "用户提问")
		trace.Scope(call, "kb", []string{"kb"}, 1)
		trace.Record(call, trace.Stage{Kind: "embedding", Elapsed: 200}, 0, nil, nil)
		h := Capture{collector: c, recorder: rec, row: repo.Trace{
			Row: repo.NewRow(a.Tenant), Source: "web", ActorKey: a.key(), SessionID: "s", MessageID: "m",
		}}
		h.Finish("completed")
	}
	for range cap(c.q) + 1 {
		finish()
	}
	require.Len(t, c.q, cap(c.q))
	require.EqualValues(t, 1, c.Dropped())
	cancelled, stop := context.WithCancel(ctx)
	stop()
	c.flush(cancelled, <-c.q)
	require.EqualValues(t, 9, c.Dropped())
	require.EqualValues(t, 8, c.window.failed)
	for len(c.q) > 0 {
		c.flush(ctx, <-c.q)
	}
	require.Zero(t, c.queued.Load())
	require.EqualValues(t, cap(c.q)-8, c.window.stored)
	key := stageLabel{"quick", "embedding", "ok"}
	require.EqualValues(t, cap(c.q)-8, c.window.stages[key].timed)
	c.emit()
	require.Nil(t, c.window.stages)
	require.EqualValues(t, 9, c.window.previousDrops)
	var answer string
	require.NoError(t, db.Raw("SELECT content FROM messages WHERE id='m'").Scan(&answer).Error)
	require.Equal(t, "never-copy", answer)
}

// The sweep selected N before a new share committed N+1.
func TestExpirationDoesNotRevokeANewerShare(t *testing.T) {
	s, db, a := qualityFixture(t)
	ctx := t.Context()
	v := Vote{Vote: "down", Share: Share{Enabled: true, Target: "kb", Question: "报销时限"}}
	first, err := s.SetFeedback(ctx, a, Write{"first", 0}, "s", "m", &v)
	require.NoError(t, err)
	var expired repo.Feedback
	require.NoError(t, db.Take(&expired).Error)
	v.Share.Question = "报销的最新时限"
	_, err = s.SetFeedback(ctx, a, Write{"second", first.Version}, "s", "m", &v)
	require.NoError(t, err)
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error { return expireFeedback(tx, expired) }))
	inbox, err := s.Cases(ctx, a, Filter{KB: "kb"})
	require.NoError(t, err)
	require.Len(t, inbox.Rows, 1)
	var src repo.Source
	require.NoError(t, db.Where("revoked_at IS NULL").Take(&src).Error)
	require.Equal(t, first.Version+1, src.FeedbackVersion)
}
