package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/datasource/connector/rss"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestRSSFeedAndHeaderEdit(t *testing.T) {
	utils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	feed := func() string {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			want := map[string]string{"/old": "original", "/same": "original", "/next": "new", "/public": ""}
			if r.Header.Get("X-Feed") != want[r.URL.Path] {
				http.Error(w, "wrong credentials", http.StatusUnauthorized)
				return
			}
			_, _ = fmt.Fprint(w, `<rss version="2.0"><channel><title>Sample</title></channel></rss>`)
		}))
		t.Cleanup(server.Close)
		return server.URL
	}
	first, second := feed(), feed()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "rss.db")), &gorm.Config{})
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	require.NoError(t, db.AutoMigrate(&types.DataSource{}))
	repo := repository.NewDataSourceRepository(db)
	kb := &stubKBServiceForDS{getByID: func(context.Context, string) (*types.KnowledgeBase, error) {
		return &types.KnowledgeBase{ID: "kb", TenantID: 1}, nil
	}}
	registry := datasource.NewConnectorRegistry()
	require.NoError(t, registry.Register(rss.NewConnector()))
	scheduler := datasource.NewScheduler(repo, nil, nil)
	svc := service.NewDataSourceService(repo, nil, nil, kb, nil, registry, scheduler, nil, nil, nil)
	ds := &types.DataSource{
		ID: "feeds", KnowledgeBaseID: "kb", TenantID: 1, Name: "before", Type: types.ConnectorTypeRSS,
		Status: types.DataSourceStatusActive, ErrorMessage: "sync state",
	}
	ds.Config, err = (&types.DataSourceConfig{
		Settings:    map[string]any{"feed_urls": first + "/old"},
		Credentials: map[string]any{"auth_headers": "X-Feed: original"},
	}).ToJSON()
	require.NoError(t, err)
	require.NoError(t, repo.Create(t.Context(), ds))
	h := NewDataSourceHandler(svc, kb)
	router := newDataSourceTestRouter(h)
	router.POST("/validate", h.ValidateCredentials)
	credentials := NewDataSourceCredentialsHandler(svc, kb)
	router.PUT("/datasource/:id/credentials", credentials.Put)
	router.DELETE("/datasource/:id/credentials/:field", credentials.DeleteField)
	keyKB := "kb"
	request := func(method, url string, body any, status int) {
		t.Helper()
		b, err := json.Marshal(body)
		require.NoError(t, err)
		w := httptest.NewRecorder()
		ctx := types.WithTenantAPIKeyScope(t.Context(), types.TenantAPIKeyScope{
			KnowledgeBaseIDs: types.StringArray{keyKB},
			Capabilities:     types.StringArray{string(types.APIKeyCapabilityManageDataSources)},
		})
		router.ServeHTTP(w, withDSCtx(httptest.NewRequestWithContext(ctx, method, url, bytes.NewReader(b)), 1))
		require.Equal(t, status, w.Code, w.Body.String())
		require.NotContains(t, w.Body.String(), "X-Feed")
	}
	check := func(name, url, header string) {
		t.Helper()
		got, err := repo.FindByID(t.Context(), ds.ID)
		require.NoError(t, err)
		cfg, err := got.ParseConfig()
		require.NoError(t, err)
		require.Equal(t, name, got.Name)
		require.Equal(t, "kb", got.KnowledgeBaseID)
		require.Equal(t, "sync state", got.ErrorMessage)
		require.Equal(t, url, cfg.Settings["feed_urls"])
		stored, _ := cfg.Credentials["auth_headers"].(string)
		require.Equal(t, header, stored)
	}
	// Probing an edit reuses headers only on the saved origin and never persists it.
	for _, url := range []string{first + "/same", second + "/public"} {
		request(http.MethodPost, "/validate", map[string]any{
			"type": "rss", "rss_source_id": ds.ID, "credentials": map[string]string{"feed_urls": url},
		}, http.StatusOK)
	}
	check("before", first+"/old", "X-Feed: original")
	save := func(url, headers string, status int) {
		t.Helper()
		request(http.MethodPut, "/datasource/feeds/credentials", map[string]any{"rss_update": map[string]any{
			"auth_headers": headers, "source": map[string]any{
				"type": "rss", "name": "after", "status": "active",
				"knowledge_base_id": "other", "error_message": "from editor",
				"config": map[string]any{"settings": map[string]any{"feed_urls": url}, "resource_ids": []string{url}},
			},
		}}, status)
	}
	keyKB = "other"
	save(second+"/next", "X-Feed: new", http.StatusForbidden)
	keyKB = "kb"
	check("before", first+"/old", "X-Feed: original")
	save(second+"/next", "X-Feed: rejected", http.StatusBadRequest)
	check("before", first+"/old", "X-Feed: original")
	for _, url := range []string{first + "/next", second + "/next"} {
		save(url, "X-Feed: new", http.StatusOK)
		check("after", url, "X-Feed: new")
	}
	// Before settings.feed_urls existed, feeds and headers shared the
	// credential map. Rotating or removing only the headers keeps the feeds.
	ds.Config, err = (&types.DataSourceConfig{Credentials: map[string]any{
		"feed_urls": second + "/next", "auth_headers": "X-Feed: previous",
	}}).ToJSON()
	require.NoError(t, err)
	require.NoError(t, repo.Update(t.Context(), ds))
	request(http.MethodPut, "/datasource/feeds/credentials", map[string]any{
		"credentials": map[string]string{"auth_headers": "X-Feed: new"},
	}, http.StatusOK)
	check("before", second+"/next", "X-Feed: new")
	require.NoError(t, repo.Update(t.Context(), ds))
	request(http.MethodDelete, "/datasource/feeds/credentials/credentials", nil, http.StatusNoContent)
	check("before", second+"/next", "")
}
