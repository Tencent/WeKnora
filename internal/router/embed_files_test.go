package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// embedFilesAgentService answers for exactly one agent, which is all
// EmbedChannelService needs to resolve the channel's KB selection.
type embedFilesAgentService struct {
	interfaces.CustomAgentService
	agent *types.CustomAgent
}

func (s embedFilesAgentService) GetAgentByID(_ context.Context, id string) (*types.CustomAgent, error) {
	if s.agent != nil && s.agent.ID == id {
		return s.agent, nil
	}
	return nil, nil
}

func (s embedFilesAgentService) GetSuggestedQuestions(
	context.Context, string, []string, []string, []types.TagScope, int,
) ([]types.SuggestedQuestion, error) {
	return nil, nil
}

func embedFilesRouter(
	t *testing.T,
	db *gorm.DB,
	ch *types.EmbedChannel,
	catalog interfaces.ResourceCatalog,
) *gin.Engine {
	t.Helper()
	return embedFilesRouterWithMembers(t, db, ch, catalog, nil)
}

func embedFilesRouterWithMembers(
	t *testing.T,
	db *gorm.DB,
	ch *types.EmbedChannel,
	catalog interfaces.ResourceCatalog,
	members access.KBMemberLookup,
) *gin.Engine {
	t.Helper()
	return embedFilesRouterForMode(t, db, ch, catalog, "selected", members)
}

func embedFilesRouterForMode(
	t *testing.T,
	db *gorm.DB,
	ch *types.EmbedChannel,
	catalog interfaces.ResourceCatalog,
	mode string,
	members access.KBMemberLookup,
) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	embedSvc := service.NewEmbedChannelService(
		repository.NewEmbedChannelRepository(db),
		embedFilesAgentService{agent: &types.CustomAgent{
			ID:       ch.AgentID,
			TenantID: ch.TenantID,
			Config:   types.CustomAgentConfig{KBSelectionMode: mode, KnowledgeBases: []string{"kb-1"}},
		}},
		nil,
		nil,
		members,
	)
	return embedFilesEngine(t, embedSvc, ch, catalog, members)
}

func embedFilesEngine(
	t *testing.T,
	embedSvc interfaces.EmbedChannelService,
	ch *types.EmbedChannel,
	catalog interfaces.ResourceCatalog,
	members ...access.KBMemberLookup,
) *gin.Engine {
	var kbMembers access.KBMemberLookup
	if len(members) > 0 {
		kbMembers = members[0]
	}
	t.Helper()
	engine := gin.New()
	engine.Use(middleware.ErrorHandler())
	engine.GET("/api/v1/embed/:channel_id/files", func(c *gin.Context) {
		ctx := context.WithValue(c.Request.Context(), types.EmbedChannelContextKey, ch)
		ctx = context.WithValue(ctx, types.TenantInfoContextKey, &types.Tenant{
			ID: ch.TenantID,
			StorageEngineConfig: &types.StorageEngineConfig{
				DefaultProvider: "local",
				// A relative prefix keeps the local service's baseDir join
				// valid; absolute prefixes are joined onto baseDir again.
				Local: &types.LocalEngineConfig{PathPrefix: "."},
			},
		})
		c.Request = c.Request.WithContext(ctx)
		newEmbedFileServeHandler(embedSvc, nil, nil, kbMembers, catalog)(c)
	})
	return engine
}

func embedFilesGet(t *testing.T, engine *gin.Engine, channelID, filePath string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet,
		"/api/v1/embed/"+channelID+"/files?file_path="+filePath, nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	return w
}

// TestEmbedFilesServesOnlyChannelBoundKnowledgeFiles pins the fix for the
// public embed file proxy: a publish token used to be enough to download any
// stored object in the channel's workspace, and the response was publicly
// cacheable. Files must now be bound into a KB the channel's agent can
// retrieve from, and every response must stay private.
func TestEmbedFilesServesOnlyChannelBoundKnowledgeFiles(t *testing.T) {
	baseDir := t.TempDir()
	t.Setenv("LOCAL_STORAGE_BASE_DIR", baseDir)
	const tenant = uint64(7)
	const channelID = "ch-portal"

	db, err := gorm.Open(sqlite.Open("file:embed-files-route?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&types.StoredResource{}, &types.ResourceBinding{},
		&types.KnowledgeBase{}, &types.Knowledge{}, &types.EmbedChannel{},
	))

	ch := &types.EmbedChannel{ID: channelID, TenantID: tenant, AgentID: "agent-portal", Enabled: true}
	require.NoError(t, db.Create(ch).Error)

	catalog := service.NewResourceCatalog(repository.NewResourceRepository(db))
	ctx := context.Background()
	require.NoError(t, db.Create(&types.KnowledgeBase{ID: "kb-1", TenantID: tenant}).Error)
	require.NoError(t, db.Create(&types.Knowledge{
		ID: "doc-1", TenantID: tenant, KnowledgeBaseID: "kb-1", Type: "file",
	}).Error)

	bound, err := catalog.Register(ctx, tenant, "local://7/exports/chart.png", interfaces.ResourceRegistration{})
	require.NoError(t, err)
	require.NoError(t, catalog.Bind(ctx, bound, types.ResourceOwnerKnowledge, "doc-1", "extracted_image"))
	unbound, err := catalog.Register(ctx, tenant, "local://7/exports/private.png", interfaces.ResourceRegistration{})
	require.NoError(t, err)

	for _, physical := range []string{"7/exports/chart.png", "7/exports/private.png"} {
		full := filepath.Join(baseDir, physical)
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte("png"), 0o644))
	}

	engine := embedFilesRouter(t, db, ch, catalog)

	okResponse := embedFilesGet(t, engine, channelID, bound)
	require.Equal(t, http.StatusOK, okResponse.Code, okResponse.Body.String())
	require.Equal(t, "private, no-store", okResponse.Header().Get("Cache-Control"),
		"an embed response is scoped to one publish token and must never be publicly cacheable")

	require.Equal(t, http.StatusForbidden, embedFilesGet(t, engine, channelID, unbound).Code,
		"a same-workspace object that is not bound to a readable KB must not be served")
	require.Equal(t, http.StatusNotFound,
		embedFilesGet(t, engine, channelID, "local://7/exports/unregistered.png").Code,
		"a provider path the catalog does not know is never served by guesswork")
	require.Equal(t, http.StatusBadRequest,
		embedFilesGet(t, engine, channelID, "local://7/../etc/passwd").Code)

	// A members-only KB must not be servable through the anonymous proxy. With
	// an explicit `selected` scope the channel can serve nothing, so every file
	// is denied (403). With an `all` scope the file is evaluated against the
	// tenant-wide binding list: its only binding is members-only, which is a
	// 404 — indistinguishable from a missing file (design §2.4).
	restricted := &embedFilesMembers{membersOnly: map[string]bool{"kb-1": true}}
	require.Equal(t, http.StatusForbidden, embedFilesGet(t,
		embedFilesRouterWithMembers(t, db, ch, catalog, restricted), channelID, bound).Code)
	require.Equal(t, http.StatusNotFound, embedFilesGet(t,
		embedFilesRouterForMode(t, db, ch, catalog, "all", restricted), channelID, bound).Code,
		"members-only KB files are indistinguishable from missing files on the embed surface")
}

// embedFilesMembers marks KBs as members-only for the anonymous embed proxy.
type embedFilesMembers struct {
	membersOnly map[string]bool
	err         error
}

func (m *embedFilesMembers) LoadKBACL(_ context.Context, kbID string) (*types.KBAccessRecord, error) {
	if m.err != nil {
		return nil, m.err
	}
	visibility := types.KBVisibilityTenant
	if m.membersOnly[kbID] {
		visibility = types.KBVisibilityMembers
	}
	return &types.KBAccessRecord{ID: kbID, TenantID: 7, Visibility: visibility}, nil
}

func (m *embedFilesMembers) MemberRole(context.Context, string, string) (types.OrgMemberRole, error) {
	return "", nil
}

func (m *embedFilesMembers) MemberKBIDs(context.Context, uint64, string) ([]string, error) {
	return nil, nil
}

// TestEmbedFilesDeniesWhenChannelCannotServeFiles covers an agent that selects
// no KB: the proxy must refuse everything rather than fall back to the tenant.
func TestEmbedFilesDeniesWhenChannelCannotServeFiles(t *testing.T) {
	t.Setenv("LOCAL_STORAGE_BASE_DIR", t.TempDir())
	const tenant = uint64(9)
	ch := &types.EmbedChannel{ID: "ch-closed", TenantID: tenant, AgentID: "agent-closed"}

	svc := &closedEmbedChannelService{}
	engine := embedFilesEngine(t, svc, ch, nil)
	require.Equal(t, http.StatusForbidden,
		embedFilesGet(t, engine, ch.ID, "resource://AAAAAAAAAAAAAAAAAAAAAA").Code)
}

type closedEmbedChannelService struct {
	interfaces.EmbedChannelService
}

func (*closedEmbedChannelService) EmbedFileScope(context.Context, *types.EmbedChannel) types.EmbedFileScope {
	return types.EmbedFileScope{}
}
