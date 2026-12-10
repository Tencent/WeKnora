package types

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFeishuSyncHealthSeparatesUserActionFromDocumentFailures(t *testing.T) {
	for _, tc := range []struct {
		state, status, error, run, code string
	}{
		{"revoked", "paused", "", "", "paused"},
		{"revoked", "error", "", "", "reauthorize"},
		{"hold", "error", "Feishu credential reference unavailable", "failed", "reauthorize"},
		{"hold", "error", "historical inventory unverified", "failed", "verification_required"},
		{"active", "active", "", "partial", "partial"},
		{"active", "active", "", "running", "retrying"},
		{"active", "error", "temporary network failure", "failed", "needs_attention"},
		{"active", "active", "", "success", "healthy"},
	} {
		ds := &DataSource{Type: "feishu", LegacyAccessState: tc.state, Status: tc.status, ErrorMessage: tc.error}
		ds.LatestSyncLog = &SyncLog{Status: tc.run}
		require.Equal(t, tc.code, ds.DescribeSyncHealth().Code)
	}
	require.Nil(t, (&DataSource{Type: "rss"}).DescribeSyncHealth())
}

func TestDescribeSyncHealthIncludesGitLabAndConfluence(t *testing.T) {
	for _, kind := range []string{ConnectorTypeGitLab, ConnectorTypeConfluence} {
		ds := &DataSource{Type: kind, Status: DataSourceStatusActive, LegacyAccessState: "active"}
		ds.LatestSyncLog = &SyncLog{Status: SyncLogStatusPartial}
		require.Equal(t, "partial", ds.DescribeSyncHealth().Code)
		ds.Status, ds.LegacyAccessState = DataSourceStatusError, "revoked"
		require.Equal(t, "reauthorize", ds.DescribeSyncHealth().Code)
		ds.Status = DataSourceStatusPaused
		require.Equal(t, "paused", ds.DescribeSyncHealth().Code)
	}
}

func TestFeishuSyncHealthReportsDurableAutomaticRecovery(t *testing.T) {
	ds := &DataSource{Type: "feishu", Status: DataSourceStatusActive, LegacyAccessState: "active"}
	ds.LatestSyncLog = &SyncLog{Status: SyncLogStatusSuccess, Result: JSON(`{"auto_recovered":1}`)}
	health := ds.DescribeSyncHealth()
	require.Equal(t, "healthy", health.Code)
	require.Equal(t, "view_progress", health.Action)
	ds.Status = DataSourceStatusError
	require.Equal(t, "retrying", ds.DescribeSyncHealth().Code, "an old recovery cannot hide a new source error")
}
