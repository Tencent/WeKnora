package quality

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/application/repository"
	repo "github.com/Tencent/WeKnora/internal/application/repository/quality"
	"github.com/Tencent/WeKnora/internal/retrieval"
	"github.com/Tencent/WeKnora/internal/retrieval/trace"
	"github.com/Tencent/WeKnora/internal/types"
)

// Force a sampled capture independently of the session's sampling bucket.
func sampledAnswerTrace(t *testing.T, s *Service, a Actor, profile string) (context.Context, *Capture) {
	t.Helper()
	ctx, recorder := trace.Start(t.Context(), TraceKey(a.Tenant), true, false)
	ctx = trace.Begin(ctx, profile, "出差住宿上限是多少？")
	trace.Scope(ctx, "kb", []string{"kb"}, 1)
	trace.Mark(ctx, "embedding", "ok", 1, 1)
	return ctx, &Capture{
		collector: s.deps.Collector,
		recorder:  recorder,
		row: repo.Trace{
			Row: repo.NewRow(a.Tenant), Source: "web", ActorKey: a.key(), SessionID: "s", MessageID: "m",
		},
	}
}

func flushAnswerTrace(t *testing.T, s *Service) {
	t.Helper()
	c := s.deps.Collector
	require.Len(t, c.q, 1)
	stored := c.window.stored
	c.flush(t.Context(), <-c.q)
	require.Equal(t, stored+1, c.window.stored)
}

func editableTraceChunk(t *testing.T, s *Service, a Actor) (*types.Chunk, func()) {
	t.Helper()
	ctx := t.Context()
	db := s.deps.Store.DB(ctx)
	_, err := s.SetSampling(ctx, a, Write{"sample", 0}, Sampling{"sampled"})
	require.NoError(t, err)
	doc := &types.Knowledge{
		TenantID: a.Tenant, KnowledgeBaseID: "kb", Type: "file", Title: "差旅报销细则.pdf",
		Source: "web", ParseStatus: types.ParseStatusCompleted,
	}
	require.NoError(t, repository.NewKnowledgeRepository(db).CreateKnowledge(ctx, doc))
	chunks := repository.NewChunkRepository(db)
	chunk := &types.Chunk{
		ID: uuid.NewString(), TenantID: a.Tenant, KnowledgeBaseID: "kb", KnowledgeID: doc.ID,
		ChunkType: types.ChunkTypeText, IsEnabled: true, Content: "住宿上限 300 元。",
	}
	require.NoError(t, chunks.CreateChunks(ctx, []*types.Chunk{chunk}))
	require.Zero(t, chunk.ContentRevision)
	return chunk, func() {
		t.Helper()
		chunk.SourceContent = chunk.Content
		chunk.Content = "住宿上限 400 元。"
		chunk.ContentRevision = 1
		require.NoError(t, chunks.SaveChunkRevision(ctx, chunk, &types.ChunkRevision{
			ID: uuid.NewString(), TenantID: a.Tenant, KnowledgeBaseID: "kb", KnowledgeID: doc.ID,
			ChunkID: chunk.ID, Revision: 1, Content: chunk.Content, IsEnabled: true, EditorID: a.User,
		}, 0))
	}
}

func TestFirstChunkEditInvalidatesSharedTrace(t *testing.T) {
	s, _, a := qualityFixture(t)
	ctx := t.Context()
	chunk, edit := editableTraceChunk(t, s, a)
	call, capture := sampledAnswerTrace(t, s, a, retrieval.Quick)
	// Index candidates have no revision until the chunk is materialized.
	indexHit := retrieval.IndexNode(&types.IndexWithScore{
		ChunkID: chunk.ID, KnowledgeID: chunk.KnowledgeID, KnowledgeBaseID: "kb",
	})
	indexHit.Out = 1
	for _, kind := range []string{"vector", "keyword_refill"} {
		trace.Record(call, trace.Stage{Kind: kind, Output: 1}, 1, func(int) trace.Node { return indexHit }, nil)
	}
	retrieval.Rows(call, "materialize", []*types.SearchResult{{
		ID: chunk.ID, KnowledgeID: chunk.KnowledgeID, KnowledgeBaseID: "kb", ContentRevision: chunk.ContentRevision,
	}})
	capture.Finish("completed")
	flushAnswerTrace(t, s)

	preview, err := s.PreviewShare(ctx, a, "s", "m")
	require.NoError(t, err)
	require.True(t, preview.Available)
	require.Equal(t, "detail", preview.Coverage)
	vote := &Vote{Vote: "down", Share: Share{
		Enabled: true, Question: "出差住宿标准", Target: "kb", Include: true, ScopeHash: preview.ScopeHash,
	}}
	feedback, err := s.SetFeedback(ctx, a, Write{"share", 0}, "s", "m", vote)
	require.NoError(t, err)
	inbox, err := s.Cases(ctx, a, Filter{KB: "kb"})
	require.NoError(t, err)
	require.Len(t, inbox.Rows, 1)
	evidence := func() Submission {
		t.Helper()
		detail, err := s.Case(ctx, a, inbox.Rows[0].ID, true)
		require.NoError(t, err)
		require.Len(t, detail.Sources, 1)
		return detail.Sources[0]
	}
	before := evidence()
	require.Equal(t, "detail", before.State)
	require.Contains(t, string(before.Projection), chunk.ID)
	require.Contains(t, string(before.Projection), `"revision":0`)

	edit()
	after := evidence()
	require.Equal(t, "redacted", after.State)
	require.Empty(t, after.Projection)
	preview, err = s.PreviewShare(ctx, a, "s", "m")
	require.NoError(t, err)
	require.False(t, preview.Available)
	_, err = s.SetFeedback(ctx, a, Write{"reshare", feedback.Version}, "s", "m", vote)
	require.ErrorIs(t, err, ErrConflict)
}

func TestFirstChunkEditHidesLegacyGraphCandidate(t *testing.T) {
	s, _, a := qualityFixture(t)
	chunk, edit := editableTraceChunk(t, s, a)
	call, capture := sampledAnswerTrace(t, s, a, retrieval.Quick)
	// A rejected graph hit never reaches the final stage. Old captures
	// omitted its zero revision even though the passage had been loaded.
	hit := trace.Evidence{KB: "kb", Document: chunk.KnowledgeID, Chunk: chunk.ID, Kind: "text"}
	trace.Record(call, trace.Stage{Kind: "graph", Input: 1, Output: 1}, 1, func(int) trace.Node {
		return trace.Node{Evidence: hit, Out: 1}
	}, nil)
	trace.Record(call, trace.Stage{Kind: "rerank_select", Input: 1}, 1, func(int) trace.Node {
		return trace.Node{Evidence: hit, In: 1, Reason: "rerank_rejected"}
	}, nil)
	capture.Finish("completed")
	flushAnswerTrace(t, s)
	edit()
	preview, err := s.PreviewShare(t.Context(), a, "s", "m")
	require.NoError(t, err)
	require.False(t, preview.Available)
}

func TestTraceSweepDuringResume(t *testing.T) {
	for _, tc := range []struct {
		name        string
		private     bool
		expired     bool
		wrongPrompt bool
	}{
		{name: "complete chain"},
		{name: "private first segment", private: true},
		{name: "expired first segment", expired: true},
		{name: "unrelated prompt", wrongPrompt: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db, a := qualityFixture(t)
			ctx := t.Context()
			_, err := s.SetSampling(ctx, a, Write{"sample", 0}, Sampling{"sampled"})
			require.NoError(t, err)
			require.NoError(t, db.Exec("UPDATE messages SET is_completed=false,run_state=? WHERE id='m'",
				types.MessageRunStateAwaitingInput).Error)
			prompt := uuid.NewString()
			call, first := sampledAnswerTrace(t, s, a, retrieval.AgentTool)
			if tc.private {
				trace.Personal(call)
			}
			first.Suspend(prompt)
			flushAnswerTrace(t, s)

			// The answer is still being generated after the prompt has been cleared.
			require.NoError(t, db.Exec("UPDATE messages SET run_state='' WHERE id='m'").Error)
			_, last := sampledAnswerTrace(t, s, a, retrieval.AgentTool)
			if tc.wrongPrompt {
				prompt = uuid.NewString()
			}
			last.Resume(prompt)
			now := time.Now().UTC()
			if tc.expired {
				now = now.Add(8 * day)
			}
			require.NoError(t, sweepExpired(db, now))
			var suspended []repo.Trace
			require.NoError(t, db.Where("status = ?", "suspended").Find(&suspended).Error)
			if tc.expired {
				require.Empty(t, suspended)
			} else {
				require.Len(t, suspended, 1)
			}
			_, err = s.PreviewShare(ctx, a, "s", "m")
			require.ErrorIs(t, err, ErrMissing)

			require.NoError(t, db.Exec("UPDATE messages SET is_completed=true WHERE id='m'").Error)
			preview, err := s.PreviewShare(ctx, a, "s", "m")
			require.NoError(t, err)
			require.False(t, preview.Available, "the final segment has not been stored yet")
			last.Finish("completed")
			flushAnswerTrace(t, s)
			preview, err = s.PreviewShare(ctx, a, "s", "m")
			require.NoError(t, err)
			if tc.private || tc.expired || tc.wrongPrompt {
				require.Equal(t, SharePreview{Coverage: "redacted"}, preview)
				return
			}
			require.True(t, preview.Available)
			require.Len(t, preview.traces, 2)
			require.Equal(t, suspended[0].ID, preview.traces[0])
		})
	}
}
