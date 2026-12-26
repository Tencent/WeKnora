package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/google/uuid"
)

// Only whole libraries have a change feed with explicit file deletions.
func sharePointDeletionAllowed(mode string, ids []string) bool {
	if mode != types.SyncModeIncremental || len(ids) == 0 {
		return false
	}
	for _, id := range ids {
		if id == "" || strings.Contains(id, ":") {
			return false
		}
	}
	return true
}

// Never trust a client-supplied epoch. A fresh opt-in must first establish a
// baseline even if the switch went off and on between two scheduled runs.
func setSharePointDeletionPolicy(ds *types.DataSource, cfg, previous *types.DataSourceConfig) {
	cfg.SharePointDeletionEpoch = ""
	ds.SyncDeletions = ds.SyncDeletions && sharePointDeletionAllowed(ds.SyncMode, cfg.ResourceIDs)
	if !ds.SyncDeletions {
		return
	}
	if previous != nil && previous.SharePointDeletionEpoch != "" && slices.Equal(previous.ResourceIDs, cfg.ResourceIDs) {
		cfg.SharePointDeletionEpoch = previous.SharePointDeletionEpoch
	} else {
		cfg.SharePointDeletionEpoch = uuid.NewString()
	}
}

// Settings updates never take credentials from the client. Preserve their
// ciphertext even if a deployment can no longer decrypt the previous key.
func sharePointSettingsJSON(cfg *types.DataSourceConfig, stored types.JSON) (types.JSON, error) {
	var original types.DataSourceConfig
	if err := json.Unmarshal(stored, &original); err != nil {
		return nil, datasource.ErrInvalidConfig
	}
	out := *cfg
	out.Credentials = original.Credentials
	return json.Marshal(out)
}

func sharePointUpdateFields(ds, existing *types.DataSource) []string {
	fields := []string{"config", "sync_schedule", "sync_mode", "sync_deletions"}
	if ds.Name != "" {
		fields = append(fields, "name")
	}
	if ds.ConflictStrategy != "" {
		fields = append(fields, "conflict_strategy")
	}
	if ds.SyncLogRetentionDays > 0 {
		fields = append(fields, "sync_log_retention_days")
	}
	if ds.Status != "" && ds.Status != existing.Status {
		fields = append(fields, "status")
		if existing.Status == types.DataSourceStatusError && ds.Status == types.DataSourceStatusActive {
			ds.ErrorMessage = ""
			fields = append(fields, "error_message")
		}
	}
	return fields
}

// Only token rotation retains the ciphertext of every other credential.
// Reauthorizing (even as another user on the same site) replaces the full map.
func sameSharePointConfig(a, b types.JSON) bool {
	if bytes.Equal(a, b) {
		return true
	}
	var left, right types.DataSourceConfig
	if json.Unmarshal(a, &left) != nil || json.Unmarshal(b, &right) != nil {
		return false
	}
	if left.Credentials["refresh_token"] != nil && right.Credentials["refresh_token"] != nil {
		delete(left.Credentials, "refresh_token")
		delete(right.Credentials, "refresh_token")
	}
	return reflect.DeepEqual(left, right)
}

// Validation of a candidate stages rotated tokens on that candidate. Saved
// sources use a conditional write so browsing cannot undo a credential change.
func (s *DataSourceService) bindSharePointRefresh(ds *types.DataSource, cfg *types.DataSourceConfig, stored bool) {
	if ds.Type != types.ConnectorTypeSharePoint || cfg == nil || cfg.Credentials["auth_mode"] != datasource.SharePointDelegatedMode {
		return
	}
	cfg.SaveRefreshToken = func(ctx context.Context, previous, next string) error {
		if previous == "" || next == "" || cfg.Credentials["refresh_token"] != previous {
			return datasource.ErrSyncCanceled
		}
		var raw types.DataSourceConfig
		if json.Unmarshal(ds.Config, &raw) != nil || raw.Credentials == nil {
			return datasource.ErrInvalidConfig
		}
		encrypted, err := utils.EncryptAESGCMAlways(next, utils.GetAESKey())
		if err != nil {
			return err
		}
		raw.Credentials["refresh_token"] = encrypted
		updated := *ds
		updated.Config, err = json.Marshal(raw)
		if err != nil {
			return err
		}
		if stored {
			err = s.dsRepo.PatchSyncSettings(ctx, &updated, ds.Config, []string{"config"})
			if err != nil && !errors.Is(err, types.ErrDataSourceSettingsConflict) {
				return err
			}
			// Read back canonical database JSON. Concurrent readers may have
			// rotated the same token first. Never overwrite their newer value.
			current, err := s.dsRepo.FindSyncConfig(ctx, ds.ID)
			if err != nil {
				return err
			}
			if current == nil || current.TenantID != ds.TenantID || !sameSharePointConfig(current.Config, updated.Config) {
				return datasource.ErrSyncCanceled
			}
			updated.Config = current.Config
		}
		ds.Config = updated.Config
		cfg.Credentials["refresh_token"] = next
		return nil
	}
}

func (s *DataSourceService) validateSharePoint(ctx context.Context, ds *types.DataSource, draft, stored bool) error {
	connector, err := s.connectorRegistry.Get(ds.Type)
	if err != nil {
		return err
	}
	cfg, err := ds.ParseConfig()
	if err != nil || cfg == nil {
		return datasource.ErrInvalidConfig
	}
	s.bindSharePointRefresh(ds, cfg, stored)
	if draft && len(cfg.ResourceIDs) == 0 {
		return datasource.ValidateCredentials(ctx, connector, cfg)
	}
	return connector.Validate(ctx, cfg)
}

func (s *DataSourceService) commitSharePointCredentials(ctx context.Context, previous, updated *types.DataSource) error {
	fields := []string{"config"}
	recoverAuth := previous.Status == types.DataSourceStatusError
	if recoverAuth {
		updated.Status = types.DataSourceStatusActive
		updated.ErrorMessage = ""
		fields = append(fields, "status", "error_message")
	}
	if err := s.dsRepo.PatchSyncSettings(ctx, updated, previous.Config, fields); err != nil {
		return err
	}
	if recoverAuth && s.scheduler != nil {
		current, err := s.dsRepo.FindByID(ctx, updated.ID)
		if err != nil {
			return err
		}
		return s.scheduler.AddOrUpdate(current)
	}
	return nil
}

func permanentSharePointError(err error) bool {
	return errors.Is(err, datasource.ErrInvalidCredentials) || errors.Is(err, datasource.ErrPermissionDenied) ||
		errors.Is(err, datasource.ErrInvalidConfig) || errors.Is(err, datasource.ErrResourceNotFound)
}

// PreviewResources uses the registered connector and saved authorization.
// Candidate selection and filters are never written to the source.
func (s *DataSourceService) PreviewResources(ctx context.Context, id string, ids []string, settings map[string]any) (*types.ResourcePreview, error) {
	connector, cfg, err := s.resourceConnector(ctx, id)
	if err != nil {
		return nil, err
	}
	previewer, ok := connector.(datasource.ResourcePreviewConnector)
	if !ok || cfg == nil {
		return nil, datasource.ErrInvalidConfig
	}
	cfg.ResourceIDs, cfg.Settings = ids, settings
	result, err := previewer.Preview(ctx, cfg)
	return &result, err
}
