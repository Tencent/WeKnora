package session

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type resumeStreamMessageService struct {
	interfaces.MessageService
	completed bool
}

func (s *resumeStreamMessageService) GetMessage(
	_ context.Context, sessionID, messageID string,
) (*types.Message, error) {
	return &types.Message{ID: messageID, SessionID: sessionID, IsCompleted: s.completed}, nil
}

func TestContinueStreamWaitsForApprovedSegment(t *testing.T) {
	for _, tt := range []struct {
		name      string
		query     string
		marker    interfaces.StreamEvent
		completed bool
		status    int
	}{
		{name: "ordinary replay", status: http.StatusOK},
		{
			name: "ordinary replay of a suspension", status: http.StatusOK,
			marker: interfaces.StreamEvent{Type: types.ResponseTypeRunSuspended},
		},
		{name: "old terminal segment", query: "&resume_pending_id=p", status: http.StatusConflict},
		{
			name: "different approval", query: "&resume_pending_id=p", status: http.StatusConflict,
			marker: interfaces.StreamEvent{
				Type: types.ResponseTypeAgentQuery, Data: map[string]interface{}{"resume_pending_id": "old"},
			},
		},
		{
			name: "failed resume leaves the old suspension buffered", query: "&resume_pending_id=p",
			completed: true, status: http.StatusConflict,
			marker: interfaces.StreamEvent{
				Type: types.ResponseTypeRunSuspended, Data: map[string]interface{}{"pending_id": "p"},
			},
		},
		{
			name: "old terminal carries a suspension", query: "&resume_pending_id=p",
			completed: true, status: http.StatusConflict,
			marker: interfaces.StreamEvent{
				Type: types.ResponseTypeComplete,
				Data: map[string]interface{}{"suspended": map[string]any{"pending_id": "p"}},
			},
		},
		{
			name: "different completed generation", query: "&resume_pending_id=p",
			completed: true, status: http.StatusConflict,
			marker: interfaces.StreamEvent{
				Type: types.ResponseTypeAgentQuery, Data: map[string]interface{}{"resume_pending_id": "old"},
			},
		},
		{
			name: "automation resumed", query: "&resume_pending_id=p", status: http.StatusOK,
			marker: interfaces.StreamEvent{
				Type: types.ResponseTypeAgentQuery, Data: map[string]interface{}{"resume_pending_id": "p"},
			},
		},
		{
			name: "chat resumed", query: "&resume_pending_id=p", status: http.StatusOK,
			marker: interfaces.StreamEvent{
				Type: types.ResponseTypeRunResumed, Data: map[string]interface{}{"pending_id": "p"},
			},
		},
		{name: "completed before resume marker", query: "&resume_pending_id=p", completed: true, status: http.StatusOK},
		{
			name: "completed row still has the answered prompt", query: "&resume_pending_id=p",
			completed: true, status: http.StatusConflict,
			marker: interfaces.StreamEvent{
				Type: types.ResponseTypeAgentPromptRequired, Data: map[string]interface{}{"pending_id": "p"},
			},
		},
		{
			name: "terminal failure before resume marker", query: "&resume_pending_id=p",
			marker:    interfaces.StreamEvent{Type: types.ResponseTypeError, Content: "could not start", Done: true},
			completed: true, status: http.StatusOK,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			r := gin.New()
			events := []interfaces.StreamEvent{}
			if tt.marker.Type != "" {
				events = append(events, tt.marker)
			}
			events = append(events, interfaces.StreamEvent{Type: types.ResponseTypeComplete, Done: true})
			h := &Handler{
				sessionService: &stubSessionService{},
				messageService: &resumeStreamMessageService{completed: tt.completed},
				streamManager:  &stubStreamManager{events: events},
			}
			r.GET("/sessions/continue-stream/:session_id", h.ContinueStream)
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, "/sessions/continue-stream/s?message_id=m"+tt.query, nil)
			r.ServeHTTP(recorder, request)
			require.Equal(t, tt.status, recorder.Code, recorder.Body.String())
			if tt.status == http.StatusConflict {
				require.NotContains(t, recorder.Body.String(), `"response_type":"complete"`)
				require.NotContains(t, recorder.Header().Get("Content-Type"), "text/event-stream")
			} else {
				require.Contains(t, recorder.Body.String(), `"response_type":"complete"`)
				if tt.marker.Type == types.ResponseTypeError {
					require.Contains(t, recorder.Body.String(), tt.marker.Content)
				}
			}
		})
	}
}

func TestResumedStreamSegmentKeepsLegacyQuery(t *testing.T) {
	events := []interfaces.StreamEvent{
		{
			Type: types.ResponseTypeComplete,
			Data: map[string]interface{}{"suspended": &types.PromptSuspension{PromptID: "p"}},
		},
		{Type: types.ResponseTypeAgentQuery, Data: map[string]interface{}{"assistant_message_id": "m"}},
		{Type: types.ResponseTypeRunResumed, Data: map[string]interface{}{"pending_id": "p"}},
	}
	require.Equal(t, events[1:], resumedStreamSegment(events, "p", false))
}
