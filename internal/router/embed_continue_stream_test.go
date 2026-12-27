package router

import (
	"bufio"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/service"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/handler"
	sessionhandler "github.com/Tencent/WeKnora/internal/handler/session"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/storageurl"
	"github.com/Tencent/WeKnora/internal/stream"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type embedReplaySessions struct{ *deleteEmbedSessionService }

func (s embedReplaySessions) GetSession(ctx context.Context, id string) (*types.Session, error) {
	if s.session.UserID != types.SessionOwnerIDFromContext(ctx) {
		return nil, apperrors.ErrSessionNotFound
	}
	return s.GetSessionByID(ctx, types.MustTenantIDFromContext(ctx), id)
}

type embedReplayMessages struct {
	interfaces.MessageService
	row *types.Message
}

func (s *embedReplayMessages) GetMessage(ctx context.Context, sessionID, id string) (*types.Message, error) {
	if !storageurl.HandleModeForced(ctx) {
		return nil, errors.New("expected embed resource handle mode")
	}
	if s.row.SessionID != sessionID || s.row.ID != id {
		return nil, gorm.ErrRecordNotFound
	}
	return s.row, nil
}

func TestEmbedContinueStream(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("SYSTEM_SIGNING_KEY", "embed-replay-test-key")
	t.Setenv("LOCAL_STORAGE_BASE_DIR", t.TempDir())
	ch := &types.EmbedChannel{
		ID: "replay-channel", TenantID: 42, PublishToken: "em_replay_test", Enabled: true,
		AllowedOrigins: []byte(`["https://host.example"]`),
	}
	const sid, mid = "signed-session", "reply"
	svc := embedReplaySessions{&deleteEmbedSessionService{session: &types.Session{
		ID: sid, TenantID: ch.TenantID, Description: service.EmbedSessionDescription(ch.ID),
		UserID: types.EmbedSessionPrincipal(ch.TenantID, ch.ID, sid).StorageID(),
	}}}
	messages := &embedReplayMessages{row: &types.Message{ID: mid, SessionID: sid, RequestID: "turn"}}
	events := stream.NewMemoryStreamManager()
	const handle = "resource://xifDo7NTSL300Lp1goVutw"
	// A failed reset can leave the old terminal before the resumed generation.
	for _, e := range []interfaces.StreamEvent{
		{Type: types.ResponseTypeRunSuspended, Data: map[string]interface{}{"pending_id": "p1"}},
		{Type: types.ResponseTypeComplete, Done: true},
		{Type: types.ResponseTypeAgentQuery, Data: map[string]interface{}{"resume_pending_id": "p1"}},
		{Type: types.ResponseTypeRunResumed, Data: map[string]interface{}{"pending_id": "p1"}},
	} {
		require.NoError(t, events.AppendEvent(t.Context(), sid, mid, e))
	}
	h := sessionhandler.NewHandler(svc, messages, nil, events,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	embed := handler.NewEmbedChannelHandler(nil, svc, h, nil, nil, nil, nil, nil)
	r := gin.New()
	r.Use(middleware.ErrorHandler())
	RegisterEmbedPublicRoutes(r, embed, deleteEmbedChannelService{channel: ch},
		deleteEmbedTenantService{}, nil, nil, nil)
	server := httptest.NewServer(r)
	t.Cleanup(server.Close)
	client := server.Client()
	client.Timeout = 5 * time.Second
	endpoint := server.URL + "/api/v1/embed/" + ch.ID + "/continue-stream/" + sid

	signature := service.SignEmbedSessionHandle(ch, sid)
	for _, tc := range []struct {
		name, signature, message, pending string
		status                            int
	}{
		{"own resumed segment", signature, mid, "p1", http.StatusOK},
		{"not yet resumed for this prompt", signature, mid, "p2", http.StatusConflict},
		{"missing session signature", "", mid, "p1", http.StatusForbidden},
		{"different session signature", service.SignEmbedSessionHandle(ch, "other"), mid, "p1", http.StatusForbidden},
		{"message outside this session", signature, "other-reply", "p1", http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			query := url.Values{
				"message_id": {tc.message}, "resume_pending_id": {tc.pending}, "resource_urls": {"public"},
			}
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, endpoint+"?"+query.Encode(), nil)
			require.NoError(t, err)
			req.Header.Set("Origin", "https://host.example")
			req.Header.Set("Authorization", "Embed "+ch.PublishToken)
			req.Header.Set("X-Embed-Session", tc.signature)
			res, err := client.Do(req)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, res.Body.Close()) })
			require.Equal(t, tc.status, res.StatusCode)
			if tc.status != http.StatusOK {
				require.NotContains(t, res.Header.Get("Content-Type"), "text/event-stream")
				return
			}
			require.Contains(t, res.Header.Get("Content-Type"), "text/event-stream")

			// The visitor must receive the next question while the resumed turn is
			// still waiting. A response buffered until complete cannot be answered.
			body := bufio.NewScanner(res.Body)
			queries := 0
			readUntil := func(want string) {
				t.Helper()
				for body.Scan() {
					if strings.Contains(body.Text(), `"resume_pending_id":"p1"`) {
						queries++
						require.Equal(t, 1, queries, "the store cursor must not replay the trimmed suffix twice")
					}
					require.NotContains(t, body.Text(), `"response_type":"run_suspended"`)
					if strings.Contains(body.Text(), want) {
						return
					}
				}
				t.Fatalf("stream ended before %q: %v", want, body.Err())
			}
			readUntil(`"resume_pending_id":"p1"`)
			readUntil(`"pending_id":"p1"`)
			require.NoError(t, events.AppendEvent(context.Background(), sid, mid, interfaces.StreamEvent{
				Type: types.ResponseTypeAgentPromptRequired, Data: map[string]interface{}{"pending_id": "p2"},
			}))
			readUntil(`"pending_id":"p2"`)
			require.NoError(t, events.AppendEvent(context.Background(), sid, mid, interfaces.StreamEvent{
				Type: types.ResponseTypeAnswer, Content: "120 units ![chart](" + handle + ")", Done: true,
			}))
			require.NoError(t, events.AppendEvent(context.Background(), sid, mid, interfaces.StreamEvent{
				Type: types.ResponseTypeComplete, Done: true,
			}))
			require.NoError(t, events.AppendEvent(t.Context(), sid, mid, interfaces.StreamEvent{
				Type: types.ResponseTypeRunResumed, Data: map[string]interface{}{"pending_id": "later-prompt"},
			}))
			readUntil(handle)
			readUntil(`"response_type":"complete"`)
			for body.Scan() {
				require.NotContains(t, body.Text(), "later-prompt")
			}
			require.NoError(t, body.Err())
		})
	}
}
