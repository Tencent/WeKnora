package core

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
)

var (
	// ErrSystemFeishuAppNotConfigured indicates that no platform-managed Feishu app is configured.
	ErrSystemFeishuAppNotConfigured = errors.New(
		"platform Feishu application is not configured; contact the system administrator",
	)
	// ErrSystemFeishuAppDisabled indicates that the platform-managed Feishu app is disabled for data sources.
	ErrSystemFeishuAppDisabled = errors.New(
		"platform Feishu application is disabled for data sources; contact the system administrator",
	)
	// ErrSystemFeishuAppUnavailable indicates that the platform-managed Feishu app cannot be resolved.
	ErrSystemFeishuAppUnavailable = errors.New(
		"platform Feishu application is unavailable; contact the system administrator",
	)
	// ErrSystemFeishuNotSupportedForRegion rejects using the mainland platform app on international Lark connectors.
	ErrSystemFeishuNotSupportedForRegion = errors.New(
		"platform Feishu application is only supported for mainland Feishu connectors, not Lark",
	)
	// ErrSystemFeishuCustomCredentialsConflict rejects mixing system credential markers with custom app secrets.
	ErrSystemFeishuCustomCredentialsConflict = errors.New(
		"system Feishu mode cannot be combined with custom app credentials",
	)
)

// SystemAppCredentials holds decrypted platform-managed Feishu app credentials.
// Callers must keep this purely in server memory and never expose AppSecret to clients or logs.
type SystemAppCredentials struct {
	AppID       string
	AppSecret   string
	DisplayName string
}

// SystemCredentialProvider resolves platform-managed Feishu app credentials on demand.
type SystemCredentialProvider interface {
	ResolveDatasourceCredentials(ctx context.Context) (*SystemAppCredentials, error)
}

type systemCredentialScopeKey struct{}

type systemCredentialScopeEntry struct {
	creds *SystemAppCredentials
	err   error
}

type systemCredentialScope struct {
	mu      sync.Mutex
	entries map[SystemCredentialProvider]systemCredentialScopeEntry
}

// WithSystemCredentialScope binds a single-run credential reuse scope to ctx.
// Within one sync execution, multiple ParseFeishuConfigWithProvider calls share
// the resolved credentials instead of repeating DB queries per document (avoiding N+1),
// while never retaining a long-lived process-wide secret cache across runs so secret
// rotations and disables take effect immediately on the next run.
func WithSystemCredentialScope(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, ok := ctx.Value(systemCredentialScopeKey{}).(*systemCredentialScope); ok {
		return ctx
	}
	return context.WithValue(ctx, systemCredentialScopeKey{}, &systemCredentialScope{
		entries: make(map[SystemCredentialProvider]systemCredentialScopeEntry),
	})
}

func resolveSystemCredentialsWithScope(
	ctx context.Context,
	provider SystemCredentialProvider,
) (*SystemAppCredentials, error) {
	if provider == nil {
		return nil, ErrSystemFeishuAppUnavailable
	}
	scope, hasScope := ctx.Value(systemCredentialScopeKey{}).(*systemCredentialScope)
	if hasScope && scope != nil {
		scope.mu.Lock()
		if cached, ok := scope.entries[provider]; ok {
			scope.mu.Unlock()
			if cached.err != nil {
				return nil, cached.err
			}
			if cached.creds == nil {
				return nil, ErrSystemFeishuAppUnavailable
			}
			copyCreds := *cached.creds
			return &copyCreds, nil
		}
		scope.mu.Unlock()
	}

	creds, err := provider.ResolveDatasourceCredentials(ctx)
	if err == nil && (creds == nil ||
		strings.TrimSpace(creds.AppID) == "" ||
		strings.TrimSpace(creds.AppSecret) == "") {
		creds = nil
		err = ErrSystemFeishuAppNotConfigured
	}
	if hasScope && scope != nil {
		scope.mu.Lock()
		var stored *SystemAppCredentials
		if creds != nil {
			copyCreds := *creds
			stored = &copyCreds
		}
		scope.entries[provider] = systemCredentialScopeEntry{creds: stored, err: err}
		scope.mu.Unlock()
	}
	if err != nil {
		return nil, err
	}
	copyCreds := *creds
	return &copyCreds, nil
}

// ParseFeishuConfigWithProvider extracts and validates Feishu/Lark configuration,
// resolving platform-managed system credentials via provider when credential_source=system.
//
// In system mode:
//   - Only mainland Feishu connectors (feishu, feishu_drive) are allowed.
//   - Custom credentials (app_id/app_secret/base_url) are rejected without silent fallback.
//   - BaseURL is locked to the mainland region.OpenBaseURL.
//   - If provider is nil or disabled/unconfigured, an explicit error is returned.
func ParseFeishuConfigWithProvider(
	ctx context.Context,
	config *types.DataSourceConfig,
	region Region,
	provider SystemCredentialProvider,
) (*Config, error) {
	if config == nil {
		return nil, errors.New("config is nil")
	}
	if err := config.ValidateFeishuCredentialMode(region.ConnectorType); err != nil {
		if region.ConnectorType == types.ConnectorTypeLark || region.ConnectorType == types.ConnectorTypeLarkDrive {
			return nil, errors.Join(ErrSystemFeishuNotSupportedForRegion, err)
		}
		return nil, errors.Join(ErrSystemFeishuCustomCredentialsConflict, err)
	}
	if !config.UsesSystemFeishu(region.ConnectorType) {
		return ParseFeishuConfig(config, region)
	}
	if ctx == nil {
		return nil, ErrSystemFeishuAppUnavailable
	}

	creds, err := resolveSystemCredentialsWithScope(ctx, provider)
	if err != nil {
		return nil, err
	}

	feishuConfig := Config{
		AppID:     strings.TrimSpace(creds.AppID),
		AppSecret: creds.AppSecret,
		BaseURL:   region.OpenBaseURL,
	}
	if config.Settings != nil {
		if tz, ok := config.Settings["timezone"].(string); ok {
			feishuConfig.Timezone = strings.TrimSpace(tz)
		}
	}
	if err := datasource.ValidateConnectorBaseURLWithResolver(
		feishuConfig.GetBaseURL(), newFeishuDNSResolver(),
	); err != nil {
		return nil, err
	}
	return &feishuConfig, nil
}
