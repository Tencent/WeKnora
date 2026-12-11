package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/datasource/connector/feishu/core"
	"github.com/Tencent/WeKnora/internal/datasource/connector/feishu/drive"
	"github.com/Tencent/WeKnora/internal/datasource/connector/feishu/wiki"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type countingFeishuSettingsRepo struct {
	*feishuSettingRepo
	getCalls atomic.Int64
}

func (r *countingFeishuSettingsRepo) Get(ctx context.Context, key string) (*types.SystemSetting, error) {
	if key == feishuAppSetting {
		r.getCalls.Add(1)
	}
	return r.feishuSettingRepo.Get(ctx, key)
}

func TestFeishuPersonalService_DatasourceAppConfigAndIsolation(t *testing.T) {
	s, baseRepo := feishuFixture(t)
	countingRepo := &countingFeishuSettingsRepo{feishuSettingRepo: baseRepo}
	s.settings = countingRepo

	admin := context.WithValue(personalUser("A"), types.SystemAdminContextKey, true)

	// 1. Save datasource_enabled independently with user_oauth disabled and NO redirect_uri.
	require.NoError(t, s.SaveApp(admin, &FeishuAppConfig{
		AuthMode:          string(types.FeishuUserOAuth),
		AppID:             "cli_platform_app",
		Secret:            "platform-secret-v1",
		RedirectURI:       "",
		Enabled:           false,
		DatasourceEnabled: true,
		DisplayName:       "",
	}))

	// Verify public DatasourceAppInfo hides AppID/Secret and defaults display name.
	info := s.DatasourceAppInfo(context.Background())
	assert.True(t, info.Enabled)
	assert.Equal(t, DefaultFeishuAppDisplayName, info.DisplayName)
	infoJSON, err := json.Marshal(info)
	require.NoError(t, err)
	assert.NotContains(t, string(infoJSON), "cli_platform_app")
	assert.NotContains(t, string(infoJSON), "platform-secret-v1")

	// Verify worker resolution without any user context succeeds and decrypts config.
	creds, err := s.ResolveDatasourceCredentials(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "cli_platform_app", creds.AppID)
	assert.Equal(t, "platform-secret-v1", creds.AppSecret)
	assert.Equal(t, DefaultFeishuAppDisplayName, creds.DisplayName)

	// Verify personal OAuth / import status remains disabled and unaffected.
	status := s.Status(personalUser("A"))
	assert.Equal(t, false, status["available"])

	// 2. Enable V2 personal + application capabilities under FEISHU_ACCESS_V2_ENABLED=1,
	// then toggle datasource_enabled and display_name and ensure V2 versions NEVER churn.
	t.Setenv("FEISHU_ACCESS_V2_ENABLED", "1")
	require.NoError(t, s.SaveApp(admin, &FeishuAppConfig{
		AuthMode:    string(types.FeishuUserOAuth),
		AppID:       "cli_platform_app",
		Secret:      "platform-secret-v1",
		RedirectURI: "https://knowhub.example/feishu/callback",
		Enabled:     true,
		Capabilities: &types.FeishuAccessCapabilities{
			PersonalEnabled:    true,
			ApplicationEnabled: true,
		},
		DatasourceEnabled: false,
		DisplayName:       DefaultFeishuAppDisplayName,
	}))
	beforeCfg, err := s.app(context.Background())
	require.NoError(t, err)
	statusBefore := s.Status(personalUser("A"))
	assert.Equal(t, true, statusBefore["available"])
	capsBefore, ok := statusBefore["capabilities"].(map[string]bool)
	require.True(t, ok)
	assert.True(t, capsBefore["personal_enabled"])

	// Toggle only datasource_enabled and display_name with blank Secret (preserved).
	require.NoError(t, s.SaveApp(admin, &FeishuAppConfig{
		AuthMode:    string(types.FeishuUserOAuth),
		AppID:       "cli_platform_app",
		RedirectURI: "https://knowhub.example/feishu/callback",
		Enabled:     true,
		Capabilities: &types.FeishuAccessCapabilities{
			PersonalEnabled:    true,
			ApplicationEnabled: true,
		},
		DatasourceEnabled: true,
		DisplayName:       "企业知识助手（自定义名称）",
	}))
	afterCfg, err := s.app(context.Background())
	require.NoError(t, err)
	assert.Equal(t, beforeCfg.Version, afterCfg.Version,
		"toggling datasource_enabled must not churn Version")
	assert.Equal(t, beforeCfg.PersonalVersion, afterCfg.PersonalVersion,
		"toggling datasource_enabled must not churn PersonalVersion")
	assert.Equal(t, beforeCfg.ApplicationVersion, afterCfg.ApplicationVersion,
		"toggling datasource_enabled must not churn ApplicationVersion")
	assert.Equal(t, "platform-secret-v1", afterCfg.Secret)
	assert.Equal(t, "企业知识助手（自定义名称）", afterCfg.DisplayName)

	// 3. Disabling datasource_enabled breaks ResolveDatasourceCredentials immediately
	// without affecting personal Status.
	require.NoError(t, s.SaveApp(admin, &FeishuAppConfig{
		AuthMode:    string(types.FeishuUserOAuth),
		AppID:       "cli_platform_app",
		RedirectURI: "https://knowhub.example/feishu/callback",
		Enabled:     true,
		Capabilities: &types.FeishuAccessCapabilities{
			PersonalEnabled:    true,
			ApplicationEnabled: true,
		},
		DatasourceEnabled: false,
		DisplayName:       DefaultFeishuAppDisplayName,
	}))
	_, err = s.ResolveDatasourceCredentials(context.Background())
	require.ErrorIs(t, err, core.ErrSystemFeishuAppDisabled)
	assert.False(t, s.DatasourceAppInfo(context.Background()).Enabled)
	assert.Equal(t, true, s.Status(personalUser("A"))["available"])

	// 4. Secret rotation takes effect immediately on next ResolveDatasourceCredentials call.
	require.NoError(t, s.SaveApp(admin, &FeishuAppConfig{
		AuthMode:    string(types.FeishuApplicationGrant),
		AppID:       "cli_platform_app",
		Secret:      "platform-secret-v2",
		RedirectURI: "https://knowhub.example/feishu/callback",
		Enabled:     true,
		Capabilities: &types.FeishuAccessCapabilities{
			PersonalEnabled:    true,
			ApplicationEnabled: true,
		},
		DatasourceEnabled: true,
		DisplayName:       DefaultFeishuAppDisplayName,
	}))
	rotated, err := s.ResolveDatasourceCredentials(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "platform-secret-v2", rotated.AppSecret)

	// 5. Scoped N+1 check against DB-backed settings repository: 6 resolves in one scope hit settings.Get once.
	countingRepo.getCalls.Store(0)
	runCtx := core.WithSystemCredentialScope(context.Background())
	cfgSys := &types.DataSourceConfig{
		Type:     types.ConnectorTypeFeishu,
		Settings: map[string]interface{}{"credential_source": types.CredentialSourceSystem},
	}
	for i := 0; i < 6; i++ {
		parsed, parseErr := core.ParseFeishuConfigWithProvider(runCtx, cfgSys, core.RegionFeishu, s)
		require.NoError(t, parseErr)
		assert.Equal(t, "platform-secret-v2", parsed.AppSecret)
	}
	assert.Equal(t, int64(1), countingRepo.getCalls.Load(), "single sync scope must read settings DB once (no N+1)")
}

func TestFeishuPersonalService_TestAppDetailedAndNoSecretLeak(t *testing.T) {
	s, _ := feishuFixture(t)
	admin := context.WithValue(personalUser("A"), types.SystemAdminContextKey, true)

	var expectedSecret atomic.Value
	expectedSecret.Store("detailed-secret-v1")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			AppID     string `json:"app_id"`
			AppSecret string `json:"app_secret"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		want, _ := expectedSecret.Load().(string)
		if req.AppSecret != want {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"code":10014,"msg":"invalid secret"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"tenant_access_token":"tok-1","expire":7200}`))
	}))
	t.Cleanup(srv.Close)

	s.newClient = func(cfg *core.Config) *core.Client {
		cp := *cfg
		cp.BaseURL = srv.URL
		return core.NewClient(&cp)
	}

	require.NoError(t, s.SaveApp(admin, &FeishuAppConfig{
		AuthMode:          string(types.FeishuUserOAuth),
		AppID:             "cli_detailed_test",
		Secret:            "detailed-secret-v1",
		Enabled:           false,
		DatasourceEnabled: true,
		DisplayName:       "文档小助手（CSBU知识库）",
	}))

	res, err := s.TestAppDetailed(admin)
	require.NoError(t, err)
	assert.True(t, res.Valid)
	assert.True(t, res.CredentialsValid)
	assert.False(t, res.APIPermissionsVerified, "token check must never claim API permissions are verified")
	assert.False(t, res.ResourceAccessVerified, "token check must never claim resource ACLs are verified")
	assert.Equal(t, "文档小助手（CSBU知识库）", res.DisplayName)
	assert.True(t, res.DatasourceEnabled)

	expectedSecret.Store("other-secret")
	_, failErr := s.TestAppDetailed(admin)
	require.Error(t, failErr)
	assert.NotContains(t, failErr.Error(), "detailed-secret-v1")
}

func TestDataSourceService_FeishuSystemAppAndAtomicSwitch(t *testing.T) {
	t.Setenv("FEISHU_LEGACY_SYNC_SUSPENDED", "false")

	feishuSvc, _ := feishuFixture(t)
	fixture := newSQLiteDataSourceDeleteFixture(t)
	admin := context.WithValue(personalUser("A"), types.SystemAdminContextKey, true)

	const (
		platformAppID  = "cli_platform_shared"
		platformSecret = "platform-secret-atomic"
		customAppID    = "cli_custom_atomic"
		customSecret   = "custom-secret-atomic"
	)

	var allowPlatform atomic.Bool
	allowPlatform.Store(true)
	var allowCustom atomic.Bool
	allowCustom.Store(true)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			AppID     string `json:"app_id"`
			AppSecret string `json:"app_secret"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		valid := (req.AppID == platformAppID && req.AppSecret == platformSecret && allowPlatform.Load()) ||
			(req.AppID == customAppID && req.AppSecret == customSecret && allowCustom.Load())
		if !valid {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"code":10014,"msg":"invalid credentials"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"tenant_access_token":"atomic-tok","expire":7200}`))
	}))
	t.Cleanup(srv.Close)

	require.NoError(t, feishuSvc.SaveApp(admin, &FeishuAppConfig{
		AuthMode:          string(types.FeishuUserOAuth),
		AppID:             platformAppID,
		Secret:            platformSecret,
		Enabled:           false,
		DatasourceEnabled: true,
		DisplayName:       DefaultFeishuAppDisplayName,
	}))

	wikiRegion := core.Region{
		ConnectorType: types.ConnectorTypeFeishu,
		OpenBaseURL:   srv.URL,
		WebBaseURL:    core.RegionFeishu.WebBaseURL,
		Label:         "Feishu",
	}
	driveRegion := core.Region{
		ConnectorType: types.ConnectorTypeFeishuDrive,
		OpenBaseURL:   srv.URL,
		WebBaseURL:    core.RegionFeishuDrive.WebBaseURL,
		Label:         "FeishuDrive",
	}
	registry := datasource.NewConnectorRegistry()
	require.NoError(t, registry.Register(wiki.NewConnectorWithCredentials(wikiRegion, feishuSvc)))
	require.NoError(t, registry.Register(drive.NewDriveConnectorWithCredentials(driveRegion, feishuSvc)))
	require.NoError(t, registry.Register(wiki.NewConnector(core.RegionLark)))
	require.NoError(t, registry.Register(drive.NewDriveConnector(core.RegionLarkDrive)))

	kbSvc := &processSyncKBService{
		kb: &types.KnowledgeBase{ID: "kb-sys", TenantID: 1, Name: "Sys KB"},
	}
	dsSvc := &DataSourceService{
		dsRepo:            fixture.dsRepo,
		syncLogRepo:       fixture.syncLogRepo,
		kbService:         kbSvc,
		connectorRegistry: registry,
		scheduler:         fixture.scheduler,
	}

	t.Run("wiki and drive share system provider and persist zero secrets", func(t *testing.T) {
		for _, connType := range []string{types.ConnectorTypeFeishu, types.ConnectorTypeFeishuDrive} {
			cfgBytes, err := json.Marshal(&types.DataSourceConfig{
				Type:        connType,
				ResourceIDs: []string{"res-1"},
				Settings:    map[string]interface{}{"credential_source": types.CredentialSourceSystem},
			})
			require.NoError(t, err)
			created, err := dsSvc.CreateDataSource(context.Background(), &types.DataSource{
				TenantID:        1,
				KnowledgeBaseID: "kb-sys",
				Name:            "sys-" + connType,
				Type:            connType,
				Status:          types.DataSourceStatusActive,
				Config:          types.JSON(cfgBytes),
			})
			require.NoError(t, err)

			rawRow, err := fixture.dsRepo.FindByID(context.Background(), created.ID)
			require.NoError(t, err)
			assert.NotContains(t, string(rawRow.Config), platformSecret)
			assert.NotContains(t, string(rawRow.Config), platformAppID)
			assert.Contains(t, string(rawRow.Config), types.CredentialSourceSystem)

			// Update metadata with empty or {credential_source:"system"} works.
			for _, credPayload := range []map[string]interface{}{
				nil,
				{"credential_source": types.CredentialSourceSystem},
			} {
				updCfg, err := json.Marshal(&types.DataSourceConfig{
					Type:        connType,
					ResourceIDs: []string{"res-1", "res-2"},
					Credentials: credPayload,
					Settings:    map[string]interface{}{"credential_source": types.CredentialSourceSystem},
				})
				require.NoError(t, err)
				_, err = dsSvc.UpdateDataSource(context.Background(), &types.DataSource{
					ID:              created.ID,
					TenantID:        1,
					KnowledgeBaseID: "kb-sys",
					Name:            "renamed-" + connType,
					Type:            connType,
					Config:          types.JSON(updCfg),
				})
				require.NoError(t, err)
			}

			// Regular PUT/DELETE credentials and PUT mode switch must be rejected.
			_, err = dsSvc.UpdateDataSourceCredentials(context.Background(), created.ID, map[string]interface{}{
				"app_id": customAppID, "app_secret": customSecret,
			})
			require.Error(t, err)
			require.Error(t, dsSvc.ClearDataSourceCredentials(context.Background(), created.ID))

			sneakyCfg, _ := json.Marshal(&types.DataSourceConfig{
				Type:        connType,
				Credentials: map[string]interface{}{"app_id": customAppID, "app_secret": customSecret},
				Settings:    map[string]interface{}{"credential_source": types.CredentialSourceSystem},
			})
			_, err = dsSvc.UpdateDataSource(context.Background(), &types.DataSource{
				ID: created.ID, TenantID: 1, KnowledgeBaseID: "kb-sys", Type: connType, Config: types.JSON(sneakyCfg),
			})
			require.Error(t, err)

			dropModeCfg, _ := json.Marshal(&types.DataSourceConfig{Type: connType, ResourceIDs: []string{"res-1"}})
			_, err = dsSvc.UpdateDataSource(context.Background(), &types.DataSource{
				ID: created.ID, TenantID: 1, KnowledgeBaseID: "kb-sys", Type: connType, Config: types.JSON(dropModeCfg),
			})
			require.Error(t, err)
		}
	})

	t.Run("atomic switch preserves original datasource on validation failure", func(t *testing.T) {
		customBlob, err := (&types.DataSourceConfig{
			Type:        types.ConnectorTypeFeishu,
			ResourceIDs: []string{"space-custom"},
			Credentials: map[string]interface{}{
				"app_id":     customAppID,
				"app_secret": customSecret,
				"base_url":   srv.URL,
			},
		}).ToJSON()
		require.NoError(t, err)
		dsCustom, err := dsSvc.CreateDataSource(context.Background(), &types.DataSource{
			TenantID:        1,
			KnowledgeBaseID: "kb-sys",
			Name:            "atomic-ds",
			Type:            types.ConnectorTypeFeishu,
			Status:          types.DataSourceStatusActive,
			Config:          customBlob,
		})
		require.NoError(t, err)

		// Disable platform app and try atomic custom -> system: must fail and keep custom credentials intact.
		require.NoError(t, feishuSvc.SaveApp(admin, &FeishuAppConfig{
			AuthMode:          string(types.FeishuUserOAuth),
			AppID:             platformAppID,
			Enabled:           false,
			DatasourceEnabled: false,
		}))
		_, err = dsSvc.SwitchDataSourceCredentialMode(context.Background(), dsCustom.ID, "system", nil)
		require.Error(t, err)

		persisted, err := fixture.dsRepo.FindByID(context.Background(), dsCustom.ID)
		require.NoError(t, err)
		parsed, err := persisted.ParseConfig()
		require.NoError(t, err)
		assert.False(t, parsed.UsesSystemFeishu(types.ConnectorTypeFeishu))
		assert.Equal(t, customAppID, parsed.Credentials["app_id"])
		assert.Equal(t, customSecret, parsed.Credentials["app_secret"])

		// Re-enable platform app -> atomic custom -> system succeeds and clears old custom secret.
		require.NoError(t, feishuSvc.SaveApp(admin, &FeishuAppConfig{
			AuthMode:          string(types.FeishuUserOAuth),
			AppID:             platformAppID,
			Enabled:           false,
			DatasourceEnabled: true,
		}))
		switchedSys, err := dsSvc.SwitchDataSourceCredentialMode(context.Background(), dsCustom.ID, "system", nil)
		require.NoError(t, err)
		parsedSys, err := switchedSys.ParseConfig()
		require.NoError(t, err)
		assert.True(t, parsedSys.UsesSystemFeishu(types.ConnectorTypeFeishu))
		assert.Empty(t, parsedSys.Credentials)
		rawAfterSys, err := fixture.dsRepo.FindByID(context.Background(), dsCustom.ID)
		require.NoError(t, err)
		assert.NotContains(t, string(rawAfterSys.Config), utils.EncPrefix)
		assert.Equal(t, []string{"space-custom"}, parsedSys.ResourceIDs, "resource_ids must survive mode switch")

		// Atomic system -> custom with invalid custom creds fails and leaves system mode unchanged.
		allowCustom.Store(false)
		_, err = dsSvc.SwitchDataSourceCredentialMode(
			context.Background(), dsCustom.ID, "custom", map[string]interface{}{
				"app_id":     customAppID,
				"app_secret": customSecret,
				"base_url":   srv.URL,
			})
		require.Error(t, err)
		stillSys, err := fixture.dsRepo.FindByID(context.Background(), dsCustom.ID)
		require.NoError(t, err)
		stillParsed, err := stillSys.ParseConfig()
		require.NoError(t, err)
		assert.True(t, stillParsed.UsesSystemFeishu(types.ConnectorTypeFeishu))
		assert.Empty(t, stillParsed.Credentials)

		// Fix custom creds -> atomic system -> custom succeeds and stores new encrypted creds cleanly.
		allowCustom.Store(true)
		switchedCustom, err := dsSvc.SwitchDataSourceCredentialMode(
			context.Background(), dsCustom.ID, "custom", map[string]interface{}{
				"app_id":     customAppID,
				"app_secret": customSecret,
				"base_url":   srv.URL,
			})
		require.NoError(t, err)
		parsedCustom, err := switchedCustom.ParseConfig()
		require.NoError(t, err)
		assert.False(t, parsedCustom.UsesSystemFeishu(types.ConnectorTypeFeishu))
		assert.Equal(t, customAppID, parsedCustom.Credentials["app_id"])
		assert.Equal(t, customSecret, parsedCustom.Credentials["app_secret"])
	})

	t.Run("mode switch survives a failed follow-up config update without scope drift", func(t *testing.T) {
		// The frontend commits the credential-mode switch before the main data
		// source PUT. If that PUT fails, the row keeps the new mode while the
		// switch has already preserved resource_ids — mode and scope must stay
		// mutually consistent rather than half-applied.
		customBlob, err := (&types.DataSourceConfig{
			Type:        types.ConnectorTypeFeishu,
			ResourceIDs: []string{"space-keep"},
			Credentials: map[string]interface{}{
				"app_id":     customAppID,
				"app_secret": customSecret,
				"base_url":   srv.URL,
			},
		}).ToJSON()
		require.NoError(t, err)
		dsAfterFailedSave, err := dsSvc.CreateDataSource(context.Background(), &types.DataSource{
			TenantID:        1,
			KnowledgeBaseID: "kb-sys",
			Name:            "mode-then-failed-save",
			Type:            types.ConnectorTypeFeishu,
			Status:          types.DataSourceStatusActive,
			Config:          customBlob,
		})
		require.NoError(t, err)

		_, err = dsSvc.SwitchDataSourceCredentialMode(
			context.Background(), dsAfterFailedSave.ID, "system", nil)
		require.NoError(t, err)

		// The follow-up PUT carries the new selection but an invalid parser
		// override, so validation rejects it before persistence. The body is
		// marshalled directly, as an HTTP client would send it: ToJSON already
		// refuses invalid overrides, and this test needs the request to reach
		// UpdateDataSource's own validation instead.
		rejectedBlob, err := json.Marshal(map[string]interface{}{
			"type":         types.ConnectorTypeFeishu,
			"resource_ids": []string{"space-keep", "space-new"},
			"settings": map[string]interface{}{
				"credential_source":                   types.CredentialSourceSystem,
				types.FeishuDocumentParserSettingsKey: map[string]interface{}{"": map[string]interface{}{}},
			},
		})
		require.NoError(t, err)
		_, err = dsSvc.UpdateDataSource(context.Background(), &types.DataSource{
			ID:              dsAfterFailedSave.ID,
			TenantID:        1,
			KnowledgeBaseID: "kb-sys",
			Type:            types.ConnectorTypeFeishu,
			Config:          types.JSON(rejectedBlob),
		})
		require.Error(t, err)

		persisted, err := fixture.dsRepo.FindByID(context.Background(), dsAfterFailedSave.ID)
		require.NoError(t, err)
		parsed, err := persisted.ParseConfig()
		require.NoError(t, err)
		assert.True(t, parsed.UsesSystemFeishu(types.ConnectorTypeFeishu),
			"the committed mode switch must remain in effect")
		assert.Equal(t, []string{"space-keep"}, parsed.ResourceIDs,
			"a failed follow-up update must not half-apply the new scope")
		assert.Empty(t, parsed.Credentials, "system mode stores no secrets")
	})

	t.Run("lark rejects mode switch and ValidateCredentials system mode", func(t *testing.T) {
		err := dsSvc.ValidateCredentials(context.Background(), types.ConnectorTypeLark, map[string]interface{}{
			"credential_source": types.CredentialSourceSystem,
		})
		require.Error(t, err)

		larkBlob, _ := (&types.DataSourceConfig{
			Type: types.ConnectorTypeLark,
			Credentials: map[string]interface{}{
				"app_id":     "cli_lark_only",
				"app_secret": "lark_sec",
			},
		}).ToJSON()
		larkDS := &types.DataSource{
			ID:              "ds-lark-switch",
			TenantID:        1,
			KnowledgeBaseID: "kb-sys",
			Name:            "lark-source",
			Type:            types.ConnectorTypeLark,
			Config:          larkBlob,
		}
		require.NoError(t, fixture.dsRepo.Create(context.Background(), larkDS))
		_, err = dsSvc.SwitchDataSourceCredentialMode(context.Background(), larkDS.ID, "system", nil)
		require.Error(t, err)
	})

	t.Run("personal OAuth import regression remains functional alongside datasource app", func(t *testing.T) {
		s, _ := feishuFixture(t)
		require.NoError(t, s.SaveApp(admin, &FeishuAppConfig{
			AuthMode:          string(types.FeishuUserOAuth),
			AppID:             "cli_test",
			RedirectURI:       "https://knowhub.example/feishu/callback",
			Enabled:           true,
			DatasourceEnabled: true,
			DisplayName:       DefaultFeishuAppDisplayName,
		}))
		// Ensure both user_oauth connect status and personal import record path continue working.
		require.NoError(t, s.db.Create(&types.FeishuConnection{
			UserID: "A",
			AppID:  "cli_test",
			OpenID: "open-A",
			Tokens: func() string {
				tok, _ := sealFeishu(feishuTokens{UserID: "A", Access: "acc-ok", Refresh: "ref-ok"})
				return tok
			}(),
			ExpiresAt:        time.Now().Add(time.Hour),
			RefreshExpiresAt: time.Now().Add(24 * time.Hour),
		}).Error)
		st := s.Status(personalUser("A"))
		assert.Equal(t, true, st["available"])
		assert.Equal(t, true, st["connected"])
		_ = strings.Contains
		_ = errors.Is
	})
}
