package handler

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/handler/session"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

type embedArtifactMessageService struct {
	interfaces.MessageService
	getMessage func(ctx context.Context, sessionID, messageID string) (*types.Message, error)
}

func (s *embedArtifactMessageService) GetMessage(
	ctx context.Context, sessionID, messageID string,
) (*types.Message, error) {
	return s.getMessage(ctx, sessionID, messageID)
}

type embedArtifactFileService struct {
	interfaces.FileService
	url  string
	data []byte
}

func (s *embedArtifactFileService) GetFile(_ context.Context, url string) (io.ReadCloser, error) {
	if url != s.url {
		return nil, errors.New("not found")
	}
	return io.NopCloser(strings.NewReader(string(s.data))), nil
}

func newEmbedArtifactDownloadCtx(
	ch *types.EmbedChannel, sessionID, messageID, sig string,
) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(
		http.MethodGet,
		"/sessions/"+sessionID+"/messages/"+messageID+"/artifacts/0/download",
		nil,
	)
	if sig != "" {
		c.Request.Header.Set("X-Embed-Session", sig)
	}
	c.Params = gin.Params{
		{Key: "session_id", Value: sessionID},
		{Key: "message_id", Value: messageID},
		{Key: "index", Value: "0"},
	}
	ctx := context.WithValue(c.Request.Context(), types.EmbedChannelContextKey, ch)
	ctx = context.WithValue(ctx, types.TenantIDContextKey, ch.TenantID)
	c.Request = c.Request.WithContext(ctx)
	return c, w
}

func TestEmbedDownloadMessageArtifactRequiresSignedSession(t *testing.T) {
	t.Setenv("SYSTEM_SIGNING_KEY", "")
	t.Setenv("SYSTEM_AES_KEY", "test-embed-signing-key-32-bytes!!!")
	ch := testEmbedChannel()
	h := &EmbedChannelHandler{
		sessionService: &stubSessionServiceForEmbed{
			sessions: map[string]*types.Session{testEmbedSessionID: validEmbedSession(ch)},
		},
		sessionHandler: &session.Handler{},
	}

	c, w := newEmbedArtifactDownloadCtx(ch, testEmbedSessionID, "msg-1", "")
	h.EmbedDownloadMessageArtifact(c)

	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body=%s)", w.Code, w.Body.String())
	}
}

func TestEmbedDownloadMessageArtifactStreamsOwnedArtifact(t *testing.T) {
	t.Setenv("SYSTEM_SIGNING_KEY", "")
	t.Setenv("SYSTEM_AES_KEY", "test-embed-signing-key-32-bytes!!!")
	ch := testEmbedChannel()
	body := []byte("embed artifact bytes")
	const messageID = "msg-artifact"

	sessionService := &stubSessionServiceForEmbed{
		sessions: map[string]*types.Session{testEmbedSessionID: validEmbedSession(ch)},
	}
	messageService := &embedArtifactMessageService{
		getMessage: func(_ context.Context, sessionID, id string) (*types.Message, error) {
			if sessionID != testEmbedSessionID || id != messageID {
				return nil, nil
			}
			return &types.Message{
				ID:        messageID,
				SessionID: sessionID,
				Artifacts: types.MessageArtifacts{{
					URL:      "local://42/exports/report.txt",
					FileName: "report.txt",
					FileType: ".txt",
					FileSize: int64(len(body)),
				}},
			}, nil
		},
	}
	fileService := &embedArtifactFileService{
		url:  "local://42/exports/report.txt",
		data: body,
	}
	h := &EmbedChannelHandler{
		sessionService: sessionService,
		sessionHandler: session.NewHandler(
			sessionService,
			messageService,
			nil, // suggestionService
			nil, // streamManager
			nil, // config
			nil, // knowledgebaseService
			nil, // customAgentService
			nil, // tenantService
			nil, // agentShareService
			nil, // kbShareService
			fileService,
			nil, // resourceCatalog
			nil, // storageResolver
			nil, // modelService
			nil, // documentReader
			nil, // imageResolver
			nil, // temporaryDocuments
			nil, // artifactCollector
			nil, // workspaceCheckpointer
			nil, // sandboxIDLookup
			nil, // memoryService
			nil, // userService
			nil, // memberService
			nil, // terminalService
			nil, // browserSkill
			nil, // desktopService
			nil, // desktopTickets
			nil, // desktopLast
			nil, // rdb
			nil, // forkService
			nil, // rewindService
			nil, // approvedProjectDirs
			nil, // backgroundWork
			nil, // hostModes
		),
	}

	sig := service.SignEmbedSessionHandle(ch, testEmbedSessionID)
	c, w := newEmbedArtifactDownloadCtx(ch, testEmbedSessionID, messageID, sig)
	h.EmbedDownloadMessageArtifact(c)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", w.Code, w.Body.String())
	}
	if got := w.Body.String(); got != string(body) {
		t.Fatalf("body = %q, want %q", got, string(body))
	}
	if cd := w.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment;") {
		t.Fatalf("Content-Disposition = %q, want attachment", cd)
	}
	if got := w.Header().Get("Cache-Control"); got != "private, no-store" {
		t.Fatalf("Cache-Control = %q, want private, no-store", got)
	}
}
