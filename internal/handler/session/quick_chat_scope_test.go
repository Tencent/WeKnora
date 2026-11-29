package session

import (
	"context"
	"net/http"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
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
	require.Error(t, h.validateInitialQuickChatScope(ctx, scoped, quick, nil))
	require.Error(t, h.validateInitialQuickChatScope(ctx, scoped, quick, []string{"initial-kb", "other-kb"}))
	require.Error(t, h.validateInitialQuickChatScope(ctx, scoped, &CreateKnowledgeQARequest{AgentID: types.BuiltinSmartReasoningID}, []string{"initial-kb"}))
	require.NoError(t, h.validateInitialQuickChatScope(ctx, scoped, quick, []string{"initial-kb"}))
	share.isShared = false
	require.Error(t, h.validateInitialQuickChatScope(ctx, scoped, quick, []string{"initial-kb"}))
	scoped.LastRequestState = &types.SessionLastRequestState{KnowledgeBaseIDs: []string{"initial-kb"}}
	require.NoError(t, h.validateInitialQuickChatScope(ctx, scoped, quick, []string{"another-kb"}))
}
