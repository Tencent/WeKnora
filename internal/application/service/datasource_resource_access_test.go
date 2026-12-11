package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type readonlyResourceProbeConnector struct{ datasource.Connector }

func (readonlyResourceProbeConnector) Type() string { return "readonly-probe-test" }
func (readonlyResourceProbeConnector) ProbeResourceAccess(
	context.Context, *types.DataSourceConfig, []string,
) (*types.DataSourceResourceAccessReport, error) {
	return &types.DataSourceResourceAccessReport{
		AllMetadataVerified: false,
		Checks: []types.DataSourceResourceAccessCheck{{
			Index: 0, MetadataVerified: false, ContentAccess: "not_checked",
			Code: "feishu_permission", Message: "Permission denied",
		}},
	}, nil
}

func TestResourceAccessProbeRejectsOtherUsersReferenceBeforeCredentialResolution(t *testing.T) {
	f := newSQLiteDataSourceDeleteFixture(t)
	sqlDB, err := f.db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	f.ds.Config = types.JSON(`{
        "credentials":{}, "resource_ids":["links"],
        "settings":{
            "links":["https://fixture.feishu.cn/docx/one"],
            "credential_reference":{
                "version":1,"owner_user_id":"owner","kind":"user_oauth",
                "connection_id":"connection","app_id":"app","identity_version":"v1"
            }
        }
    }`)
	require.NoError(t, f.dsRepo.Update(context.Background(), f.ds))
	svc := &DataSourceService{dsRepo: f.dsRepo}
	ctx := context.WithValue(context.Background(), types.UserIDContextKey, "other-user")
	_, err = svc.ProbeDataSourceResourceAccess(ctx, f.ds.ID, []string{"arbitrary-resource"})
	require.ErrorIs(t, err, access.ErrForbidden)
	after, err := f.dsRepo.FindByID(context.Background(), f.ds.ID)
	require.NoError(t, err)
	require.Equal(t, f.ds.Config, after.Config)
}

func TestResourceAccessProbeServiceNeverWritesSource(t *testing.T) {
	f := newSQLiteDataSourceDeleteFixture(t)
	sqlDB, closeErr := f.db.DB()
	require.NoError(t, closeErr)
	t.Cleanup(func() { _ = sqlDB.Close() })
	ctx := context.Background()
	f.ds.Type = "readonly-probe-test"
	f.ds.Status = types.DataSourceStatusPaused
	f.ds.LastSyncCursor = types.JSON(`{"checkpoint":"must-survive"}`)
	f.ds.ErrorMessage = "prior worker error"
	f.ds.Config = types.JSON(`{"type":"readonly-probe-test","credentials":{},"resource_ids":["saved"]}`)
	require.NoError(t, f.dsRepo.Update(ctx, f.ds))
	registry := datasource.NewConnectorRegistry()
	require.NoError(t, registry.Register(readonlyResourceProbeConnector{}))
	svc := &DataSourceService{dsRepo: f.dsRepo, connectorRegistry: registry}
	before, err := f.dsRepo.FindByID(ctx, f.ds.ID)
	require.NoError(t, err)
	// A denied probe must never repair status, replace config or checkpoints.
	report, err := svc.ProbeDataSourceResourceAccess(ctx, f.ds.ID, []string{"candidate"})
	require.NoError(t, err)
	require.False(t, report.AllMetadataVerified)
	after, err := f.dsRepo.FindByID(ctx, f.ds.ID)
	require.NoError(t, err)
	require.Equal(t, before, after)
}
