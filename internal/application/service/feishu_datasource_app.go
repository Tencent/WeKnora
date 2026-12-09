package service

import (
	"context"
	"strings"

	"github.com/Tencent/WeKnora/internal/datasource/connector/feishu/core"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

var _ core.SystemCredentialProvider = (*FeishuPersonalService)(nil)

// ResolveDatasourceCredentials resolves and decrypts the platform-managed Feishu app
// credentials for mainland Feishu data source connectors (feishu, feishu_drive).
//
// This method does not depend on any current login user context so background sync workers
// can resolve credentials seamlessly. It reads directly from encrypted system_settings on
// every call so secret rotations and datasource_enabled toggles take effect immediately
// (while sync jobs reuse the resolved result within one run via core.WithSystemCredentialScope).
func (s *FeishuPersonalService) ResolveDatasourceCredentials(
	ctx context.Context,
) (*core.SystemAppCredentials, error) {
	if s == nil || s.settings == nil {
		return nil, core.ErrSystemFeishuAppUnavailable
	}
	if len(utils.GetAESKey()) != 32 {
		return nil, core.ErrSystemFeishuAppUnavailable
	}
	cfg, err := s.app(ctx)
	if err != nil {
		if err.Error() == "feishu_app_not_configured" {
			return nil, core.ErrSystemFeishuAppNotConfigured
		}
		return nil, core.ErrSystemFeishuAppUnavailable
	}
	if !cfg.DatasourceEnabled {
		return nil, core.ErrSystemFeishuAppDisabled
	}
	if strings.TrimSpace(cfg.AppID) == "" || cfg.Secret == "" {
		return nil, core.ErrSystemFeishuAppNotConfigured
	}
	return &core.SystemAppCredentials{
		AppID:       strings.TrimSpace(cfg.AppID),
		AppSecret:   cfg.Secret,
		DisplayName: cfg.EffectiveDisplayName(),
	}, nil
}

// DatasourceAppInfo returns non-sensitive public metadata for the platform-managed Feishu
// data source application. Never exposes AppID or AppSecret.
func (s *FeishuPersonalService) DatasourceAppInfo(ctx context.Context) types.DataSourceSystemAccountInfo {
	if s == nil || s.settings == nil {
		return types.DataSourceSystemAccountInfo{
			Enabled:     false,
			DisplayName: DefaultFeishuAppDisplayName,
		}
	}
	cfg, err := s.app(ctx)
	if err != nil {
		return types.DataSourceSystemAccountInfo{
			Enabled:     false,
			DisplayName: DefaultFeishuAppDisplayName,
		}
	}
	return types.DataSourceSystemAccountInfo{
		Enabled:     cfg.DatasourceAvailable(),
		DisplayName: cfg.EffectiveDisplayName(),
	}
}
