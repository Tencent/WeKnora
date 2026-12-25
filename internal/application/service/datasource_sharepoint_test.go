package service

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

type rotatingSharePoint struct{ draftTestConnector }

func (c rotatingSharePoint) Validate(ctx context.Context, cfg *types.DataSourceConfig) error {
	if cfg.SaveRefreshToken == nil {
		return datasource.ErrInvalidConfig
	}
	old := cfg.Credentials["refresh_token"].(string)
	return cfg.SaveRefreshToken(ctx, old, old+"-new")
}

func (c rotatingSharePoint) Preview(ctx context.Context, cfg *types.DataSourceConfig) (types.ResourcePreview, error) {
	return types.ResourcePreview{Scanned: len(cfg.ResourceIDs)}, c.Validate(ctx, cfg)
}

func sharePointFixture(t *testing.T, delegated bool) (*DataSourceService, *sqliteDataSourceDeleteFixture) {
	t.Helper()
	t.Setenv("SYSTEM_AES_KEY", strings.Repeat("a", 32))
	f := newSQLiteDataSourceDeleteFixture(t)
	cfg := types.DataSourceConfig{
		Type: types.ConnectorTypeSharePoint, ResourceIDs: []string{"d"},
		Credentials: map[string]any{"site_url": "https://example.sharepoint.com", "client_secret": "secret"},
	}
	def := draftTestConnector{connectorType: cfg.Type}
	registry := datasource.NewConnectorRegistry()
	if delegated {
		delete(cfg.Credentials, "client_secret")
		cfg.Credentials["auth_mode"] = "delegated"
		cfg.Credentials["refresh_token"] = "token"
		require.NoError(t, registry.Register(rotatingSharePoint{def}))
	} else {
		require.NoError(t, registry.Register(def))
	}
	var err error
	f.ds.Type = cfg.Type
	f.ds.Config, err = cfg.ToJSON()
	require.NoError(t, err)
	f.ds.LastSyncCursor = types.JSON(`{"checkpoint":1}`)
	f.ds.LastSyncResult = types.JSON(`{"created":7}`)
	require.NoError(t, f.dsRepo.Update(t.Context(), f.ds))
	return &DataSourceService{dsRepo: f.dsRepo, syncLogRepo: f.syncLogRepo, scheduler: f.scheduler, connectorRegistry: registry}, f
}

func TestSharePointPreservesCiphertextAndClearsUnreadableSecrets(t *testing.T) {
	s, f := sharePointFixture(t, false)
	ctx := t.Context()
	before := f.ds.Config
	_, err := s.UpdateDataSourceCredentials(ctx, f.ds.ID, map[string]any{
		"site_url": "https://example.sharepoint.com", "auth_mode": "delegated", "refresh_token": "token",
	})
	require.ErrorIs(t, err, datasource.ErrInvalidConfig)
	t.Setenv("SYSTEM_AES_KEY", strings.Repeat("b", 32))
	update := *f.ds
	update.Name = "new name"
	update.Config = nil
	saved, err := s.UpdateDataSource(ctx, &update)
	require.NoError(t, err)
	require.Equal(t, before, saved.Config)
	require.Equal(t, f.ds.LastSyncResult, saved.LastSyncResult)
	require.NoError(t, s.ClearDataSourceCredentials(ctx, saved.ID))
	stored, err := f.dsRepo.FindByID(ctx, saved.ID)
	require.NoError(t, err)
	cfg, err := stored.ParseConfig()
	require.NoError(t, err)
	require.Empty(t, cfg.Credentials)
	require.Equal(t, types.DataSourceStatusPaused, stored.Status)
	require.Zero(t, f.scheduler.EntryCount())
}

func TestSharePointRotationDoesNotCommitPreviewSettingsOrCancelSync(t *testing.T) {
	s, f := sharePointFixture(t, true)
	ctx := t.Context()
	base := f.ds.Config
	require.NoError(t, s.ValidateConnection(ctx, f.ds.ID))
	preview, err := s.PreviewResources(ctx, f.ds.ID, []string{"other", "extra"}, map[string]any{"include_extensions": "pdf"})
	require.NoError(t, err)
	require.Equal(t, 2, preview.Scanned)
	stored, err := f.dsRepo.FindByID(ctx, f.ds.ID)
	require.NoError(t, err)
	require.NotEqual(t, base, stored.Config)
	require.True(t, sameSharePointConfig(base, stored.Config))
	cfg, err := stored.ParseConfig()
	require.NoError(t, err)
	require.Equal(t, "token-new-new", cfg.Credentials["refresh_token"])
	require.Equal(t, []string{"d"}, cfg.ResourceIDs)
	require.Empty(t, cfg.Settings)
	require.Equal(t, f.ds.LastSyncCursor, stored.LastSyncCursor)
	require.ErrorIs(t, f.dsRepo.PatchSyncSettings(ctx, f.ds, base, []string{"config"}), types.ErrDataSourceSettingsConflict)
}

func TestSharePointReauthorizationRestoresOnlyInterruptedSchedules(t *testing.T) {
	for _, status := range []string{types.DataSourceStatusError, types.DataSourceStatusPaused} {
		t.Run(status, func(t *testing.T) {
			s, f := sharePointFixture(t, true)
			ctx := t.Context()
			f.ds.Status = status
			f.ds.ErrorMessage = datasource.ErrReauthorize.Error()
			require.NoError(t, f.dsRepo.Update(ctx, f.ds))
			f.scheduler.Remove(f.ds.ID)
			updated, err := s.UpdateDataSourceCredentials(ctx, f.ds.ID, map[string]any{
				"site_url": "https://example.sharepoint.com", "auth_mode": "delegated", "refresh_token": "replacement",
			})
			require.NoError(t, err)
			stored, err := f.dsRepo.FindByID(ctx, updated.ID)
			require.NoError(t, err)
			cfg, err := stored.ParseConfig()
			require.NoError(t, err)
			require.Equal(t, "replacement-new", cfg.Credentials["refresh_token"])
			require.False(t, sameSharePointConfig(f.ds.Config, stored.Config))
			if status == types.DataSourceStatusPaused {
				require.Equal(t, status, stored.Status)
				require.Zero(t, f.scheduler.EntryCount())
			} else {
				require.Equal(t, types.DataSourceStatusActive, stored.Status)
				require.Empty(t, stored.ErrorMessage)
				require.Equal(t, 1, f.scheduler.EntryCount())
			}
		})
	}
}

func TestSharePointAppCredentialRotationRecoversNonReauthError(t *testing.T) {
	s, f := sharePointFixture(t, false)
	ctx := t.Context()
	f.ds.Status = types.DataSourceStatusError
	f.ds.ErrorMessage = datasource.ErrInvalidCredentials.Error()
	require.NoError(t, f.dsRepo.Update(ctx, f.ds))
	f.scheduler.Remove(f.ds.ID)

	updated, err := s.UpdateDataSourceCredentials(ctx, f.ds.ID, map[string]any{
		"site_url": "https://example.sharepoint.com", "client_secret": "rotated-secret",
	})
	require.NoError(t, err)
	stored, err := f.dsRepo.FindByID(ctx, updated.ID)
	require.NoError(t, err)
	require.Equal(t, types.DataSourceStatusActive, stored.Status)
	require.Empty(t, stored.ErrorMessage)
	require.Equal(t, 1, f.scheduler.EntryCount())
}

func TestSharePointPermanentErrorExcludesCanceled(t *testing.T) {
	require.False(t, permanentSharePointError(context.Canceled))
	require.True(t, permanentSharePointError(datasource.ErrInvalidCredentials))
	require.True(t, permanentSharePointError(datasource.ErrPermissionDenied))
	require.True(t, permanentSharePointError(datasource.ErrInvalidConfig))
	require.True(t, permanentSharePointError(datasource.ErrResourceNotFound))
}

func TestSharePointTransientFailureKeepsSchedule(t *testing.T) {
	s, f := sharePointFixture(t, true)
	s.tenantRepo = &processSyncTenantRepo{}
	s.tagService = &processSyncTagService{}
	s.kbService = &processSyncKBService{kb: &types.KnowledgeBase{TenantID: f.ds.TenantID}}
	ctx := t.Context()
	f.ds.Status = types.DataSourceStatusActive
	f.ds.SyncMode = types.SyncModeIncremental
	f.ds.LastSyncCursor = types.JSON(`{"connector_cursor":{"delta:d":"previous"}}`)
	require.NoError(t, f.dsRepo.Update(ctx, f.ds))
	cfg, err := f.ds.ParseConfig()
	require.NoError(t, err)
	log := &types.SyncLog{DataSourceID: f.ds.ID, TenantID: f.ds.TenantID, Status: types.SyncLogStatusRunning}
	require.NoError(t, f.syncLogRepo.Create(ctx, log))
	sc := itemFailureStreamConnector{itemFailureConnector{err: fmt.Errorf("%w: token endpoint HTTP 502", datasource.ErrSharePointTransient)}}
	for attempt, status := range []string{types.SyncLogStatusRunning, types.SyncLogStatusFailed} {
		err := s.processSyncStreaming(types.WithTaskRetryMetadata(ctx, attempt, 1), sc, f.ds, log, cfg,
			types.DataSourceSyncPayload{}, false)
		require.ErrorIs(t, err, datasource.ErrFetchFailed)
		require.NotErrorIs(t, err, asynq.SkipRetry)
		entry, err := f.syncLogRepo.FindByID(ctx, log.ID)
		require.NoError(t, err)
		require.Equal(t, status, entry.Status)
		stored, err := f.dsRepo.FindByID(ctx, f.ds.ID)
		require.NoError(t, err)
		require.Equal(t, types.DataSourceStatusActive, stored.Status)
		require.JSONEq(t, `{"connector_cursor":{"delta:d":"previous"}}`, string(stored.LastSyncCursor))
	}
}

type retryOnlySharePointStream struct {
	draftTestConnector
	item types.FetchedItem
}

func (c retryOnlySharePointStream) FetchStream(
	ctx context.Context, _ *types.DataSourceConfig, old *types.SyncCursor, h datasource.StreamHandler,
) (*types.SyncCursor, error) {
	if err := h.Emit(ctx, c.item); err != nil {
		return nil, err
	}
	return &types.SyncCursor{ConnectorCursor: map[string]any{"delta:d": "next"}}, nil
}

func TestSharePointIncrementalRetryOnlyFailureStaysPartial(t *testing.T) {
	testSharePointPartialSync(t, types.JSON(`{"connector_cursor":{"delta:d":"prev"}}`), types.FetchedItem{
		ExternalID: "retry-file", Title: "bad.exe", FileName: "bad.exe", Content: []byte("x"),
	})
}

func TestSharePointMissingSelectionWithEmptySiblingStaysPartial(t *testing.T) {
	// Even without a previous cursor or any emitted healthy documents, a
	// surviving empty selection must still receive future scheduled imports.
	testSharePointPartialSync(t, nil, types.FetchedItem{
		ExternalID: "missing", Title: "d:gone",
		Metadata: map[string]string{"error": "not found", "error_reason_code": "sharepoint_selection_missing"},
	})
}

func testSharePointPartialSync(t *testing.T, cursor types.JSON, item types.FetchedItem) {
	t.Helper()
	s, f := sharePointFixture(t, false)
	s.tenantRepo = &processSyncTenantRepo{}
	s.tagService = &processSyncTagService{}
	s.kbService = &processSyncKBService{kb: &types.KnowledgeBase{TenantID: f.ds.TenantID}}
	ctx := t.Context()
	f.ds.Status = types.DataSourceStatusActive
	f.ds.SyncMode = types.SyncModeIncremental
	f.ds.LastSyncCursor = cursor
	require.NoError(t, f.dsRepo.Update(ctx, f.ds))

	cfg, err := f.ds.ParseConfig()
	require.NoError(t, err)
	syncLog := &types.SyncLog{
		DataSourceID: f.ds.ID, TenantID: f.ds.TenantID, Status: types.SyncLogStatusRunning,
	}
	require.NoError(t, f.syncLogRepo.Create(ctx, syncLog))

	sc := retryOnlySharePointStream{item: item}
	err = s.processSyncStreaming(ctx, sc, f.ds, syncLog, cfg, types.DataSourceSyncPayload{
		DataSourceID: f.ds.ID, TenantID: f.ds.TenantID, SyncLogID: syncLog.ID,
	}, false)
	require.NoError(t, err)

	stored, err := f.dsRepo.FindByID(ctx, f.ds.ID)
	require.NoError(t, err)
	require.Equal(t, types.DataSourceStatusActive, stored.Status)
	logEntry, err := f.syncLogRepo.FindByID(ctx, syncLog.ID)
	require.NoError(t, err)
	require.Equal(t, types.SyncLogStatusPartial, logEntry.Status)
	require.Equal(t, 1, logEntry.ItemsFailed)
}
