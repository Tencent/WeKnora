package chatpipeline

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/retrieval"
	"github.com/Tencent/WeKnora/internal/retrieval/trace"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

func quickTraceTurn() *types.ChatManage {
	const query = "出差住宿上限是多少？"
	return &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			TenantID: 41, SessionID: "s", MaxRounds: 3, Query: query, EmbeddingTopK: 5,
			SearchTargets: types.SearchTargets{
				{Type: types.SearchTargetTypeKnowledgeBase, TenantID: 41, KnowledgeBaseID: "kb"},
			},
		},
		PipelineState: types.PipelineState{RewriteQuery: query},
	}
}

func runQuickSearchTrace(t *testing.T, cm *types.ChatManage, graph interfaces.RetrieveGraphRepository) trace.Snapshot {
	t.Helper()
	ctx := types.WithCaller(t.Context(), types.Caller{TenantID: 41, UserID: "user"})
	ctx, recorder := trace.Start(ctx, []byte("test"), true, false)
	ctx = trace.Begin(ctx, retrieval.Quick, cm.Query)
	kb := &imageQuerySearchKBService{
		kbs:     map[string]*types.KnowledgeBase{"kb": imageSearchKB("kb")},
		keys:    map[string]string{"kb": "model"},
		results: []*types.SearchResult{{ID: "hit", KnowledgeBaseID: "kb", KnowledgeID: "doc"}},
	}
	search := &PluginSearchParallel{
		searchPlugin:       &PluginSearch{knowledgeBaseService: kb},
		searchEntityPlugin: &PluginSearchEntity{graphRepo: graph},
	}
	continued := false
	require.Nil(t, search.OnEvent(ctx, types.CHUNK_SEARCH_PARALLEL, cm, func() *PluginError {
		continued = true
		return nil
	}))
	require.True(t, continued)
	require.Len(t, cm.SearchResult, 1)
	require.Equal(t, "hit", cm.SearchResult[0].ID)
	snap, ok := recorder.Seal()
	require.True(t, ok)
	require.Len(t, snap.Calls, 1)
	require.Equal(t, "kb", snap.SingleKB)
	return snap
}

func TestQuickSearchTracePrivateInputs(t *testing.T) {
	for _, field := range []string{"image description", "quote"} {
		t.Run(field, func(t *testing.T) {
			cm := quickTraceTurn()
			if field == "quote" {
				cm.QuotedContext = "quoted message"
			} else {
				cm.ImageDescription = "uploaded image"
			}
			require.True(t, runQuickSearchTrace(t, cm, nil).Personalized)
		})
	}
}

func TestQuickSearchTracePersonalization(t *testing.T) {
	// Search must recognize context already loaded before tracing, even when
	// individual search branches only receive a subset of the turn state.
	for _, tc := range []struct {
		name     string
		messages []*types.Message
		prompt   string
		private  bool
	}{
		{name: "first turn"},
		{name: "history", private: true, messages: []*types.Message{
			{RequestID: "previous", Role: "user", Content: "我下周去上海出差。"},
			{RequestID: "previous", Role: "assistant", Content: "请提前申请出差。"},
		}},
		{name: "memory", private: true, prompt: types.WrapMemoryForPrompt("回答请直接给结论", "")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events := NewEventManager()
			NewPluginLoadHistory(events, &recentMessagesStub{messages: tc.messages}, nil)
			NewPluginMemoryRecall(events, &stubMemoryService{recall: interfaces.MemoryRecall{Prompt: tc.prompt}})
			cm := quickTraceTurn()
			require.Nil(t, events.Trigger(t.Context(), types.LOAD_HISTORY, cm))
			require.Nil(t, events.Trigger(t.Context(), types.MEMORY_RECALL, cm))
			require.True(t, cm.HistoryLoaded)
			require.Equal(t, len(tc.messages) > 0, len(cm.History) > 0)
			require.Equal(t, tc.prompt, cm.MemoryPrompt)
			snap := runQuickSearchTrace(t, cm, nil)
			require.Equal(t, tc.private, snap.Personalized)
		})
	}
}

type traceGraphStore struct {
	interfaces.RetrieveGraphRepository
	err   error
	calls int
}

func (g *traceGraphStore) SearchNode(context.Context, types.NameSpace, []string) (*types.GraphData, error) {
	g.calls++
	return nil, g.err
}

func TestQuickSearchTraceGraphOutcome(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		status string
	}{
		{name: "empty graph", status: "ok"},
		{name: "timeout", err: context.DeadlineExceeded, status: "degraded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			graph := &traceGraphStore{err: tc.err}
			cm := quickTraceTurn()
			cm.Entity = []string{"上海"}
			cm.EntityKBIDs = []string{"kb"}
			snap := runQuickSearchTrace(t, cm, graph)
			require.Equal(t, 1, graph.calls)
			require.Equal(t, tc.err != nil, snap.Partial)
			var statuses []string
			for _, stage := range snap.Calls[0].Stages {
				if stage.Kind == "graph" {
					statuses = append(statuses, stage.Status)
				}
			}
			require.Equal(t, []string{tc.status}, statuses)
		})
	}
}
