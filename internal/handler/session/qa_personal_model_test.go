package session

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/personalplan"
	"github.com/Tencent/WeKnora/internal/types"
)

type chatGrant struct {
	personalplan.Connection
}

func (chatGrant) Descriptor() personalplan.Descriptor {
	return personalplan.Descriptor{
		ID: "example", Name: "Example", Label: "Example",
		AuthorizationOrigin: "https://example.invalid",
	}
}

func (p chatGrant) Open(types.Caller) (personalplan.Connection, error) { return p, nil }

func (chatGrant) State() personalplan.State {
	return personalplan.State{Connected: true, Allowed: true, Selected: "example", ModelID: "plan-example-123"}
}

func TestPersonalModelOnAgentRequests(t *testing.T) {
	t.Setenv(personalplan.OriginEnv, "http://127.0.0.1:18082")
	old := personalplan.Default
	t.Cleanup(func() { personalplan.Default = old })
	personalplan.Default = personalplan.NewRegistry(chatGrant{})

	for _, tc := range []struct {
		agentID, mode, endpoint string
		source                  uint64
	}{
		{types.BuiltinQuickAnswerID, types.AgentModeQuickAnswer, "KnowledgeQA", 0},
		{types.BuiltinSmartReasoningID, types.AgentModeSmartReasoning, "AgentQA", 0},
		{"custom", types.AgentModeQuickAnswer, "KnowledgeQA", 0},
		{"custom", types.AgentModeSmartReasoning, "AgentQA", 0},
		{"shared", types.AgentModeSmartReasoning, "AgentQA", 2},
	} {
		t.Run(tc.agentID+"/"+tc.endpoint, func(t *testing.T) {
			agent := &types.CustomAgent{
				ID: tc.agentID, TenantID: 1,
				Config: types.CustomAgentConfig{AgentMode: tc.mode, ModelID: "workspace"},
			}
			if tc.source != 0 {
				agent.TenantID = tc.source
			}
			h := &Handler{
				sessionService: agentFailureSessions{}, customAgentService: &resolveOwnAgentStub{agent: agent},
				agentShareService: &resolveAgentShareStub{agent: agent},
			}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Params = gin.Params{{Key: "session_id", Value: "one"}}
			c.Set(types.TenantIDContextKey.String(), uint64(1))
			c.Set(types.UserIDContextKey.String(), "member")
			ctx := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(1))
			ctx = context.WithValue(ctx, types.UserIDContextKey, "member")
			ctx = types.WithPrincipalAuthSource(ctx, types.AuthSourceWeb)
			body, err := json.Marshal(CreateKnowledgeQARequest{
				Query: "hello", AgentID: tc.agentID,
				AgentSourceTenantID: tc.source, SummaryModelID: "plan-example-123",
			})
			require.NoError(t, err)
			c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, "/", bytes.NewReader(body))
			rc, _, parseErr := h.parseQARequest(c, tc.endpoint)
			if tc.source != 0 {
				require.NotNil(t, parseErr)
				require.Nil(t, rc)
				return
			}
			require.Nil(t, parseErr)
			req := rc.buildQARequest()
			require.Equal(t, "workspace", req.CustomAgent.Config.ModelID)
			require.Equal(t, "plan-example-123", req.SummaryModelID)
			require.Equal(t, req.SummaryModelID, logger.CloneContext(rc.ctx).Value(types.PersonalChatModelContextKey))
		})
	}
}
