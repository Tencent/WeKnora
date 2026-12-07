package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

const oversizedFileConnectorType = "test-oversized-dingtalk-file"

// oversizedFileConnector returns a fixed batch. DingTalk itself is not a
// streaming connector; this fixture only exercises the batch non-abort path.
type oversizedFileConnector struct {
	items  []types.FetchedItem
	cursor *types.SyncCursor
	err    error
}

func (oversizedFileConnector) Type() string { return oversizedFileConnectorType }

func (oversizedFileConnector) Validate(context.Context, *types.DataSourceConfig) error {
	return nil
}

func (oversizedFileConnector) ListResources(
	context.Context, *types.DataSourceConfig, string,
) ([]types.Resource, error) {
	return nil, nil
}

func (oversizedFileConnector) ResolveResourceAncestors(
	context.Context, *types.DataSourceConfig, []string,
) ([]string, error) {
	return nil, nil
}

func (c oversizedFileConnector) FetchAll(
	context.Context, *types.DataSourceConfig, []string,
) ([]types.FetchedItem, error) {
	return c.items, c.err
}

func (c oversizedFileConnector) FetchIncremental(
	context.Context, *types.DataSourceConfig, *types.SyncCursor,
) ([]types.FetchedItem, *types.SyncCursor, error) {
	return c.items, c.cursor, c.err
}

func TestProcessSyncOversizedDingTalkFileDoesNotFailTheSchedule(t *testing.T) {
	reason := "DingTalk file exceeds the 64 MiB download limit; skipped for this sync. " +
		"Compress or split the file."
	oversized := types.FetchedItem{Title: "large.pptx", Metadata: map[string]string{
		"error":             "document exceeds the download limit",
		"error_reason_code": "dingtalk_document_too_large",
		"error_reason":      reason,
	}}
	healthy := types.FetchedItem{
		ExternalID: "healthy", Title: "healthy", FileName: "healthy.md", Content: []byte("ok"),
	}
	transient := types.FetchedItem{Title: "temporary", Metadata: map[string]string{
		"error": "temporary API error", "error_reason_code": "dingtalk_document_failed",
	}}
	next := &types.SyncCursor{ConnectorCursor: map[string]interface{}{"revision": "kept"}}
	nextJSON, err := next.ToJSON()
	require.NoError(t, err)

	cases := []struct {
		name       string
		items      []types.FetchedItem
		wantErr    bool
		wantStatus string
		wantState  string
		wantCreate int
	}{
		{
			name:       "mixed",
			items:      []types.FetchedItem{oversized, healthy},
			wantStatus: types.SyncLogStatusPartial,
			wantState:  types.DataSourceStatusActive,
			wantCreate: 1,
		},
		{
			name:       "all-oversized",
			items:      []types.FetchedItem{oversized, oversized},
			wantStatus: types.SyncLogStatusPartial,
			wantState:  types.DataSourceStatusActive,
		},
		{
			name:       "transient-only",
			items:      []types.FetchedItem{transient},
			wantErr:    true,
			wantStatus: types.SyncLogStatusFailed,
			wantState:  types.DataSourceStatusError,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newSyncDeletionHarness(t, false, "ds-oversized", "log-oversized",
				&deletionLookupKnowledgeRepo{}, &sweepFakeKS{repo: &deletionLookupKnowledgeRepo{}})
			h.ds.Type = oversizedFileConnectorType
			h.ds.SyncMode = types.SyncModeIncremental
			old, err := (&types.SyncCursor{ConnectorCursor: map[string]interface{}{"revision": "old"}}).ToJSON()
			require.NoError(t, err)
			h.ds.LastSyncCursor = old
			registry := datasource.NewConnectorRegistry()
			require.NoError(t, registry.Register(oversizedFileConnector{
				items: tc.items, cursor: next, err: &datasource.PartialFetchError{},
			}))
			h.svc.connectorRegistry = registry

			payload, err := json.Marshal(types.DataSourceSyncPayload{
				DataSourceID: h.ds.ID, TenantID: h.ds.TenantID, SyncLogID: h.syncLogID,
			})
			require.NoError(t, err)
			err = h.svc.ProcessSync(context.Background(), asynq.NewTask(types.TypeDataSourceSync, payload))
			log := h.syncLogRepo.logs[h.syncLogID]
			require.NotNil(t, log)
			if tc.wantErr {
				require.Error(t, err)
				require.Equal(t, tc.wantStatus, log.Status)
				require.Equal(t, tc.wantState, h.ds.Status)
				require.JSONEq(t, string(old), string(h.ds.LastSyncCursor))
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.wantStatus, log.Status)
			require.Equal(t, tc.wantState, h.ds.Status)
			require.Equal(t, tc.wantCreate, log.ItemsCreated)
			require.Positive(t, log.ItemsFailed)
			require.JSONEq(t, string(nextJSON), string(h.ds.LastSyncCursor))
			result, parseErr := log.ParseResult()
			require.NoError(t, parseErr)
			require.NotEmpty(t, result.Errors)
			require.Equal(t, "dingtalk_document_too_large", result.Errors[0].Code)
		})
	}
}
