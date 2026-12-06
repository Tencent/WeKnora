package session

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type useAccessSessions struct{ interfaces.SessionService }

func (useAccessSessions) GetOwnedSession(context.Context, string) (*types.Session, error) {
	return &types.Session{ID: "s", TenantID: 7}, nil
}

func TestAgentUseAccessRejectsExplicitAndLegacyDefaultQAWithoutGeneration(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, endpoint := range []string{"knowledge-chat", "agent-chat"} {
		for _, agentID := range []string{"", "restricted"} {
			t.Run(endpoint+"/"+agentID, func(t *testing.T) {
				h := &Handler{
					sessionService:     useAccessSessions{},
					customAgentService: &resolveOwnAgentStub{err: service.ErrAgentNotFound},
				}
				r := gin.New()
				r.Use(middleware.ErrorHandler())
				r.POST("/knowledge-chat/:session_id", h.KnowledgeQA)
				r.POST("/agent-chat/:session_id", h.AgentQA)
				body := fmt.Sprintf(`{"query":"Hello","agent_id":%q}`, agentID)
				req := httptest.NewRequest(http.MethodPost, "/"+endpoint+"/s", strings.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				r.ServeHTTP(w, req)
				require.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
			})
		}
	}
}
