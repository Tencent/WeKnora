package session

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

func TestCreateSessionPersistsInitialKnowledgeBase(t *testing.T) {
	h := handlerWithApprovedDirs()
	h.knowledgebaseService = &resumeKBService{wikiFixerKBLookupStub: &wikiFixerKBLookupStub{
		kb: &types.KnowledgeBase{ID: "shared-kb", TenantID: 2},
	}}
	share := &wikiFixerKBShareStub{permission: types.OrgRoleViewer, isShared: true}
	h.kbShareService = &resumeKBShareService{wikiFixerKBShareStub: share}
	w := postSession(t, h, `{"initial_knowledge_base_id":"shared-kb"}`)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	require.Equal(t, "shared-kb", h.created.InitialKnowledgeBaseID)
	require.Nil(t, h.created.LastRequestState)
	require.Contains(t, w.Body.String(), `"initial_knowledge_base_id":"shared-kb"`)

	share.isShared = false
	h.created = nil
	w = postSession(t, h, `{"initial_knowledge_base_id":"shared-kb"}`)
	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
	require.Nil(t, h.created)
}

func TestInitialQuickChatScopeRejectsFallbackUntilFirstRequest(t *testing.T) {
	_, ctx := newResolveAgentTestContext(1)
	ctx = context.WithValue(ctx, types.TenantRoleContextKey, types.TenantRoleViewer)
	share := &wikiFixerKBShareStub{permission: types.OrgRoleViewer, isShared: true}
	h := &Handler{
		knowledgebaseService: &resumeKBService{wikiFixerKBLookupStub: &wikiFixerKBLookupStub{
			kb: &types.KnowledgeBase{ID: "initial-kb", TenantID: 2},
		}},
		kbShareService: &resumeKBShareService{wikiFixerKBShareStub: share},
	}
	scoped := &types.Session{InitialKnowledgeBaseID: "initial-kb"}
	quick := &CreateKnowledgeQARequest{AgentID: types.BuiltinQuickAnswerID}
	require.Error(t, h.validateInitialQuickChatScope(ctx, scoped, quick, nil, nil))
	require.Error(t, h.validateInitialQuickChatScope(ctx, scoped, quick, []string{"initial-kb", "other-kb"}, nil))
	req := &CreateKnowledgeQARequest{AgentID: types.BuiltinSmartReasoningID}
	require.Error(t, h.validateInitialQuickChatScope(ctx, scoped, req, []string{"initial-kb"}, nil))
	require.NoError(t, h.validateInitialQuickChatScope(ctx, scoped, quick, []string{"initial-kb"}, nil))
	share.isShared = false
	require.Error(t, h.validateInitialQuickChatScope(ctx, scoped, quick, []string{"initial-kb"}, nil))
	scoped.LastRequestState = &types.SessionLastRequestState{KnowledgeBaseIDs: []string{"initial-kb"}}
	require.NoError(t, h.validateInitialQuickChatScope(ctx, scoped, quick, []string{"another-kb"}, nil))
}

type quickChatReferenceKnowledge struct {
	interfaces.KnowledgeService
	rows map[string]*types.Knowledge
}

func (s *quickChatReferenceKnowledge) GetKnowledgeBatch(
	_ context.Context,
	tenantID uint64,
	ids []string,
) ([]*types.Knowledge, error) {
	var found []*types.Knowledge
	for _, id := range ids {
		if row := s.rows[id]; row != nil && row.TenantID == tenantID {
			found = append(found, row)
		}
	}
	return found, nil
}

type quickChatReferenceTags struct {
	interfaces.KnowledgeTagRepository
	rows map[string]*types.KnowledgeTag
}

func (s *quickChatReferenceTags) GetByIDs(
	_ context.Context,
	tenantID uint64,
	ids []string,
) ([]*types.KnowledgeTag, error) {
	var found []*types.KnowledgeTag
	for _, id := range ids {
		if row := s.rows[id]; row != nil && row.TenantID == tenantID {
			found = append(found, row)
		}
	}
	return found, nil
}

func TestInitialQuickChatReferenceOwnership(t *testing.T) {
	_, ctx := newResolveAgentTestContext(1)
	ctx = context.WithValue(ctx, types.TenantRoleContextKey, types.TenantRoleViewer)
	h := &Handler{
		knowledgebaseService: &resumeKBService{wikiFixerKBLookupStub: &wikiFixerKBLookupStub{
			kb: &types.KnowledgeBase{ID: "initial-kb", TenantID: 2},
		}},
		kbShareService: &resumeKBShareService{wikiFixerKBShareStub: &wikiFixerKBShareStub{
			permission: types.OrgRoleViewer, isShared: true,
		}},
		knowledgeService: &quickChatReferenceKnowledge{rows: map[string]*types.Knowledge{
			"local-file": {TenantID: 2, KnowledgeBaseID: "initial-kb"},
			"moved-file": {TenantID: 2, KnowledgeBaseID: "another-kb"},
		}},
		tagRepository: &quickChatReferenceTags{rows: map[string]*types.KnowledgeTag{
			"local-tag": {TenantID: 2, KnowledgeBaseID: "initial-kb"},
			"other-tag": {TenantID: 2, KnowledgeBaseID: "another-kb"},
		}},
	}
	for _, tc := range []struct {
		name                 string
		files, tags          []string
		mentions             []MentionedItemRequest
		accepted, subsequent bool
	}{
		{
			name:     "actual owners match the shared KB",
			files:    []string{"local-file"},
			tags:     []string{"local-tag"},
			accepted: true,
		},
		{name: "raw file from another KB", files: []string{"moved-file"}},
		{
			name:     "file claim does not override owner",
			files:    []string{"moved-file"},
			mentions: []MentionedItemRequest{{ID: "moved-file", Type: "file", KBID: "initial-kb"}},
		},
		{name: "raw tag from another KB", tags: []string{"other-tag"}},
		{
			name:     "tag claim does not override owner",
			mentions: []MentionedItemRequest{{ID: "other-tag", Type: "tag", KBID: "initial-kb"}},
		},
		{
			name:     "wrong explicit tag scope",
			mentions: []MentionedItemRequest{{ID: "local-tag", Type: "tag", KBID: "another-kb"}},
		},
		{name: "missing file", files: []string{"missing"}},
		{name: "missing tag", tags: []string{"missing"}},
		{
			name:       "ordinary scope after acceptance",
			files:      []string{"moved-file"},
			tags:       []string{"other-tag"},
			accepted:   true,
			subsequent: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sess := &types.Session{InitialKnowledgeBaseID: "initial-kb"}
			if tc.subsequent {
				sess.LastRequestState = &types.SessionLastRequestState{}
			}
			req := &CreateKnowledgeQARequest{
				AgentID:        types.BuiltinQuickAnswerID,
				TagIDs:         tc.tags,
				MentionedItems: tc.mentions,
			}
			err := h.validateInitialQuickChatScope(ctx, sess, req, []string{"initial-kb"}, tc.files)
			if tc.accepted {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, "files and tags must belong")
			}
		})
	}
}

type rejectQuickChatMessage struct{ interfaces.MessageService }

func (*rejectQuickChatMessage) CreateMessage(context.Context, *types.Message) (*types.Message, error) {
	return nil, errors.New("message write failed")
}

type quickChatStateWrites struct {
	interfaces.SessionService
	recorded chan *types.SessionLastRequestState
}

func (s *quickChatStateWrites) UpdateSessionLastRequestState(
	_ context.Context,
	_ string,
	state *types.SessionLastRequestState,
) error {
	s.recorded <- state
	return nil
}

func TestRejectedFirstQuickChatDoesNotRecordLastRequestState(t *testing.T) {
	writes := &quickChatStateWrites{recorded: make(chan *types.SessionLastRequestState, 1)}
	h := &Handler{sessionService: writes, messageService: &rejectQuickChatMessage{}}
	req := &qaRequestContext{
		ctx: context.Background(), sessionID: "empty",
		session:          &types.Session{InitialKnowledgeBaseID: "initial-kb"},
		knowledgeBaseIDs: []string{"initial-kb"}, reqAgentID: types.BuiltinQuickAnswerID,
	}
	h.executeQA(req, qaModeNormal, false)
	select {
	case <-writes.recorded:
		t.Fatal("a rejected turn released the first-question scope")
	case <-time.After(30 * time.Millisecond):
	}
	require.Empty(t, req.userMessageID)

	h.recordAcceptedTurnState(req.ctx, req, qaModeNormal)
	select {
	case state := <-writes.recorded:
		require.Equal(t, []string{"initial-kb"}, state.KnowledgeBaseIDs)
	default:
		t.Fatal("the accepted first turn must persist its state before returning")
	}
}

func TestInitialKnowledgeBaseRejectsResolvedSmartReasoning(t *testing.T) {
	session := &types.Session{InitialKnowledgeBaseID: "kb"}
	req := &CreateKnowledgeQARequest{AgentID: types.BuiltinQuickAnswerID}
	agent := &types.CustomAgent{
		ID:     req.AgentID,
		Config: types.CustomAgentConfig{AgentMode: types.AgentModeSmartReasoning},
	}
	_, err := resolveAgentQAMode(session, req, agent)
	require.ErrorContains(t, err, "the first question")
	session.LastRequestState = &types.SessionLastRequestState{}
	enabled, err := resolveAgentQAMode(session, req, agent)
	require.NoError(t, err)
	require.True(t, enabled)
	session.LastRequestState = nil
	agent.Config.AgentMode = types.AgentModeQuickAnswer
	enabled, err = resolveAgentQAMode(session, req, agent)
	require.NoError(t, err)
	require.False(t, enabled)
}
