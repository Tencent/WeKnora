package session

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

func TestCreateSessionPersistsExactInitialAgent(t *testing.T) {
	h := handlerWithApprovedDirs()
	h.customAgentService = &resolveOwnAgentStub{agent: &types.CustomAgent{ID: "selected", TenantID: 1}}
	h.agentShareService = &resolveAgentShareStub{agent: &types.CustomAgent{ID: "selected", TenantID: 42}}

	for _, tc := range []struct {
		body   string
		status int
		source uint64
	}{
		{`{"initial_agent":{"agent_id":"selected","agent_source_tenant_id":42}}`, http.StatusCreated, 42},
		{`{"initial_agent":{"agent_id":"selected"}}`, http.StatusCreated, 0},
		{`{"initial_agent":{"agent_id":"selected","agent_source_tenant_id":43}}`, http.StatusNotFound, 0},
		{`{"initial_agent":{}}`, http.StatusBadRequest, 0},
		{`{"kind":"assistant","initial_agent":{"agent_id":"selected"}}`, http.StatusBadRequest, 0},
	} {
		t.Run(tc.body, func(t *testing.T) {
			h.created = nil
			w := postSession(t, h, tc.body)
			require.Equal(t, tc.status, w.Code, w.Body.String())
			if tc.status != http.StatusCreated {
				require.Nil(t, h.created)
				return
			}
			want := &types.SessionAgentSelection{AgentID: "selected", SourceTenantID: tc.source}
			require.Equal(t, want, h.created.InitialAgent)
			require.Nil(t, h.created.LastRequestState)
			require.Contains(t, w.Body.String(), `"initial_agent"`)
		})
	}
}

func TestInitialAgentScopeChecksRequestedAndResolvedSources(t *testing.T) {
	session := &types.Session{InitialAgent: &types.SessionAgentSelection{AgentID: "selected", SourceTenantID: 42}}
	selected := &types.CustomAgent{ID: "selected", TenantID: 42}
	req := &CreateKnowledgeQARequest{AgentID: "selected", AgentSourceTenantID: 42}
	require.NoError(t, validateInitialAgentScope(session, req, selected, 42))
	require.ErrorContains(t, validateInitialAgentScope(session, req, selected, 43), "Initial agent not found")
	require.ErrorContains(t, validateInitialAgentScope(session, req, nil, 0), "Initial agent not found")
	req.AgentSourceTenantID = 0
	err := validateInitialAgentScope(session, req, selected, 42)
	require.ErrorContains(t, err, "first question must use the initial agent")
	session.LastRequestState = &types.SessionLastRequestState{}
	require.NoError(t, validateInitialAgentScope(session, req, selected, 0))
}

func TestAcceptedTurnRecordsResolvedAgentSourceIncludingLocal(t *testing.T) {
	writes := &quickChatStateWrites{recorded: make(chan *types.SessionLastRequestState, 1)}
	h := &Handler{sessionService: writes}
	req := &qaRequestContext{
		sessionID:           "scoped",
		reqAgentID:          "selected",
		agentSourceTenantID: 42,
		effectiveTenantID:   99, // The execution workspace is not the share identity.
	}
	for _, source := range []uint64{42, 0} {
		req.agentSourceTenantID = source
		h.recordAcceptedTurnState(context.Background(), req, qaModeNormal)
		select {
		case state := <-writes.recorded:
			require.NotNil(t, state.AgentSourceTenantID)
			require.Equal(t, source, *state.AgentSourceTenantID)
			encoded, err := json.Marshal(state)
			require.NoError(t, err)
			require.Contains(t, string(encoded), `"agent_source_tenant_id":`)
		default:
			t.Fatal("accepted state must be stored before streaming")
		}
	}
}

type legacyAgentMessages struct {
	interfaces.MessageService
	latest *types.Message
}

func (s *legacyAgentMessages) GetLatestAssistantMessage(context.Context, string) (*types.Message, error) {
	return s.latest, nil
}

func TestRestoreLegacyAgentSourceUsesOnlyLastMatchingAssistant(t *testing.T) {
	old := &types.Message{Role: "assistant", AgentID: "selected", AgentTenantID: 42}
	messages := &legacyAgentMessages{}
	h := &Handler{messageService: messages}
	for _, tc := range []struct {
		name      string
		latest    *types.Message
		persisted *uint64
		want      *uint64
	}{
		{name: "legacy share", want: &old.AgentTenantID},
		{name: "different last agent", latest: &types.Message{Role: "assistant", AgentID: "other", AgentTenantID: 1}},
		{name: "explicit local wins", persisted: new(uint64), want: new(uint64)},
		{
			name:   "legacy local",
			latest: &types.Message{Role: "assistant", AgentID: "selected", AgentTenantID: 1},
			want:   new(uint64),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			messages.latest = old
			if tc.latest != nil {
				messages.latest = tc.latest
			}
			state := &types.SessionLastRequestState{AgentID: "selected", AgentSourceTenantID: tc.persisted}
			session := &types.Session{TenantID: 1, LastRequestState: state}
			h.restoreLegacyAgentSource(context.Background(), session)
			require.Equal(t, tc.want, session.LastRequestState.AgentSourceTenantID)
		})
	}
}
