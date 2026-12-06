package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	filesvc "github.com/Tencent/WeKnora/internal/application/service/file"
	"github.com/Tencent/WeKnora/internal/handler"
	sessionhandler "github.com/Tencent/WeKnora/internal/handler/session"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type embedArtifactSetup struct {
	engine    *gin.Engine
	channel   *types.EmbedChannel
	sessionID string
	messageID string
	sig       string
	origin    string
	publish   string
}

// setupEmbedArtifactDownload builds the public embed stack with a real local
// file service so a generated artifact can be fetched through the same
// anonymous EmbedAuth surface a website visitor uses.
func setupEmbedArtifactDownload(t *testing.T) embedArtifactSetup {
	t.Helper()
	gin.SetMode(gin.TestMode)
	t.Setenv("SYSTEM_SIGNING_KEY", "test-embed-artifact-signing-key-32b")
	t.Setenv("SYSTEM_AES_KEY", "test-embed-artifact-aes-key-32b!!")

	baseDir := t.TempDir()
	t.Setenv("LOCAL_STORAGE_BASE_DIR", baseDir)

	db, err := gorm.Open(sqlite.Open("file:embed-artifacts?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&types.EmbedChannel{},
		&types.Session{},
		&types.Message{},
		&types.MessageArtifactRecord{},
	))

	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	const (
		tenantID   = uint64(42)
		agentID    = "agent-report-writer"
		channelID  = "ch-report-writer"
		publishTok = "em_report_writer_publish_token"
		origin     = "https://reports.example.com"
		sessionID  = "embed-artifact-session"
		messageID  = "embed-artifact-message"
	)
	ch := &types.EmbedChannel{
		ID:                 channelID,
		TenantID:           tenantID,
		AgentID:            agentID,
		Name:               "Report Writer",
		Enabled:            true,
		PublishToken:       publishTok,
		AllowedOrigins:     types.JSON(`["` + origin + `"]`),
		RateLimitPerMinute: 120,
		RateLimitPerDay:    10000,
	}
	require.NoError(t, db.Create(ch).Error)

	owner := types.EmbedSessionPrincipal(tenantID, channelID, sessionID)
	require.NoError(t, db.Session(&gorm.Session{SkipHooks: true}).Create(&types.Session{
		ID:              sessionID,
		TenantID:        tenantID,
		UserID:          owner.StorageID(),
		Title:           "Generated report",
		Description:     service.EmbedSessionDescription(channelID),
		OwnerAuthSource: types.AuthSourceEmbed,
	}).Error)

	const artifactURL = "local://42/exports/report.txt"
	body := []byte("generated report\n")
	full := filepath.Join(baseDir, "42", "exports", "report.txt")
	require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
	require.NoError(t, os.WriteFile(full, body, 0o644))

	messageRepo := repository.NewMessageRepository(db)
	created, err := messageRepo.CreateMessage(context.Background(), &types.Message{
		ID:          messageID,
		SessionID:   sessionID,
		Role:        "assistant",
		Content:     "Here is the report.",
		IsCompleted: true,
		CreatedAt:   time.Now(),
		Artifacts: types.MessageArtifacts{{
			URL:       artifactURL,
			FileName:  "report.txt",
			FileType:  ".txt",
			FileSize:  int64(len(body)),
			CreatedAt: time.Now(),
		}},
	})
	require.NoError(t, err)

	embedRepo := repository.NewEmbedChannelRepository(db)
	sessionRepo := repository.NewSessionRepository(db)
	agentSvc := e2eEmbedAgentService{agent: &types.CustomAgent{
		ID:       agentID,
		TenantID: tenantID,
		Config:   types.CustomAgentConfig{KBSelectionMode: "all"},
	}}
	tenantSvc := e2eEmbedTenantService{tenant: &types.Tenant{ID: tenantID}}
	embedSvc := service.NewEmbedChannelService(embedRepo, agentSvc, nil, rdb)
	webSearchStateSvc := service.NewWebSearchStateService(rdb, nil, nil)
	sessionSvc := service.NewSessionService(
		nil, sessionRepo, messageRepo, nil, nil, nil, nil, tenantSvc,
		nil, nil, webSearchStateSvc, nil, nil, nil, nil, nil, nil, nil,
		service.HostSandboxManager{}, nil, nil, nil, nil, nil,
	)
	messageSvc := service.NewMessageService(messageRepo, sessionRepo, tenantSvc, nil, nil, nil, nil, nil)
	localFiles := filesvc.NewLocalFileService(baseDir, "")
	sessionH := sessionhandler.NewHandler(sessionSvc,
		messageSvc,                             // suggestionService
		nil, nil, nil, nil, nil, nil, nil, nil, // streamManager .. kbShareService
		localFiles, // fileService
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
	)
	messageH := handler.NewMessageHandler(messageSvc, nil, nil, nil)
	embedH := handler.NewEmbedChannelHandler(embedSvc, sessionSvc, sessionH, messageH, nil, nil, nil, rdb)

	engine := gin.New()
	engine.Use(middleware.ErrorHandler())
	RegisterEmbedPublicRoutes(engine, embedH, embedSvc, tenantSvc, rdb, localFiles, nil)

	return embedArtifactSetup{
		engine:    engine,
		channel:   ch,
		sessionID: sessionID,
		messageID: created.ID,
		sig:       service.SignEmbedSessionHandle(ch, sessionID),
		origin:    origin,
		publish:   publishTok,
	}
}

// TestEmbedDownloadGeneratedArtifact pins the fix for generated files in a
// webpage-embedded reasoning agent. The widget authenticates with a publish
// token and a signed session handle, never a WeKnora Bearer token, so the
// authenticated artifact download route answers 401/404 even though the file
// belongs to the visitor's session. The embed surface must expose the same
// index-addressed bytes.
func TestEmbedDownloadGeneratedArtifact(t *testing.T) {
	s := setupEmbedArtifactDownload(t)

	req := httptest.NewRequest(http.MethodGet,
		"/api/v1/embed/"+s.channel.ID+"/sessions/"+s.sessionID+
			"/messages/"+s.messageID+"/artifacts/0/download", nil)
	req.Header.Set("Origin", s.origin)
	req.Header.Set("Authorization", "Embed "+s.publish)
	req.Header.Set("X-Embed-Session", s.sig)
	w := httptest.NewRecorder()
	s.engine.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, "generated report\n", w.Body.String())
	require.Contains(t, w.Header().Get("Content-Disposition"), "attachment")
}
