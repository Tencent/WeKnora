package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// membershipLookup is an access.KBMemberLookup stub that marks one KB as
// members-only. It is enough for the handler-level P1-3 filter, which only asks
// for visibility.
type membershipLookup struct {
	membersOnly map[string]bool
	err         error
}

func (l *membershipLookup) LoadKBACL(_ context.Context, kbID string) (*types.KBAccessRecord, error) {
	if l.err != nil {
		return nil, l.err
	}
	visibility := types.KBVisibilityTenant
	if l.membersOnly[kbID] {
		visibility = types.KBVisibilityMembers
	}
	return &types.KBAccessRecord{ID: kbID, TenantID: 2, Visibility: visibility}, nil
}

func (l *membershipLookup) MemberRole(context.Context, string, string) (types.OrgMemberRole, error) {
	return "", nil
}

func (l *membershipLookup) MemberKBIDs(context.Context, uint64, string) ([]string, error) {
	return nil, nil
}

type membershipKBStub struct {
	interfaces.KnowledgeBaseService
	kbs []*types.KnowledgeBase
}

func (s *membershipKBStub) ListKnowledgeBasesByTenantID(context.Context, uint64) ([]*types.KnowledgeBase, error) {
	return s.kbs, nil
}

type membershipKnowledgeStub struct {
	interfaces.KnowledgeService
	knowledges []*types.Knowledge
	scopes     []types.KnowledgeSearchScope
	searched   bool
}

func (s *membershipKnowledgeStub) GetKnowledgeBatch(
	context.Context, uint64, []string,
) ([]*types.Knowledge, error) {
	return s.knowledges, nil
}

func (s *membershipKnowledgeStub) SearchKnowledgeForScopes(
	_ context.Context,
	scopes []types.KnowledgeSearchScope,
	_ string,
	_, _ int,
	_ []string,
) ([]*types.Knowledge, bool, int64, error) {
	s.searched = true
	s.scopes = scopes
	var out []*types.Knowledge
	for _, knowledge := range s.knowledges {
		for _, scope := range scopes {
			if knowledge.TenantID == scope.TenantID && knowledge.KnowledgeBaseID == scope.KBID {
				out = append(out, knowledge)
				break
			}
		}
	}
	return out, false, int64(len(out)), nil
}

func membershipAgent(mode string, kbIDs ...string) *scopedAgentStub {
	return &scopedAgentStub{agent: &types.CustomAgent{
		ID:       "agent",
		TenantID: 2,
		Config:   types.CustomAgentConfig{KBSelectionMode: mode, KnowledgeBases: kbIDs},
	}}
}

func membershipRouter(h *KnowledgeHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.ErrorHandler(), func(c *gin.Context) {
		ctx := types.WithCaller(c.Request.Context(), types.Caller{
			TenantID: 1, UserID: "visitor", Role: types.TenantRoleContributor,
		})
		ctx = types.WithExecutionTenant(ctx, 1)
		c.Set(types.TenantIDContextKey.String(), uint64(1))
		c.Set(types.UserIDContextKey.String(), "visitor")
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})
	r.GET("/search", h.SearchKnowledge)
	r.GET("/batch", h.GetKnowledgeBatch)
	return r
}

func membershipDo(t *testing.T, r *gin.Engine, path string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}

func membershipKnowledgeIDs(t *testing.T, w *httptest.ResponseRecorder) []string {
	t.Helper()
	var body struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	ids := make([]string, 0, len(body.Data))
	for _, row := range body.Data {
		ids = append(ids, row.ID)
	}
	return ids
}

func TestSharedAgentBatchDropsMembersOnlyKBBeforeReturningMetadata(t *testing.T) {
	gin.SetMode(gin.TestMode)
	knowledges := &membershipKnowledgeStub{knowledges: []*types.Knowledge{
		{ID: "open-doc", TenantID: 2, KnowledgeBaseID: "open-kb"},
		{ID: "secret-doc", TenantID: 2, KnowledgeBaseID: "members-kb"},
	}}
	h := &KnowledgeHandler{
		kgService:         knowledges,
		agentShareService: membershipAgent("all"),
		kbMemberService:   &membershipLookup{membersOnly: map[string]bool{"members-kb": true}},
	}
	r := membershipRouter(h)
	w := membershipDo(t, r, "/batch?agent_id=agent&agent_source_tenant_id=2&ids=open-doc&ids=secret-doc")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, []string{"open-doc"}, membershipKnowledgeIDs(t, w))

	// A stale `selected` scope naming the members-only KB is filtered the same
	// way (the §7.3 admission guard blocks new ones; historical data may exist).
	h.agentShareService = membershipAgent("selected", "members-kb")
	w = membershipDo(t, r, "/batch?agent_id=agent&agent_source_tenant_id=2&ids=open-doc&ids=secret-doc")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Empty(t, membershipKnowledgeIDs(t, w))
}

func TestSharedAgentSearchDropsMembersOnlyKBFromScopes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	kbs := &membershipKBStub{kbs: []*types.KnowledgeBase{
		{ID: "open-kb", TenantID: 2, Type: types.KnowledgeBaseTypeDocument},
		{ID: "members-kb", TenantID: 2, Type: types.KnowledgeBaseTypeDocument},
	}}
	knowledges := &membershipKnowledgeStub{knowledges: []*types.Knowledge{
		{ID: "open-doc", TenantID: 2, KnowledgeBaseID: "open-kb"},
		{ID: "secret-doc", TenantID: 2, KnowledgeBaseID: "members-kb"},
	}}
	h := &KnowledgeHandler{
		kgService:         knowledges,
		kbService:         kbs,
		agentShareService: membershipAgent("all"),
		kbMemberService:   &membershipLookup{membersOnly: map[string]bool{"members-kb": true}},
	}
	r := membershipRouter(h)
	w := membershipDo(t, r, "/search?agent_id=agent&agent_source_tenant_id=2&keyword=report")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, []string{"open-doc"}, membershipKnowledgeIDs(t, w))
	require.Equal(t, []types.KnowledgeSearchScope{{TenantID: 2, KBID: "open-kb"}}, knowledges.scopes)

	// Explicit selection: a members-only id must not become a search scope.
	h.agentShareService = membershipAgent("selected", "members-kb", "open-kb")
	knowledges.scopes = nil
	w = membershipDo(t, r, "/search?agent_id=agent&agent_source_tenant_id=2&keyword=report")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, []types.KnowledgeSearchScope{{TenantID: 2, KBID: "open-kb"}}, knowledges.scopes)
}

func TestSharedAgentSearchFailsClosedWhenVisibilityCannotBeResolved(t *testing.T) {
	gin.SetMode(gin.TestMode)
	kbs := &membershipKBStub{kbs: []*types.KnowledgeBase{
		{ID: "open-kb", TenantID: 2, Type: types.KnowledgeBaseTypeDocument},
	}}
	knowledges := &membershipKnowledgeStub{}
	h := &KnowledgeHandler{
		kgService:         knowledges,
		kbService:         kbs,
		agentShareService: membershipAgent("all"),
		kbMemberService:   &membershipLookup{err: errors.New("acl store unavailable")},
	}
	r := membershipRouter(h)
	w := membershipDo(t, r, "/search?agent_id=agent&agent_source_tenant_id=2&keyword=report")
	require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
	require.False(t, knowledges.searched, "an unresolved visibility must not run the search")
}
