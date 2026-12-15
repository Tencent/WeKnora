package quality

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	repo "github.com/Tencent/WeKnora/internal/application/repository/quality"
	"github.com/Tencent/WeKnora/internal/retrieval"
	"github.com/Tencent/WeKnora/internal/retrieval/trace"
	"github.com/Tencent/WeKnora/internal/types"
)

func TestMixedScopeSkipsOnlyUnchangedPairs(t *testing.T) {
	s, _, a, r := runFixture(t, "retrieval")
	executeFixture(t, s, a, r)
	ctx := t.Context()
	m := []Member{}
	for _, explicit := range []bool{false, true} {
		spec := Spec{
			Question: "住宿标准", Scope: Scope{KBs: []string{"kb"}}, Cohort: "control", Severity: "normal",
			Expect: Expectation{
				Behavior: "answer", Evidence: EvidenceSet{All: []Group{{Any: []Anchor{{Document: "doc"}}}}},
			},
		}
		if explicit {
			spec.Scope.Documents = []string{"doc"}
			spec.Question += "按指定文档"
		}
		td, err := s.SaveTest(ctx, a, Write{Fingerprint(spec.Question), 0}, "", TestInput{Spec: spec})
		require.NoError(t, err)
		m = append(m, Member{ID: td.ID, Rev: 1, Required: explicit})
	}
	suite, err := s.SaveSuite(ctx, a, Write{"mixed", 0}, "", SuiteInput{KB: "kb", Name: "显式和全库", Members: m})
	require.NoError(t, err)
	threshold := .55
	s.deps.Tasks = &queueStub{}
	input := RunInput{
		Mode: "retrieval", Profile: "search_api", Suite: suite.ID, Revision: 1, Repeat: 1,
		Candidate: &Arm{Overrides: Overrides{VectorThreshold: &threshold}},
	}
	preview, err := s.PreviewRun(ctx, a, input)
	require.NoError(t, err)
	require.Equal(t, 4, preview.Planned)
	require.Equal(t, 2, preview.Executable)
	require.Equal(t, 1, preview.Unchanged)
	require.NotEmpty(t, preview.Candidate.Ignored[m[1].ID])
	run, err := s.StartRun(ctx, a, Write{"compare", 0}, input)
	require.NoError(t, err)
	q := s.deps.Tasks.(*queueStub)
	s.dispatch(ctx)
	require.Len(t, q.tasks, 1)
	require.NoError(t, s.Handle(ctx, q.tasks[0]))
	s.dispatch(ctx)
	prog, err := s.Run(ctx, a, run.ID)
	require.NoError(t, err)
	var out Summary
	require.NoError(t, json.Unmarshal(prog.Run.Report, &out))
	require.Zero(t, out.Failures)
	require.Equal(t, "succeeded", prog.Run.Status)
	require.Equal(t, "住宿标准按指定文档", prog.Questions[m[1].ID])
	require.Equal(t, "inconclusive", prog.Run.Verdict)
	require.Equal(t, 1, out.Comparable)
	require.Equal(t, 1, out.Unchanged)
	require.Equal(t, 2, out.Executed)
	require.Len(t, q.tasks, 1)
	for _, arm := range []string{"baseline", "candidate"} {
		require.Equal(t, 1, out.Metrics[arm+"@5"].N)
		require.Equal(t, 1, out.Arms[arm].N)
	}
	page, err := s.Items(ctx, a, run.ID, Filter{Test: m[1].ID, Repeat: 1})
	require.NoError(t, err)
	require.Len(t, page.Rows, 2)
	for _, item := range page.Rows {
		require.Equal(t, "no_effect", item.ErrorCode)
		require.Equal(t, "住宿标准按指定文档", item.Question)
	}
}

func TestManifestFastCheckAndFullReconciliation(t *testing.T) {
	s, db, a, _ := runFixture(t, "retrieval")
	ctx := t.Context()
	require.NoError(t, db.Exec(
		"INSERT INTO knowledges (id,tenant_id,knowledge_base_id,type,title,source,parse_status) "+
			"VALUES ('doc',41,'kb','file','规则','here','completed')").Error)
	require.NoError(t, db.Exec("INSERT INTO chunks (id,tenant_id,knowledge_base_id,knowledge_id,content,"+
		"chunk_type,index_status,is_enabled,chunk_index,start_at,end_at) "+
		"VALUES ('target',41,'kb','doc','中文','text','ready',true,0,0,2)").Error)

	m, err := s.corpus(ctx, a, "kb", "search_api", nil)
	require.NoError(t, err)
	require.NotEmpty(t, m.Revision)
	r := repo.Run{KBID: "kb", Mode: "retrieval", Profile: "search_api", Manifest: data(m)}
	check := func(full, want bool) {
		t.Helper()
		current, err := s.checkManifest(ctx, a, r, full)
		require.NoError(t, err)
		require.Equal(t, want, current)
	}
	check(false, true)
	check(true, true)
	require.NoError(t, db.Exec("UPDATE chunks SET content='changed' WHERE id='target'").Error)
	check(true, false) // final reconciliation catches even writes bypassing normal version tracking
	require.NoError(t, db.Exec("UPDATE chunks SET content_revision=1 WHERE id='target'").Error)
	check(false, false)
	m.Revision = ""
	r.Manifest = data(m)
	check(false, false)
}

type agentFixture struct{ fixtureRunner }

func (r *agentFixture) Defaults(ctx context.Context, profile string, cfg *types.RetrievalConfig) (Policy, error) {
	p, err := r.fixtureRunner.Defaults(ctx, profile, cfg)
	p.Limit = 10
	return p, err
}

func (r *agentFixture) Retrieve(ctx context.Context, p Plan) ([]*types.SearchResult, error) {
	ctx = trace.Begin(ctx, retrieval.AgentTool, p.Query)
	if p.Tool.Requested == "keyword" {
		p.Tool.Mode, p.Tool.Fallback = "semantic", "no_keyword_index"
	}
	rows := []*types.SearchResult{{ID: "a", KnowledgeID: "doc", KnowledgeBaseID: "kb"}}
	retrieval.ObserveScope(ctx, p.Targets, p.Effective)
	retrieval.Rows(ctx, "tool_output", rows)
	return rows, nil
}

func TestAgentRunFreezesParametersAndReportsFallback(t *testing.T) {
	s, _, a, first := runFixture(t, "retrieval")
	ctx := t.Context()
	executeFixture(t, s, a, first)
	s.deps.Runner = &agentFixture{}
	s.deps.Tasks = &queueStub{}
	progress, err := s.Run(ctx, a, first.ID)
	require.NoError(t, err)
	input := RunInput{
		Mode: "retrieval", Profile: "agent_tool", Suite: progress.Run.SuiteID, Revision: 1,
		Repeat: 1, Candidate: &Arm{Mode: "keyword", Limit: 3},
	}
	ignored := input
	ignored.Baseline = Arm{Mode: "semantic"}
	ignored.Candidate = &Arm{Mode: "semantic", Overrides: Overrides{KeywordThreshold: new(.25), RRFK: new(42)}}
	skip, err := s.PreviewRun(ctx, a, ignored)
	require.NoError(t, err)
	require.Zero(t, skip.Executable)
	require.Equal(t, 1, skip.Unchanged)
	preview, err := s.PreviewRun(ctx, a, input)
	require.NoError(t, err)
	require.Equal(t, 2, preview.Executable)
	run, err := s.StartRun(ctx, a, Write{"agent", 0}, input)
	require.NoError(t, err)
	s.dispatch(ctx)
	queue := s.deps.Tasks.(*queueStub)
	require.Len(t, queue.tasks, 1)
	require.NoError(t, s.Handle(ctx, queue.tasks[0]))
	s.dispatch(ctx)
	page, err := s.Items(ctx, a, run.ID, Filter{})
	require.NoError(t, err)
	require.Len(t, page.Rows, 2)
	for _, item := range page.Rows {
		var res Result
		require.NoError(t, json.Unmarshal(item.Result, &res))
		require.NotNil(t, res.Tool)
		if item.Arm == "candidate" {
			expected := ToolExecution{Requested: "keyword", Mode: "semantic", Limit: 3, Fallback: "no_keyword_index"}
			require.Equal(t, expected, *res.Tool)
		} else {
			require.Equal(t, "hybrid", res.Tool.Requested)
			require.Equal(t, 10, res.Tool.Limit)
		}
	}
	input.Profile = "quick"
	_, err = s.PreviewRun(ctx, a, input)
	require.ErrorIs(t, err, ErrInvalid)
}
