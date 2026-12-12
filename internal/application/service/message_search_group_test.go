package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

func TestGroupByRequestIDKeepsSessionsApart(t *testing.T) {
	items := []*types.MessageSearchResultItem{
		{MessageWithSession: types.MessageWithSession{Message: types.Message{
			ID: "p-u", SessionID: "parent", RequestID: "req", Role: "user", Content: "q-parent",
		}}},
		{MessageWithSession: types.MessageWithSession{Message: types.Message{
			ID: "f-u", SessionID: "fork", RequestID: "req", Role: "user", Content: "q-fork",
		}}},
	}

	got := groupByRequestID(items)

	require.Len(t, got, 2)
	bySession := map[string]string{}
	for _, g := range got {
		bySession[g.SessionID] = g.QueryContent
	}
	require.Equal(t, "q-parent", bySession["parent"])
	require.Equal(t, "q-fork", bySession["fork"])
}

type partnerLookupRepo struct {
	interfaces.MessageRepository
	calls    []partnerLookupCall
	messages map[string][]*types.MessageWithSession
}

type partnerLookupCall struct {
	sessionID  string
	requestIDs []string
}

func (r *partnerLookupRepo) GetMessagesByRequestIDs(
	_ context.Context, sessionID string, requestIDs []string,
) ([]*types.MessageWithSession, error) {
	copied := append([]string(nil), requestIDs...)
	r.calls = append(r.calls, partnerLookupCall{sessionID: sessionID, requestIDs: copied})
	return r.messages[sessionID], nil
}

func TestAuthorizedSearchPairsQueriesEachSessionSeparately(t *testing.T) {
	repo := &partnerLookupRepo{}
	svc := &messageService{messageRepo: repo}
	items := []*types.MessageSearchResultItem{
		{MessageWithSession: types.MessageWithSession{Message: types.Message{
			ID: "p-u", SessionID: "parent", RequestID: "req", Role: "user",
		}}},
		{MessageWithSession: types.MessageWithSession{Message: types.Message{
			ID: "f-u", SessionID: "fork", RequestID: "req", Role: "user",
		}}},
	}

	got, err := svc.authorizedSearchPairs(context.Background(), items)

	require.NoError(t, err)
	require.Empty(t, got)
	require.Len(t, repo.calls, 2)
	bySession := map[string][]string{}
	for _, call := range repo.calls {
		bySession[call.sessionID] = call.requestIDs
	}
	require.Equal(t, []string{"req"}, bySession["parent"])
	require.Equal(t, []string{"req"}, bySession["fork"])
}

type historySearchChecker map[types.ToolDocumentSource]bool

func (c historySearchChecker) Check(_ context.Context, kb, id string) (bool, error) {
	return c[types.ToolDocumentSource{KnowledgeBaseID: kb, KnowledgeID: id}], nil
}

func TestAuthorizedSearchPairsRechecksAllContributingAnswers(t *testing.T) {
	source := types.ToolDocumentSource{KnowledgeBaseID: "kb", KnowledgeID: "doc"}
	checker := historySearchChecker{source: true}
	question := types.MessageWithSession{Message: types.Message{
		ID: "q", SessionID: "session", RequestID: "pair", Role: "user", Content: "fixture question",
	}}
	answer := types.MessageWithSession{Message: types.Message{
		ID: "a", SessionID: "session", RequestID: "pair",
		Role: "assistant", IsCompleted: true, Content: "fixture answer",
		ExecutionContext: types.MessageExecutionContext{DocumentProvenance: &types.MessageDocumentProvenance{
			Version: types.MessageDocumentSourceVersion, Sources: []types.ToolDocumentSource{source},
		}},
	}}
	repo := &partnerLookupRepo{messages: map[string][]*types.MessageWithSession{"session": {&question, &answer}}}
	svc := &messageService{messageRepo: repo, documentACL: checker}
	match := []*types.MessageSearchResultItem{{MessageWithSession: question, MatchType: "keyword"}}
	got, err := svc.authorizedSearchPairs(t.Context(), match)
	require.NoError(t, err)
	require.Len(t, got, 2)
	require.Equal(t, []types.ToolDocumentSource{source}, groupByRequestID(got)[0].DocumentSources)
	checker[source] = false
	got, err = svc.authorizedSearchPairs(t.Context(), match)
	require.NoError(t, err)
	require.Empty(t, got)

	checker[source] = true
	unknown := answer
	unknown.ID = "other"
	unknown.ExecutionContext = types.MessageExecutionContext{}
	repo.messages["session"] = append(repo.messages["session"], &unknown)
	got, err = svc.authorizedSearchPairs(t.Context(), match)
	require.NoError(t, err)
	require.Empty(t, got)
}

type historyVectorSearchRepo struct {
	partnerLookupRepo
	indexed []*types.MessageWithSession
}

func (r *historyVectorSearchRepo) GetMessagesByKnowledgeIDs(
	context.Context,
	[]string,
) ([]*types.MessageWithSession, error) {
	return r.indexed, nil
}

func (r *historyVectorSearchRepo) OwnedSessionIDs(context.Context, uint64, string, []string) (map[string]bool, error) {
	return map[string]bool{"session": true}, nil
}

type historyVectorSearchKB struct {
	*historyClearKBService
}

func (s historyVectorSearchKB) HybridSearch(
	context.Context,
	string,
	types.SearchParams,
) ([]*types.SearchResult, error) {
	return []*types.SearchResult{
		{KnowledgeBaseID: "history", KnowledgeID: "indexed-old", Content: "stale content", Score: 1},
		{KnowledgeBaseID: "history", KnowledgeID: "indexed-current", Content: "different cached content", Score: 0.8},
	}, nil
}

type historyCaptureReranker struct {
	scoredReranker
	passages []string
	onCall   func()
}

func (r *historyCaptureReranker) Rerank(
	ctx context.Context,
	query string,
	passages []string,
) ([]rerank.RankResult, error) {
	r.passages = append(r.passages, passages...)
	r.onCall()
	return r.scoredReranker.Rerank(ctx, query, passages)
}

func TestHistoryVectorRerankUsesVerifiedMessageAndRechecksResponse(t *testing.T) {
	ctx, svc, tenants, _ := historyClearFixture(t, 0)
	ctx = context.WithValue(ctx, types.UserIDContextKey, "owner")
	tenants.tenant.RetrievalConfig = &types.RetrievalConfig{RerankModelID: "fixture-reranker"}
	granted := types.ToolDocumentSource{KnowledgeBaseID: "kb", KnowledgeID: "current"}
	denied := types.ToolDocumentSource{KnowledgeBaseID: "kb", KnowledgeID: "old"}
	makeAnswer := func(id, content string, source types.ToolDocumentSource) *types.MessageWithSession {
		return &types.MessageWithSession{Message: types.Message{
			ID: id, SessionID: "session", RequestID: id, Role: "assistant", Content: content,
			IsCompleted: true, KnowledgeID: "indexed-" + id,
			ExecutionContext: types.MessageExecutionContext{DocumentProvenance: &types.MessageDocumentProvenance{
				Version: types.MessageDocumentSourceVersion, Sources: []types.ToolDocumentSource{source},
			}},
		}}
	}
	approved := makeAnswer("current", "authorized current message", granted)
	revoked := makeAnswer("old", "document denied", denied)
	rows := []*types.MessageWithSession{approved, revoked}
	svc.messageRepo = &historyVectorSearchRepo{
		partnerLookupRepo: partnerLookupRepo{messages: map[string][]*types.MessageWithSession{"session": rows}},
		indexed:           rows,
	}
	svc.kbService = historyVectorSearchKB{svc.kbService.(*historyClearKBService)}
	checker := historySearchChecker{granted: true}
	svc.documentACL = checker
	capture := &historyCaptureReranker{
		scoredReranker: scoredReranker{scores: []float64{0.95}},
		onCall:         func() { checker[granted] = false },
	}
	svc.modelService = &rerankModelService{reranker: capture}

	result, err := svc.SearchMessages(
		ctx,
		&types.MessageSearchParams{Query: "fixture", Mode: types.MessageSearchModeVector},
	)
	require.NoError(t, err)
	require.Equal(t, []string{"authorized current message"}, capture.passages)
	require.Empty(t, result.Items)
}
