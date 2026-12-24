package router

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/database"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/modelgov"
	"github.com/Tencent/WeKnora/internal/models/vlm"
	"github.com/Tencent/WeKnora/internal/tracing/langfuse"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const (
	governancePolicy    = "/api/v1/model-governance/policy"
	governanceUsage     = "/api/v1/model-governance/usage"
	governancePlatform  = "/api/v1/system/admin/model-usage"
	governancePrincipal = "中文访客ID:64b31541-d422-4afe-8f18-df0085c9cbe1:846067f6-5c39-4d7b-8fb3-24a0c5ca3256"
)

type governanceAPI struct {
	db     *gorm.DB
	router *gin.Engine
	users  interfaces.UserService
	keys   interfaces.TenantAPIKeyService
}

func newGovernanceAPI(t *testing.T) *governanceAPI {
	t.Helper()
	path := filepath.Join(t.TempDir(), "governance.db")
	require.NoError(t, database.RunMigrationsWithOptions("", database.MigrationOptions{SQLiteDBPath: path}))
	db, err := database.OpenSQLite(path, nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, database.CloseDB(db)) })
	require.NoError(t, db.Create(&[]types.Tenant{{ID: 41, Name: "甲"}, {ID: 42, Name: "乙"}}).Error)

	// Exercise the real JWT and key paths with tenant role enforcement in log-only mode.
	enforce := false
	cfg := &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &enforce}}
	tenants := service.NewTenantService(repository.NewTenantRepository(db), nil, nil)
	members := service.NewTenantMemberService(repository.NewTenantMemberRepository(db), nil, nil, nil)
	users := service.NewUserService(cfg, repository.NewUserRepository(db),
		repository.NewAuthTokenRepository(db), tenants, members, nil)
	keys := service.NewTenantAPIKeyService(repository.NewTenantAPIKeyRepository(db))
	g := newRBACGuards(cfg, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	router := gin.New()
	router.Use(middleware.ErrorHandler(), middleware.Auth(tenants, users, members, keys, cfg))
	v1 := router.Group("/api/v1", g.apiKeyAuthorizer.Middleware())
	svc := modelgov.New(db, repository.NewModelRepository(db))
	RegisterModelGovernance(v1, handler.NewModelGovernanceHandler(svc, members, cfg), g)
	return &governanceAPI{db, router, users, keys}
}

func (a *governanceAPI) jwt(t *testing.T, name string, tenant uint64, role types.TenantRole, system bool) http.Header {
	t.Helper()
	user := types.User{
		ID: name, Username: name, Email: name + "@example.org", TenantID: tenant,
		IsActive: true, IsSystemAdmin: system,
	}
	require.NoError(t, a.db.Create(&user).Error)
	require.NoError(t, a.db.Create(&types.TenantMember{UserID: name, TenantID: tenant, Role: role}).Error)
	token, _, err := a.users.GenerateTokens(t.Context(), &user)
	require.NoError(t, err)
	return http.Header{"Authorization": {"Bearer " + token}}
}

func (a *governanceAPI) request(
	t *testing.T, headers http.Header, method, path string, body any, want int,
) []byte {
	t.Helper()
	var payload bytes.Buffer
	if body != nil {
		require.NoError(t, json.NewEncoder(&payload).Encode(body))
	}
	req := httptest.NewRequest(method, path, &payload)
	req.Header = headers.Clone()
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	a.router.ServeHTTP(res, req)
	require.Equal(t, want, res.Code, "%s %s: %s", method, path, res.Body.String())
	return res.Body.Bytes()
}

func governanceData[T any](t *testing.T, body []byte) T {
	t.Helper()
	var reply struct {
		Success bool
		Data    T
	}
	require.NoError(t, json.Unmarshal(body, &reply))
	require.True(t, reply.Success)
	return reply.Data
}

func TestModelGovernanceAuthorization(t *testing.T) {
	api := newGovernanceAPI(t)
	viewer := api.jwt(t, "viewer", 41, types.TenantRoleViewer, false)
	suspended := api.jwt(t, "suspended", 41, types.TenantRoleAdmin, false)
	require.NoError(t, api.db.Model(&types.TenantMember{}).Where("user_id = ?", "suspended").
		Update("status", types.TenantMemberStatusSuspended).Error)
	key, err := api.keys.CreateAPIKey(t.Context(), interfaces.TenantAPIKeyCreateRequest{
		Name: "full-access", TenantID: 41, FullAccess: true,
	})
	require.NoError(t, err)
	platformKey, err := api.keys.CreateAPIKey(t.Context(), interfaces.TenantAPIKeyCreateRequest{
		Name: "audit", ScopeType: types.APIKeyScopePlatform,
		Capabilities: []string{string(types.APIKeyCapabilitySystemAuditRead)},
	})
	require.NoError(t, err)
	api.request(t, http.Header{}, http.MethodGet, governancePolicy, nil, http.StatusUnauthorized)
	for name, headers := range map[string]http.Header{
		"viewer":          viewer,
		"suspended admin": suspended,
		"tenant key":      {"X-Api-Key": {key.Token}},
		"platform key":    {"X-Api-Key": {platformKey.Token}, "X-Tenant-Id": {"41"}},
	} {
		t.Run(name, func(t *testing.T) {
			change := modelgov.Policy{TenantID: 41}
			api.request(t, headers, http.MethodGet, governancePolicy, nil, http.StatusForbidden)
			api.request(t, headers, http.MethodPut, governancePolicy, change, http.StatusForbidden)
			api.request(t, headers, http.MethodGet, governanceUsage, nil, http.StatusForbidden)
			api.request(t, headers, http.MethodGet, governancePlatform, nil, http.StatusForbidden)
		})
	}
}

func TestModelGovernancePolicy(t *testing.T) {
	api := newGovernanceAPI(t)
	admin := api.jwt(t, "admin", 41, types.TenantRoleAdmin, false)
	other := api.jwt(t, "other", 42, types.TenantRoleAdmin, false)
	read := func(auth http.Header) modelgov.Policy {
		t.Helper()
		body := api.request(t, auth, http.MethodGet, governancePolicy, nil, http.StatusOK)
		return governanceData[modelgov.Policy](t, body)
	}
	initial := read(admin)
	require.Equal(t, uint64(41), initial.TenantID)
	require.Zero(t, initial.Revision)
	change := initial
	change.Budgets = []modelgov.Budget{{
		Scope: "principal", Target: governancePrincipal, Period: "day",
		Metric: "tokens", Limit: 1000, WarnPercent: 80, Block: true,
	}}
	spoofed := change
	spoofed.TenantID = 42
	api.request(t, admin, http.MethodPut, governancePolicy, spoofed, http.StatusForbidden)
	unknown := map[string]any{"tenant_id": 41, "revision": 0, "budget": change.Budgets}
	api.request(t, admin, http.MethodPut, governancePolicy, unknown, http.StatusBadRequest)
	require.Equal(t, initial, read(admin))
	require.Zero(t, read(other).Revision)

	result := api.request(t, admin, http.MethodPut, governancePolicy, change, http.StatusOK)
	change.Revision++
	require.Equal(t, change, governanceData[modelgov.Policy](t, result))
	api.request(t, admin, http.MethodPut, governancePolicy, initial, http.StatusConflict)
	require.Equal(t, change, read(admin))
	require.Empty(t, read(other).Budgets)
}

func TestModelGovernanceUsage(t *testing.T) {
	api := newGovernanceAPI(t)
	admin := api.jwt(t, "admin", 41, types.TenantRoleAdmin, false)
	system := api.jwt(t, "system", 41, types.TenantRoleViewer, true)
	const window = "?from=2026-01-01&until=2026-01-02"
	// Both workspaces use the same built-in model on the same day and in the same currency.
	event := modelgov.Event{
		ID: "first", CallID: "first", TenantID: 41, Principal: governancePrincipal, Day: "2026-01-01",
		ModelID: "shared", PrimaryID: "shared", Currency: "CNY", TotalTokens: 12, Status: "success",
	}
	other := event
	other.ID, other.CallID, other.TenantID = "other", "other", 42
	other.Principal, other.TotalTokens = "乙空间用户", 91
	require.NoError(t, api.db.Create(&[]modelgov.Event{event, other}).Error)
	require.NoError(t, api.db.Create(&modelgov.Circuit{
		TenantID: 42, ModelID: "other-model", Failures: 2, UntilMS: time.Now().Add(time.Hour).UnixMilli(),
	}).Error)

	spoofed := admin.Clone()
	spoofed.Set("X-Tenant-ID", "42")
	api.request(t, spoofed, http.MethodGet, governanceUsage+window, nil, http.StatusForbidden)
	api.request(t, admin, http.MethodGet, governanceUsage+"?group=tenant_id", nil, http.StatusBadRequest)
	path := governanceUsage + window + "&tenant_id=42&group=principal&model=shared"
	raw := api.request(t, admin, http.MethodGet, path, nil, http.StatusOK)
	require.NotContains(t, string(raw), other.Principal)
	report := governanceData[modelgov.Report](t, raw)
	require.Equal(t, uint64(41), report.TenantID)
	require.Equal(t, []modelgov.Event{event}, report.Recent)
	require.Empty(t, report.Circuits)
	require.Equal(t, []modelgov.Totals{{
		Key: governancePrincipal, Currency: "CNY", Calls: 1, TotalTokens: 12,
	}}, report.Groups)
	require.Len(t, report.Daily, 1)
	require.Equal(t, int64(12), report.Daily[0].TotalTokens)

	api.request(t, admin, http.MethodGet, governancePlatform, nil, http.StatusForbidden)
	api.request(t, system, http.MethodGet, governanceUsage+window, nil, http.StatusForbidden)
	raw = api.request(t, system, http.MethodGet, governancePlatform+window+"&group=principal", nil, http.StatusOK)
	require.NotContains(t, string(raw), event.Principal)
	require.NotContains(t, string(raw), other.Principal)
	totals := governanceData[modelgov.Report](t, raw)
	require.Empty(t, totals.Recent)
	require.Empty(t, totals.Balances)
	require.Empty(t, totals.Circuits)
	require.ElementsMatch(t, []modelgov.Totals{
		{Key: "41", Currency: "CNY", Calls: 1, TotalTokens: 12},
		{Key: "42", Currency: "CNY", Calls: 1, TotalTokens: 91},
	}, totals.Groups)
	require.Len(t, totals.Daily, 1)
	require.Equal(t, int64(103), totals.Daily[0].TotalTokens)
}

func TestModelGovernanceTaskAttribution(t *testing.T) {
	payload := []byte(`{
 "knowledge_base_id":"知识库",
 "knowledge_id":"doc",
 "model_activity":{"source":"automation","channel_id":"ch","automation_id":"auto","task_id":"run"}
 }`)
	ctx := taskActivity(t.Context(), asynq.NewTask("document:process", payload), "job")
	require.True(t, types.IsBackgroundTask(ctx))
	require.Equal(t, types.ModelActivity{
		Source: "automation", ChannelID: "ch", KBID: "知识库",
		DocumentID: "doc", AutomationID: "auto", TaskID: "run",
	}, types.ModelActivityFromContext(ctx))

	// A Wiki job batches items from different sources and has its own identity.
	handler := backgroundTaskMiddleware()(asynq.HandlerFunc(func(ctx context.Context, _ *asynq.Task) error {
		require.Equal(t, types.ModelActivity{Source: "wiki", KBID: "知识库"}, types.ModelActivityFromContext(ctx))
		return nil
	}))
	require.NoError(t, handler.ProcessTask(t.Context(), asynq.NewTask(types.TypeWikiIngest, payload)))
}

type documentVision struct{ vlm.VLM }

func (documentVision) PredictWithOptions(
	context.Context, [][]byte, string, *vlm.PredictOptions,
) (string, error) {
	return "文本", nil
}

func TestModelGovernanceUploadAndSharedWorker(t *testing.T) {
	api := newGovernanceAPI(t)
	svc := modelgov.New(api.db, repository.NewModelRepository(api.db))
	model := svc.Vision(41, &types.Model{ID: "ocr"}, documentVision{})
	ctx := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(41))
	ctx = types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: "用户甲"})
	ctx = types.WithAuditAPIKey(ctx, types.AuditAPIKey{ID: 73, Name: "private"})
	_, err := svc.Save(ctx, modelgov.Policy{TenantID: 41, Budgets: []modelgov.Budget{
		{Scope: "api_key", Target: "73", Period: "day", Metric: "calls", Limit: 1, Block: true, WarnPercent: 80},
	}})
	require.NoError(t, err)
	payload := types.DocumentProcessPayload{TenantID: 41, KnowledgeBaseID: "kb", KnowledgeID: "doc"}
	langfuse.InjectTracing(ctx, &payload)
	data, err := json.Marshal(payload)
	require.NoError(t, err)
	require.NotContains(t, string(data), "private")
	handler := backgroundTaskMiddleware()(asynq.HandlerFunc(func(job context.Context, _ *asynq.Task) error {
		_, ok := types.PrincipalFromContext(job)
		require.False(t, ok)
		_, ok = types.TenantAPIKeyScopeFromContext(job)
		require.False(t, ok)
		job = types.WithExecutionTenant(job, 41)
		_, err := model.Predict(job, nil, "read")
		return err
	}))
	task := asynq.NewTask(types.TypeDocumentProcess, data)
	require.NoError(t, handler.ProcessTask(t.Context(), task))
	require.ErrorIs(t, handler.ProcessTask(t.Context(), task), modelgov.ErrBudget)
	r, err := svc.Usage(ctx, 41, modelgov.Filter{})
	require.NoError(t, err)
	require.Len(t, r.Recent, 2)
	for _, e := range r.Recent {
		require.Equal(t, "web_user:用户甲", e.Principal)
		require.Equal(t, "73", e.APIKeyID)
		require.Nil(t, e.Origin)
	}

	shared := types.WithCaller(ctx, types.Caller{TenantID: 42})
	faq := types.FAQImportPayload{
		TenantID: 41, KBID: "kb", Initiator: types.TaskInitiator{UserID: "foreign", APIKeyID: 73},
	}
	langfuse.InjectTracing(shared, &faq)
	data, err = json.Marshal(faq)
	require.NoError(t, err)
	job := taskActivity(t.Context(), asynq.NewTask("faq:import", data), "task")
	job = types.WithExecutionTenant(faq.Initiator.Apply(job), 41)
	_, err = model.Predict(job, nil, "faq")
	require.NoError(t, err)
	r, err = svc.Usage(ctx, 41, modelgov.Filter{})
	require.NoError(t, err)
	require.Len(t, r.Recent, 3)
	for _, e := range r.Recent {
		if e.Source == "shared" {
			require.Empty(t, e.Principal)
			require.Empty(t, e.APIKeyID)
			return
		}
	}
	t.Fatal("expected the shared FAQ import to remain anonymous")
}
