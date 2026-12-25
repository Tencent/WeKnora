package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/datasource"
	werrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// recordingDSRepo captures UpdateSyncState calls so checkpoint persistence can
// be asserted without a database.
type recordingDSRepo struct {
	kbDeleteDSRepo
	updated []*types.DataSource
}

func (r *recordingDSRepo) UpdateSyncState(_ context.Context, ds *types.DataSource) error {
	// Snapshot the fields a checkpoint is expected to persist.
	cp := *ds
	r.updated = append(r.updated, &cp)
	return nil
}

func makeConnectorCursor(t *testing.T, spaceNodeTimes map[string]map[string]string) types.JSON {
	t.Helper()
	inner := map[string]interface{}{"space_node_times": spaceNodeTimes}
	b, err := json.Marshal(&types.SyncCursor{ConnectorCursor: inner})
	require.NoError(t, err)
	return types.JSON(b)
}

// A fresh full sync (ForceFull, first attempt) must ignore any recorded cursor
// and re-fetch everything. A retry of that same task (attempt > 0) must instead
// resume from the checkpointed cursor so it converges instead of restarting.
func TestStreamStartCursor_ForceFullFirstAttemptDropsCursor(t *testing.T) {
	ds := &types.DataSource{
		LastSyncCursor: makeConnectorCursor(t, map[string]map[string]string{"space1": {"nt1": "100"}}),
	}

	fresh, err := streamStartCursor(ds, true /*forceFull*/, 0 /*attempt*/)
	require.NoError(t, err)
	assert.Nil(t, fresh, "fresh ForceFull must drop the cursor to re-fetch everything")

	retry, err := streamStartCursor(ds, true /*forceFull*/, 1 /*attempt*/)
	require.NoError(t, err)
	require.NotNil(t, retry, "a retried ForceFull must resume from the checkpoint")
	assert.NotNil(t, retry.ConnectorCursor["space_node_times"])
}

// Incremental sync always resumes from the recorded cursor regardless of attempt.
func TestStreamStartCursor_IncrementalKeepsCursor(t *testing.T) {
	ds := &types.DataSource{
		LastSyncCursor: makeConnectorCursor(t, map[string]map[string]string{"space1": {"nt1": "100"}}),
	}
	cur, err := streamStartCursor(ds, false /*forceFull*/, 0)
	require.NoError(t, err)
	require.NotNil(t, cur)
	assert.NotNil(t, cur.ConnectorCursor["space_node_times"])
}

func newStreamHandler(svc *DataSourceService, ds *types.DataSource, result *types.SyncResult, syncLog *types.SyncLog) *streamSyncHandler {
	return &streamSyncHandler{svc: svc, ds: ds, result: result, syncLog: syncLog}
}

// Emit routes items through the same classification as the batch loop: deleted
// items count into result.Deleted (the actual deletion, scoping and failure
// counters are covered by the ProcessSync tests) and connector-reported
// failures (an item carrying only a Metadata["error"]) land in result.Failed
// with a message — never silently lost.
func TestStreamHandler_EmitClassifiesDeletedAndFailed(t *testing.T) {
	ds := &types.DataSource{
		ID: "ds-1", TenantID: 1, KnowledgeBaseID: "kb-1",
		Type: types.ConnectorTypeFeishu, SyncDeletions: true,
	}
	result := &types.SyncResult{}
	knowledgeRepo := &deletionLookupKnowledgeRepo{knowledge: &types.Knowledge{ID: "knowledge-gone"}}
	knowledgeSvc := &sweepFakeKS{repo: knowledgeRepo}
	h := newStreamHandler(&DataSourceService{knowledgeService: knowledgeSvc}, ds, result, &types.SyncLog{})

	require.NoError(t, h.Emit(context.Background(), types.FetchedItem{ExternalID: "gone", IsDeleted: true}))
	require.NoError(t, h.Emit(context.Background(), types.FetchedItem{
		ExternalID: "bad", Title: "Broken Doc",
		Metadata: map[string]string{"error": "export failed"},
	}))

	assert.Equal(t, 1, result.Deleted)
	assert.Equal(t, 1, result.Failed)
	require.Len(t, result.Errors, 1)
	assert.Equal(t, "Broken Doc", result.Errors[0].Title)
	assert.Contains(t, result.Errors[0].Message, "export failed")
}

func TestStreamHandlerWecomDriveOversizeKeepsSchedule(t *testing.T) {
	h := newStreamHandler(&DataSourceService{}, &types.DataSource{Type: types.ConnectorTypeWecomDrive},
		&types.SyncResult{}, &types.SyncLog{})
	h.isolateItemFailures = true
	err := h.Emit(context.Background(), types.FetchedItem{
		ExternalID: "wecom_drive:file1", FileName: "large.pdf",
		Metadata: map[string]string{"error": "file too large", "error_reason_code": "wecom_drive_file_too_large"},
	})
	require.ErrorIs(t, err, datasource.ErrItemIngestFailed, "do not advance the file fingerprint")
	require.Equal(t, 1, h.result.Failed)
	require.Len(t, h.result.Errors, 1)
	require.Equal(t, "wecom_drive_file_too_large", h.result.Errors[0].Code)
	require.NoError(t, allFetchedItemsFailedError(h.result, h.nonBlockingFailures))
}

func TestStreamHandlerDingTalkDriveRejectsUnsupportedFileRevision(t *testing.T) {
	h := newStreamHandler(&DataSourceService{}, &types.DataSource{Type: types.ConnectorTypeDingTalkDrive},
		&types.SyncResult{}, &types.SyncLog{})
	h.isolateItemFailures = true
	err := h.Emit(context.Background(), types.FetchedItem{
		ExternalID: "space:file", FileName: "unsupported.mp4", Content: []byte("video"),
	})
	require.ErrorIs(t, err, datasource.ErrItemIngestFailed)
	require.Equal(t, 1, h.result.Failed)
	require.Len(t, h.result.Errors, 1)
	require.Equal(t, "unsupported_file_type", h.result.Errors[0].Code)
	require.NoError(t, allFetchedItemsFailedError(h.result, h.nonBlockingFailures))
}

func TestStreamHandlerDingTalkDriveKeepsScheduleAfterIsolatedIngestFailure(t *testing.T) {
	ack := newIngestAckHarness(t, true)
	ack.ds.Type = types.ConnectorTypeDingTalkDrive
	ack.sink.failure = errors.New("could not store this file")
	h := newStreamHandler(ack.svc, ack.ds, &types.SyncResult{}, &types.SyncLog{})
	h.isolateItemFailures = true

	err := h.Emit(context.Background(), ack.connector.items[1])
	require.ErrorIs(t, err, datasource.ErrItemIngestFailed)
	require.Equal(t, 1, h.result.Failed)
	require.NoError(t, allFetchedItemsFailedError(h.result, h.nonBlockingFailures))
}

func TestStreamHandlerWecomDriveRejectsUnacceptedFingerprints(t *testing.T) {
	ctx := context.Background()
	ack := newIngestAckHarness(t, true)
	ack.ds.Type = types.ConnectorTypeWecomDrive
	h := newStreamHandler(ack.svc, ack.ds, &types.SyncResult{}, &types.SyncLog{})
	h.isolateItemFailures = true

	require.ErrorIs(t, h.Emit(ctx, types.FetchedItem{
		ExternalID: "download", Metadata: map[string]string{"error": "download failed"},
	}), datasource.ErrItemIngestFailed)
	require.ErrorIs(t, h.Emit(ctx, types.FetchedItem{
		ExternalID: "video", FileName: "video.mp4", Content: []byte("video"),
	}), datasource.ErrItemIngestFailed)
	blocked := ack.connector.items[1]
	ack.sink.failure = werrors.NewImportPrerequisiteError("configure VLM")
	require.ErrorIs(t, h.Emit(ctx, blocked), datasource.ErrItemIngestFailed)
	require.Equal(t, 3, h.result.Failed)
	require.Equal(t, 2, h.nonBlockingFailures)
	require.NoError(t, h.Emit(ctx, ack.connector.items[2]))
	require.True(t, ack.sink.stored["last"])

	ack.sink.failure = types.NewStorageQuotaExceededError()
	var quota *types.StorageQuotaExceededError
	require.ErrorAs(t, h.Emit(ctx, blocked), &quota)
	require.ErrorAs(t, h.Checkpoint(ctx, ingestAckCursor(3)), &quota)
}

// A canceled context aborts the stream: Emit returns the context error so the
// connector stops fetching instead of burning API budget on a doomed run.
func TestStreamHandler_EmitAbortsOnCanceledContext(t *testing.T) {
	h := newStreamHandler(&DataSourceService{}, &types.DataSource{}, &types.SyncResult{}, &types.SyncLog{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := h.Emit(ctx, types.FetchedItem{ExternalID: "x", Content: []byte("data"), FileName: "x.md"})
	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled)
}

// Checkpoint persists the connector cursor onto the data source so a crash
// after it keeps the progress made so far.
func TestStreamHandler_CheckpointPersistsCursor(t *testing.T) {
	dsRepo := &recordingDSRepo{}
	svc := &DataSourceService{dsRepo: dsRepo, syncLogRepo: &processSyncSyncLogRepo{logs: map[string]*types.SyncLog{}}}
	ds := &types.DataSource{ID: "ds-1"}
	result := &types.SyncResult{Created: 3}
	syncLog := &types.SyncLog{ID: "log-1"}
	h := newStreamHandler(svc, ds, result, syncLog)

	cursor := &types.SyncCursor{ConnectorCursor: map[string]interface{}{
		"space_node_times": map[string]map[string]string{"space1": {"nt1": "100"}},
	}}
	require.NoError(t, h.Checkpoint(context.Background(), cursor))

	require.Len(t, dsRepo.updated, 1)
	assert.NotEmpty(t, dsRepo.updated[0].LastSyncCursor, "checkpoint must persist the cursor JSON")
}

type recordingStreamConnector struct {
	streamCalled bool
	fullCalled   bool
	fullCursor   *types.SyncCursor
}

func (recordingStreamConnector) Type() string { return "recording" }

func (recordingStreamConnector) Validate(context.Context, *types.DataSourceConfig) error {
	return nil
}

func (recordingStreamConnector) ListResources(
	context.Context, *types.DataSourceConfig, string,
) ([]types.Resource, error) {
	return nil, nil
}

func (recordingStreamConnector) ResolveResourceAncestors(
	context.Context, *types.DataSourceConfig, []string,
) ([]string, error) {
	return nil, nil
}

func (recordingStreamConnector) FetchAll(
	context.Context, *types.DataSourceConfig, []string,
) ([]types.FetchedItem, error) {
	return nil, nil
}

func (recordingStreamConnector) FetchIncremental(
	context.Context, *types.DataSourceConfig, *types.SyncCursor,
) ([]types.FetchedItem, *types.SyncCursor, error) {
	return nil, nil, nil
}

func (r *recordingStreamConnector) FetchStream(
	context.Context, *types.DataSourceConfig, *types.SyncCursor, datasource.StreamHandler,
) (*types.SyncCursor, error) {
	r.streamCalled = true
	return nil, nil
}

type recordingFullStreamConnector struct {
	recordingStreamConnector
}

func (r *recordingFullStreamConnector) FetchFullStream(
	_ context.Context, _ *types.DataSourceConfig, cursor *types.SyncCursor, _ datasource.StreamHandler,
) (*types.SyncCursor, error) {
	r.fullCalled = true
	r.fullCursor = cursor
	return cursor, nil
}

var (
	_ datasource.StreamingConnector     = (*recordingStreamConnector)(nil)
	_ datasource.FullStreamingConnector = (*recordingFullStreamConnector)(nil)
)

func TestStreamingFetchUsesFullStreamBaseline(t *testing.T) {
	start := &types.SyncCursor{ConnectorCursor: map[string]interface{}{"phase": "dropped"}}
	baseline := &types.SyncCursor{ConnectorCursor: map[string]interface{}{"phase": "stored"}}
	cfg := &types.DataSourceConfig{}

	full := &recordingFullStreamConnector{}
	_, err := streamingFetch(context.Background(), full, cfg, true, start, baseline, nil)
	require.NoError(t, err)
	if !full.fullCalled || full.streamCalled || full.fullCursor != baseline {
		t.Fatalf("full connector full=%v stream=%v cursor=%#v", full.fullCalled, full.streamCalled, full.fullCursor)
	}

	plain := &recordingStreamConnector{}
	_, err = streamingFetch(context.Background(), plain, cfg, true, start, baseline, nil)
	require.NoError(t, err)
	if !plain.streamCalled {
		t.Fatal("plain streaming connector must keep FetchStream on force-full")
	}
}
