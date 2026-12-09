package core

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

type stubSystemCredProvider struct {
	calls atomic.Int64
	creds *SystemAppCredentials
	err   error
}

func (p *stubSystemCredProvider) ResolveDatasourceCredentials(
	_ context.Context,
) (*SystemAppCredentials, error) {
	p.calls.Add(1)
	if p.err != nil {
		return nil, p.err
	}
	if p.creds == nil {
		return nil, ErrSystemFeishuAppNotConfigured
	}
	cp := *p.creds
	return &cp, nil
}

func TestParseFeishuConfigWithProvider(t *testing.T) {
	t.Run("system mode resolves mainland feishu wiki and drive", func(t *testing.T) {
		provider := &stubSystemCredProvider{
			creds: &SystemAppCredentials{
				AppID:       "cli_test_platform_app",
				AppSecret:   "test_platform_secret_value",
				DisplayName: "文档小助手（CSBU知识库）",
			},
		}
		for _, region := range []Region{RegionFeishu, RegionFeishuDrive} {
			cfg := &types.DataSourceConfig{
				Type: region.ConnectorType,
				Settings: map[string]interface{}{
					"credential_source": types.CredentialSourceSystem,
				},
			}
			got, err := ParseFeishuConfigWithProvider(context.Background(), cfg, region, provider)
			if err != nil {
				t.Fatalf("%s: unexpected error: %v", region.Label, err)
			}
			if got.AppID != "cli_test_platform_app" || got.AppSecret != "test_platform_secret_value" {
				t.Fatalf("%s: unexpected resolved creds: %+v", region.Label, got.AppID)
			}
			if got.GetBaseURL() != region.OpenBaseURL {
				t.Fatalf("%s: base URL = %q, want %q", region.Label, got.GetBaseURL(), region.OpenBaseURL)
			}
		}
	})

	t.Run("custom mode continues using datasource credentials without calling provider", func(t *testing.T) {
		provider := &stubSystemCredProvider{
			creds: &SystemAppCredentials{AppID: "cli_platform", AppSecret: "platform_secret"},
		}
		cfg := &types.DataSourceConfig{
			Type: types.ConnectorTypeFeishu,
			Credentials: map[string]interface{}{
				"app_id":     "cli_custom_user",
				"app_secret": "custom_user_secret",
			},
		}
		got, err := ParseFeishuConfigWithProvider(context.Background(), cfg, RegionFeishu, provider)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if provider.calls.Load() != 0 {
			t.Fatalf("expected 0 provider calls in custom mode, got %d", provider.calls.Load())
		}
		if got.AppID != "cli_custom_user" || got.AppSecret != "custom_user_secret" {
			t.Fatalf("expected custom app credentials, got app_id=%q", got.AppID)
		}
	})

	t.Run("fails explicitly without silent fallback when provider disabled or nil", func(t *testing.T) {
		cfg := &types.DataSourceConfig{
			Type:     types.ConnectorTypeFeishu,
			Settings: map[string]interface{}{"credential_source": types.CredentialSourceSystem},
		}
		_, err := ParseFeishuConfigWithProvider(context.Background(), cfg, RegionFeishu, nil)
		if !errors.Is(err, ErrSystemFeishuAppUnavailable) {
			t.Fatalf("expected ErrSystemFeishuAppUnavailable, got %v", err)
		}
		disabled := &stubSystemCredProvider{err: ErrSystemFeishuAppDisabled}
		_, err = ParseFeishuConfigWithProvider(context.Background(), cfg, RegionFeishu, disabled)
		if !errors.Is(err, ErrSystemFeishuAppDisabled) {
			t.Fatalf("expected ErrSystemFeishuAppDisabled, got %v", err)
		}
		notConfigured := &stubSystemCredProvider{err: ErrSystemFeishuAppNotConfigured}
		_, err = ParseFeishuConfigWithProvider(
			context.Background(), cfg, RegionFeishuDrive, notConfigured,
		)
		if !errors.Is(err, ErrSystemFeishuAppNotConfigured) {
			t.Fatalf("expected ErrSystemFeishuAppNotConfigured, got %v", err)
		}
	})

	t.Run("rejects system mode mixed with custom secrets", func(t *testing.T) {
		provider := &stubSystemCredProvider{
			creds: &SystemAppCredentials{AppID: "cli_platform", AppSecret: "platform_secret"},
		}
		cfg := &types.DataSourceConfig{
			Type:        types.ConnectorTypeFeishu,
			Settings:    map[string]interface{}{"credential_source": types.CredentialSourceSystem},
			Credentials: map[string]interface{}{"app_secret": "injected_secret"},
		}
		_, err := ParseFeishuConfigWithProvider(context.Background(), cfg, RegionFeishu, provider)
		if !errors.Is(err, ErrSystemFeishuCustomCredentialsConflict) {
			t.Fatalf("expected conflict error, got %v", err)
		}
		if provider.calls.Load() != 0 {
			t.Fatalf("expected 0 provider calls on rejected conflict, got %d", provider.calls.Load())
		}
	})

	t.Run("lark connectors never use mainland platform app", func(t *testing.T) {
		provider := &stubSystemCredProvider{
			creds: &SystemAppCredentials{AppID: "cli_mainland", AppSecret: "mainland_secret"},
		}
		for _, region := range []Region{RegionLark, RegionLarkDrive} {
			cfg := &types.DataSourceConfig{
				Type:     region.ConnectorType,
				Settings: map[string]interface{}{"credential_source": types.CredentialSourceSystem},
			}
			_, err := ParseFeishuConfigWithProvider(context.Background(), cfg, region, provider)
			if !errors.Is(err, ErrSystemFeishuNotSupportedForRegion) {
				t.Fatalf("%s: expected ErrSystemFeishuNotSupportedForRegion, got %v", region.Label, err)
			}
			if provider.calls.Load() != 0 {
				t.Fatalf("%s: mainland provider must not be called", region.Label)
			}
		}
	})
}

func TestWithSystemCredentialScope_PreventsNPlusOneAndSupportsRotation(t *testing.T) {
	provider := &stubSystemCredProvider{
		creds: &SystemAppCredentials{AppID: "cli_v1", AppSecret: "secret_v1"},
	}
	cfg := &types.DataSourceConfig{
		Type:     types.ConnectorTypeFeishu,
		Settings: map[string]interface{}{"credential_source": types.CredentialSourceSystem},
	}

	// Single sync run scope: 10 parses only invoke provider once.
	run1Ctx := WithSystemCredentialScope(context.Background())
	for i := 0; i < 10; i++ {
		got, err := ParseFeishuConfigWithProvider(run1Ctx, cfg, RegionFeishu, provider)
		if err != nil {
			t.Fatalf("run1 parse %d: %v", i, err)
		}
		if got.AppSecret != "secret_v1" {
			t.Fatalf("run1 parse %d: got %q, want secret_v1", i, got.AppSecret)
		}
	}
	if provider.calls.Load() != 1 {
		t.Fatalf("expected exactly 1 provider call inside sync scope (no N+1), got %d", provider.calls.Load())
	}

	// Rotate secret: next sync run immediately picks up secret_v2.
	provider.creds = &SystemAppCredentials{AppID: "cli_v1", AppSecret: "secret_v2"}
	run2Ctx := WithSystemCredentialScope(context.Background())
	got2, err := ParseFeishuConfigWithProvider(run2Ctx, cfg, RegionFeishuDrive, provider)
	if err != nil {
		t.Fatalf("run2 parse: %v", err)
	}
	if got2.AppSecret != "secret_v2" {
		t.Fatalf("expected rotated secret_v2, got %q", got2.AppSecret)
	}
	if provider.calls.Load() != 2 {
		t.Fatalf("expected 2 total calls after second sync run, got %d", provider.calls.Load())
	}

	// Disable platform app: next sync run fails immediately without stale cache fallback.
	provider.err = ErrSystemFeishuAppDisabled
	run3Ctx := WithSystemCredentialScope(context.Background())
	_, err = ParseFeishuConfigWithProvider(run3Ctx, cfg, RegionFeishu, provider)
	if !errors.Is(err, ErrSystemFeishuAppDisabled) {
		t.Fatalf("expected immediate disable detection in next run, got %v", err)
	}
}

func TestRefreshTenantAccessTokenAndPingBypassCache(t *testing.T) {
	var allow atomic.Bool
	allow.Store(true)
	var hits atomic.Int64

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/open-apis/auth/v3/tenant_access_token/internal" {
			http.NotFound(w, r)
			return
		}
		hits.Add(1)
		if !allow.Load() {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(ApiResponse{Code: 10014, Msg: "secret revoked"})
			return
		}
		_ = json.NewEncoder(w).Encode(TokenResponse{
			ApiResponse:       ApiResponse{Code: 0},
			TenantAccessToken: "live-tok-1",
			Expire:            7200,
		})
	}))
	t.Cleanup(srv.Close)

	cfg := &Config{
		AppID:     "cli_refresh_cache_test",
		AppSecret: "secret_refresh_cache_test",
		BaseURL:   srv.URL,
	}
	if err := NewClient(cfg).Ping(context.Background()); err != nil {
		t.Fatalf("initial Ping: %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 HTTP call after initial Ping, got %d", hits.Load())
	}

	// Normal GetTenantAccessToken still uses cache.
	tok, err := NewClient(cfg).GetTenantAccessToken(context.Background())
	if err != nil || tok != "live-tok-1" {
		t.Fatalf("expected cached token, got tok=%q err=%v", tok, err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected cached GetTenantAccessToken not to hit server, got %d hits", hits.Load())
	}

	// Revoke server-side secret -> Ping / RefreshTenantAccessToken must fail live.
	allow.Store(false)
	if err := NewClient(cfg).Ping(context.Background()); err == nil {
		t.Fatal("expected Ping to detect revoked secret live instead of returning cached token")
	}
	if hits.Load() != 2 {
		t.Fatalf("expected live server call on Ping, got %d hits", hits.Load())
	}
	if _, err := NewClient(cfg).RefreshTenantAccessToken(context.Background()); err == nil {
		t.Fatal("expected RefreshTenantAccessToken to detect revoked secret live")
	}
	if hits.Load() != 3 {
		t.Fatalf("expected live server call on RefreshTenantAccessToken, got %d hits", hits.Load())
	}
}
