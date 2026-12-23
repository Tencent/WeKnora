package quality

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/application/repository"

	repo "github.com/Tencent/WeKnora/internal/application/repository/quality"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type conditionalEditor struct {
	interfaces.ChunkService
	calls       int
	writeCtx    context.Context
	id, content string
	expected    int
}

func (e *conditionalEditor) UpdateDocumentChunk(
	ctx context.Context, id string, content *string, _ *bool, expected *int,
) (*types.Chunk, error) {
	e.calls++
	e.writeCtx = ctx
	e.id, e.content, e.expected = id, *content, *expected
	return &types.Chunk{ID: id}, nil
}

func TestApplyRequiresLiveApprovalAndDoesNotReplayDomainWrite(t *testing.T) {
	t.Setenv("WEKNORA_QUALITY_APPLY", "41")
	ctx := t.Context()
	s, db, a := qualityFixture(t)
	editor := &conditionalEditor{}
	s.deps.Chunks = editor
	share := Share{Enabled: true, Target: "kb", Question: "驻场一周的报销标准是什么？"}
	_, err := s.SetFeedback(ctx, a, Write{"share", 0}, "s", "m", &Vote{Vote: "down", Share: share})
	require.NoError(t, err)
	cases, err := s.Cases(ctx, a, Filter{KB: "kb"})
	require.NoError(t, err)
	require.Len(t, cases.Rows, 1)
	c := cases.Rows[0]
	require.NoError(t, repo.ByID(db.Model(&repo.Case{}), a.Tenant, c.ID).
		Updates(map[string]any{"status": "fixing", "assignee_id": a.User}).Error)
	const insert = `INSERT INTO chunks
 (id, tenant_id, knowledge_base_id, knowledge_id, content, chunk_type, index_status, is_enabled,
  content_revision, chunk_index, start_at, end_at)
 VALUES (?,41,'kb','doc',?,'text','ready',true,3,0,0,8)`
	require.NoError(t, db.Exec(insert, "target", "上限 300 元。").Error)
	require.NoError(t, db.Exec(insert, "source", "驻场上限 200 元。").Error)
	current, err := targetAt(db, c, "chunk", "target")
	require.NoError(t, err)
	require.True(t, current.Ready)
	rev := 3
	draft := Proposal{Original: "300", Text: "200", Evidence: []Anchor{{
		Document: "doc", Chunk: "source", Revision: &rev, QuoteHash: quoteHash("驻场上限 200 元。"),
	}}}
	s.deps.KBs = kbStub{}
	var src repo.Source
	require.NoError(t, db.Where("case_id=?", c.ID).Take(&src).Error)
	test, err := s.SaveTest(ctx, a, Write{"approve-test", 0}, "", TestInput{
		Case: c.ID, Source: src.ID, Spec: Spec{
			Question: share.Question, Scope: Scope{KBs: []string{"kb"}}, Cohort: "incident",
			Severity: "normal", Expect: Expectation{Behavior: "clarify"},
		},
	})
	require.NoError(t, err)
	rep := repo.Repair{
		Row: repo.NewRow(a.Tenant), CaseID: c.ID, Kind: "chunk", TargetRef: "target",
		State: "draft", BaseRev: current.Revision, Draft: data(draft),
		RequiredTests: data([]Member{{ID: test.ID, Rev: test.Version, Required: true}}),
	}
	require.NoError(t, db.Create(&rep).Error)
	req := ApplyRequest{Revision: current.Revision}
	_, err = s.Apply(ctx, a, Write{"apply", 1}, rep.ID, req)
	require.ErrorIs(t, err, ErrDenied)
	receipt, err := s.TransitionRepair(
		ctx,
		a,
		Write{"approve", 1},
		rep.ID,
		Approval{To: "reviewed", Revision: current.Revision},
	)
	require.NoError(t, err)
	write := Write{"apply", receipt.Version}
	// Concurrent source or target edits must invalidate a previously approved change.
	for _, id := range []string{"source", "target"} {
		require.NoError(t, db.Exec("UPDATE chunks SET content_revision=4 WHERE id=?", id).Error)
		_, err = s.Apply(ctx, a, write, rep.ID, req)
		require.ErrorIs(t, err, ErrStale)
		require.Zero(t, editor.calls)
		require.NoError(t, db.Exec("UPDATE chunks SET content_revision=3 WHERE id=?", id).Error)
	}
	first, err := s.Apply(ctx, a, write, rep.ID, req)
	require.NoError(t, err)
	again, err := s.Apply(ctx, a, write, rep.ID, req)
	require.NoError(t, err)
	require.Equal(t, first, again)
	require.Equal(t, 1, editor.calls)
	require.Equal(t, "target", editor.id)
	require.Equal(t, "上限 200 元。", editor.content)
	require.Equal(t, rev, editor.expected)
	// Resume from the reservation at the actual domain write boundary.
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error { return repo.CheckEdit(editor.writeCtx, tx) }))
	writeChunk := func() error {
		return repository.NewChunkRepository(db).SaveChunkRevision(editor.writeCtx, &types.Chunk{
			ID: "target", TenantID: 41, Content: editor.content, ContentRevision: 4,
		}, &types.ChunkRevision{}, 3)
	}
	require.NoError(t, db.Exec("UPDATE chunks SET content_revision=4 WHERE id='source'").Error)
	require.ErrorIs(t, writeChunk(), ErrStale)
	require.NoError(t, db.Exec("UPDATE chunks SET content_revision=3 WHERE id='source'").Error)
	_, err = s.SetFeedback(ctx, a, Write{"withdraw", 1}, "s", "m", nil)
	require.NoError(t, err)
	require.ErrorIs(t, writeChunk(), ErrStale)
	require.ErrorIs(t, repository.NewWikiPageRepository(db).UpdateWithRevision(
		editor.writeCtx, &types.WikiPage{ID: "target", TenantID: a.Tenant}, nil), ErrStale)
	var actual string
	require.NoError(t, db.Raw("SELECT content FROM chunks WHERE id='target'").Scan(&actual).Error)
	require.Equal(t, "上限 300 元。", actual)
}
