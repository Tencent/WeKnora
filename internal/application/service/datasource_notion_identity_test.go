package service

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type notionIdentityRepo struct {
	interfaces.KnowledgeRepository
	rows map[string]*types.Knowledge
}

func (r *notionIdentityRepo) FindByDataSourceExternalID(
	_ context.Context, tenant uint64, kb, ds, external string,
) (*types.Knowledge, error) {
	for _, row := range r.rows {
		meta := row.GetMetadata()
		if row.TenantID == tenant && row.KnowledgeBaseID == kb &&
			meta["datasource_id"] == ds && meta["external_id"] == external {
			return row, nil
		}
	}
	return nil, nil
}

func (r *notionIdentityRepo) FindByMetadataKeyPrefix(
	_ context.Context, tenant uint64, kb, key, prefix string,
) ([]*types.Knowledge, error) {
	var rows []*types.Knowledge
	for _, row := range r.rows {
		if row.TenantID == tenant && row.KnowledgeBaseID == kb && strings.HasPrefix(row.GetMetadata()[key], prefix) {
			rows = append(rows, row)
		}
	}
	return rows, nil
}

type notionIdentitySink struct {
	interfaces.KnowledgeService
	repo          *notionIdentityRepo
	events        []string
	failure       string
	retireFailure bool
}

func (s *notionIdentitySink) GetRepository() interfaces.KnowledgeRepository { return s.repo }

func (s *notionIdentitySink) CreateKnowledgeFromFile(
	_ context.Context, _ string, _ *multipart.FileHeader, meta map[string]string,
	_ *bool, name string, _ []string, _ string, _ *types.KnowledgeProcessOverrides,
) (*types.Knowledge, error) {
	external := meta["external_id"]
	s.events = append(s.events, "create:"+external)
	if s.failure == external {
		return nil, fmt.Errorf("storage unavailable")
	}
	row := notionIdentityRow("new-"+external, external, name, "")
	raw, err := json.Marshal(meta)
	if err != nil {
		return nil, err
	}
	row.Metadata = raw
	s.repo.rows[row.ID] = row
	return row, nil
}

func (s *notionIdentitySink) ReplaceKnowledgeFromDataSource(
	ctx context.Context, id string, item *types.FetchedItem, meta map[string]string, tags []string, channel string,
) (*types.Knowledge, error) {
	s.events = append(s.events, "replace:"+id+":"+item.ExternalID)
	if s.failure == item.ExternalID {
		return nil, fmt.Errorf("storage unavailable")
	}
	old := s.repo.rows[id]
	if old == nil {
		return nil, fmt.Errorf("stale replacement")
	}
	delete(s.repo.rows, id)
	return s.CreateKnowledgeFromFile(ctx, "kb-1", nil, meta, nil, item.FileName, tags, channel, nil)
}

func (s *notionIdentitySink) RetireNotionAttachment(
	_ context.Context, _, _, _ string, previous *types.DataSourceIdentityMigration,
) error {
	s.events = append(s.events, "retire:"+previous.PreviousKnowledgeID)
	if s.retireFailure {
		return fmt.Errorf("retirement unavailable")
	}
	delete(s.repo.rows, previous.PreviousKnowledgeID)
	return nil
}

type notionIdentityConnector struct{ *ingestAckConnector }

func (*notionIdentityConnector) Type() string { return types.ConnectorTypeNotion }

func notionIdentityItem(block, name, content string) types.FetchedItem {
	return types.FetchedItem{
		ExternalID: types.SubtreeChildID("page", "file", block), SourceResourceID: "page",
		FileName: name, Content: []byte(content),
		Metadata: map[string]string{
			"object_type": "attachment", "channel": types.ChannelNotion,
			types.MetaKeyNotionPageID: "page", types.MetaKeyNotionBlockID: block,
			types.MetaKeyNotionAttachmentSnapshotComplete: "true",
		},
	}
}

func notionIdentityRow(id, external, name, content string) *types.Knowledge {
	raw, _ := json.Marshal(map[string]string{
		"datasource_id": "source-ack", "external_id": external,
		"source_resource_id": "page", "object_type": "attachment",
	})
	hash := md5.Sum([]byte(content))
	return &types.Knowledge{
		ID: id, TenantID: 1, KnowledgeBaseID: "kb-1", Type: "file", FileName: name,
		FileType: getFileType(name), FileHash: hex.EncodeToString(hash[:]), Metadata: raw, UpdatedAt: time.Unix(100, 0),
	}
}

func notionIdentityHarness(t *testing.T, items []types.FetchedItem,
	rows ...*types.Knowledge,
) (*ingestAckHarness, *notionIdentitySink) {
	t.Helper()
	h := newIngestAckHarness(t, false)
	h.ds.Type = types.ConnectorTypeNotion
	h.ds.Config = types.JSON(`{"type":"notion"}`)
	h.connector.items = items
	require.NoError(t, h.svc.connectorRegistry.Register(&notionIdentityConnector{h.connector}))
	repo := &notionIdentityRepo{rows: map[string]*types.Knowledge{}}
	for _, row := range rows {
		repo.rows[row.ID] = row
	}
	sink := &notionIdentitySink{repo: repo}
	h.svc.knowledgeService = sink
	return h, sink
}

func TestProcessSyncNotionIdentityMigratesLegacyBeforeSiblings(t *testing.T) {
	a := notionIdentityItem("a", "same.txt", "A")
	b := notionIdentityItem("b", "same.txt", "B")
	old := notionIdentityRow("legacy", "page:same.txt", "same.txt", "B")
	h, sink := notionIdentityHarness(t, []types.FetchedItem{a, b}, old)
	require.NoError(t, h.svc.ProcessSync(context.Background(), h.task))
	require.Len(t, sink.repo.rows, 2)
	require.Equal(t, "replace:legacy:"+b.ExternalID, sink.events[0])
	require.NotContains(t, sink.repo.rows, "legacy")
	require.Equal(t, 2, ingestAckOffset(mustNotionIdentityCursor(t, h)))
}

func mustNotionIdentityCursor(t *testing.T, h *ingestAckHarness) *types.SyncCursor {
	t.Helper()
	cursor, err := h.ds.ParseSyncCursor()
	require.NoError(t, err)
	return cursor
}

func TestProcessSyncNotionIdentitySkipRequiresMigration(t *testing.T) {
	item := notionIdentityItem("a", "same.txt", "new")
	old := notionIdentityRow("legacy", "page:same.txt", "same.txt", "old")
	h, sink := notionIdentityHarness(t, []types.FetchedItem{item}, old)
	h.ds.ConflictStrategy = types.ConflictStrategySkip
	err := h.svc.ProcessSync(context.Background(), h.task)
	require.ErrorContains(t, err, "migration")
	require.Empty(t, sink.events)
	require.Same(t, old, sink.repo.rows[old.ID])
	require.Zero(t, ingestAckOffset(mustNotionIdentityCursor(t, h)))
}

func TestIngestItemNotionIdentityRejectsUnplannedLegacy(t *testing.T) {
	item := notionIdentityItem("a", "same.txt", "new")
	h, sink := notionIdentityHarness(t, nil, notionIdentityRow("legacy", "page:same.txt", "same.txt", "old"))
	_, err := h.svc.ingestItem(context.Background(), h.ds, &item, nil)
	require.ErrorContains(t, err, "migration")
	require.Empty(t, sink.events)
}

func (c *notionIdentityConnector) FetchAll(
	context.Context, *types.DataSourceConfig, []string,
) ([]types.FetchedItem, error) {
	return c.items, nil
}

func TestProcessSyncNotionIdentityRetryAndCursorReset(t *testing.T) {
	a, b := notionIdentityItem("a", "same.txt", "A"), notionIdentityItem("b", "same.txt", "B")
	old := notionIdentityRow("legacy", "page:same.txt", "same.txt", "B")
	h, sink := notionIdentityHarness(t, []types.FetchedItem{a, b}, old)
	sink.failure = a.ExternalID
	require.Error(t, h.svc.ProcessSync(context.Background(), h.task))
	require.Len(t, sink.repo.rows, 1, "migration committed, but failed sibling was not inserted")
	require.NotContains(t, sink.repo.rows, "legacy")
	require.Zero(t, ingestAckOffset(mustNotionIdentityCursor(t, h)))
	sink.failure = ""
	require.NoError(t, h.svc.ProcessSync(context.Background(), h.task))
	require.Len(t, sink.repo.rows, 2)
	h.ds.LastSyncCursor = nil
	h.syncLogRepo.logs[h.syncLogID].Status = types.SyncLogStatusRunning
	require.NoError(t, h.svc.ProcessSync(context.Background(), h.task))
	require.Len(t, sink.repo.rows, 2, "full refetch must reuse canonical identities")
	row, err := sink.repo.FindByDataSourceExternalID(context.Background(), 1, "kb-1", h.ds.ID, b.ExternalID)
	require.NoError(t, err)
	require.Equal(t, "page:same.txt", row.GetMetadata()[types.MetaKeyLegacyExternalID])
	require.Equal(t, "payload_match", row.GetMetadata()[types.MetaKeyNotionIdentityAssignment])
}

func TestProcessSyncNotionIdentityMigrationFailureStopsSiblings(t *testing.T) {
	a, b := notionIdentityItem("a", "same.txt", "A"), notionIdentityItem("b", "same.txt", "B")
	old := notionIdentityRow("legacy", "page:same.txt", "same.txt", "B")
	h, sink := notionIdentityHarness(t, []types.FetchedItem{a, b}, old)
	sink.failure = b.ExternalID
	require.Error(t, h.svc.ProcessSync(context.Background(), h.task))
	require.Equal(t, []string{"replace:legacy:" + b.ExternalID}, sink.events)
	require.Same(t, old, sink.repo.rows[old.ID])
	require.Zero(t, ingestAckOffset(mustNotionIdentityCursor(t, h)))
}

func TestProcessSyncNotionIdentitySkipThenOverwrite(t *testing.T) {
	item := notionIdentityItem("a", "same.txt", "new")
	old := notionIdentityRow("legacy", "page:same.txt", "same.txt", "old")
	h, sink := notionIdentityHarness(t, []types.FetchedItem{item}, old)
	h.ds.ConflictStrategy = types.ConflictStrategySkip
	require.Error(t, h.svc.ProcessSync(context.Background(), h.task))
	h.ds.ConflictStrategy = types.ConflictStrategyOverwrite
	require.NoError(t, h.svc.ProcessSync(context.Background(), h.task))
	require.Len(t, sink.repo.rows, 1)
	require.NotContains(t, sink.repo.rows, "legacy")
	row, err := sink.repo.FindByDataSourceExternalID(context.Background(), 1, "kb-1", h.ds.ID, item.ExternalID)
	require.NoError(t, err)
	require.Equal(t, "filename_fallback", row.GetMetadata()[types.MetaKeyNotionIdentityAssignment])
}

func TestProcessSyncNotionIdentityRetiresOnlyAcceptedLegacy(t *testing.T) {
	for _, fail := range []string{"", "create", "retire"} {
		t.Run(fail, func(t *testing.T) {
			a, b := notionIdentityItem("a", "same.txt", "A"), notionIdentityItem("b", "same.txt", "B")
			canonical := notionIdentityRow("canonical", a.ExternalID, a.FileName, "A")
			legacy := notionIdentityRow("legacy", "page:same.txt", "same.txt", "old")
			unknown := notionIdentityRow("unknown", "page:history.txt", "history.txt", "history")
			h, sink := notionIdentityHarness(t, []types.FetchedItem{a, b}, canonical, legacy, unknown)
			// Reserve both canonical slots so the legacy duplicate is retired
			// only after the complete current page has been accepted.
			sink.repo.rows["canonical-b"] = notionIdentityRow("canonical-b", b.ExternalID, b.FileName, "B")
			if fail == "create" {
				sink.failure = b.ExternalID
			}
			sink.retireFailure = fail == "retire"
			err := h.svc.ProcessSync(context.Background(), h.task)
			if fail != "" {
				require.Error(t, err)
				require.Contains(t, sink.repo.rows, "legacy")
				require.Zero(t, ingestAckOffset(mustNotionIdentityCursor(t, h)))
				if fail == "create" {
					require.NotContains(t, sink.events, "retire:legacy")
				}
			} else {
				require.NoError(t, err)
				require.NotContains(t, sink.repo.rows, "legacy")
				require.Equal(t, "retire:legacy", sink.events[len(sink.events)-1])
			}
			require.Contains(t, sink.repo.rows, "unknown", "unknown history is preserved with sync deletions disabled")
		})
	}
}

func TestProcessSyncNotionIdentityUnknownHistoryPolicy(t *testing.T) {
	for _, deletions := range []bool{false, true} {
		t.Run(fmt.Sprint(deletions), func(t *testing.T) {
			parent := types.FetchedItem{
				ExternalID: "page", FileName: "page.md", Content: []byte("empty page"),
				Metadata: map[string]string{
					"object_type": "page", types.MetaKeyNotionPageID: "page",
					types.MetaKeyNotionAttachmentSnapshotComplete: "true",
				},
			}
			old := notionIdentityRow("unknown", "page:history.txt", "history.txt", "history")
			h, sink := notionIdentityHarness(t, []types.FetchedItem{parent}, old)
			h.ds.SyncDeletions = deletions
			h.ds.ConflictStrategy = types.ConflictStrategySkip
			require.NoError(t, h.svc.ProcessSync(context.Background(), h.task))
			_, retained := sink.repo.rows[old.ID]
			require.Equal(t, !deletions, retained)
		})
	}
}

func TestProcessSyncNotionIdentityPlanOrderAndScope(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		t.Run(fmt.Sprint(reverse), func(t *testing.T) {
			a, b := notionIdentityItem("a", "renamed.txt", "same"), notionIdentityItem("b", "same.txt", "same")
			items := []types.FetchedItem{a, b}
			if reverse {
				items = []types.FetchedItem{b, a}
			}
			old := notionIdentityRow("legacy", "page:old.txt", "old.txt", "same")
			foreign := notionIdentityRow("foreign", "page:renamed.txt", "renamed.txt", "same")
			foreign.Metadata = types.JSON(`{"datasource_id":"other-source","external_id":"page:renamed.txt",` +
				`"source_resource_id":"page","object_type":"attachment"}`)
			h, sink := notionIdentityHarness(t, items, old, foreign)
			require.NoError(t, h.svc.ProcessSync(context.Background(), h.task))
			require.Equal(t, "replace:legacy:"+a.ExternalID, sink.events[0])
			require.Same(t, foreign, sink.repo.rows[foreign.ID])
		})
	}
}

func TestProcessSyncNotionIdentityFreshAndCanonicalSkip(t *testing.T) {
	item := notionIdentityItem("a", "same.txt", "new")
	for _, exists := range []bool{false, true} {
		t.Run(fmt.Sprint(exists), func(t *testing.T) {
			h, sink := notionIdentityHarness(t, []types.FetchedItem{item})
			if exists {
				sink.repo.rows["canonical"] = notionIdentityRow("canonical", item.ExternalID, item.FileName, "old")
			}
			h.ds.ConflictStrategy = types.ConflictStrategySkip
			require.NoError(t, h.svc.ProcessSync(context.Background(), h.task))
			require.Len(t, sink.repo.rows, 1)
			if exists {
				require.Empty(t, sink.events)
			}
		})
	}
}

func TestProcessSyncNotionIdentityWholePageHashMatchingPrecedesFilename(t *testing.T) {
	a, b := notionIdentityItem("a", "a.txt", "A"), notionIdentityItem("b", "b.txt", "B")
	oldA := notionIdentityRow("legacy-a", "page:a.txt", "a.txt", "B")
	oldB := notionIdentityRow("legacy-b", "page:b.txt", "b.txt", "A")
	h, sink := notionIdentityHarness(t, []types.FetchedItem{a, b}, oldA, oldB)
	require.NoError(t, h.svc.ProcessSync(context.Background(), h.task))
	require.Len(t, sink.repo.rows, 2)
	rowA, err := sink.repo.FindByDataSourceExternalID(context.Background(), 1, "kb-1", h.ds.ID, a.ExternalID)
	require.NoError(t, err)
	rowB, err := sink.repo.FindByDataSourceExternalID(context.Background(), 1, "kb-1", h.ds.ID, b.ExternalID)
	require.NoError(t, err)
	require.Equal(t, "page:b.txt", rowA.GetMetadata()[types.MetaKeyLegacyExternalID])
	require.Equal(t, "page:a.txt", rowB.GetMetadata()[types.MetaKeyLegacyExternalID])
}

func TestProcessSyncNotionIdentityRejectsIncompleteOrDuplicateBlocks(t *testing.T) {
	for _, kind := range []string{"missing-block", "duplicate-block", "empty-content"} {
		t.Run(kind, func(t *testing.T) {
			item := notionIdentityItem("a", "a.txt", "A")
			items := []types.FetchedItem{item}
			switch kind {
			case "missing-block":
				delete(item.Metadata, types.MetaKeyNotionBlockID)
			case "duplicate-block":
				items = append(items, item)
			case "empty-content":
				items[0].Content = nil
			}
			h, sink := notionIdentityHarness(t, items, notionIdentityRow("legacy", "page:a.txt", "a.txt", "old"))
			require.Error(t, h.svc.ProcessSync(context.Background(), h.task))
			require.Empty(t, sink.events)
			require.Zero(t, ingestAckOffset(mustNotionIdentityCursor(t, h)))
		})
	}
}

func TestProcessSyncNotionIdentityRetirementWaitsForOtherPageFailure(t *testing.T) {
	attachment := notionIdentityItem("a", "same.txt", "A")
	failedParent := types.FetchedItem{
		ExternalID: "page-other", FileName: "other.exe", Content: []byte("unsupported"),
		Metadata: map[string]string{
			"object_type": "page", types.MetaKeyNotionPageID: "page-other",
			types.MetaKeyNotionAttachmentSnapshotComplete: "true",
		},
	}
	canonical := notionIdentityRow("canonical", attachment.ExternalID, attachment.FileName, "A")
	legacy := notionIdentityRow("legacy", "page:same.txt", "same.txt", "A")
	h, sink := notionIdentityHarness(t, []types.FetchedItem{attachment, failedParent}, canonical, legacy)
	require.Error(t, h.svc.ProcessSync(context.Background(), h.task))
	require.Contains(t, sink.repo.rows, "legacy")
	require.NotContains(t, sink.events, "retire:legacy")
	require.Zero(t, ingestAckOffset(mustNotionIdentityCursor(t, h)))
}

func TestProcessSyncNotionIdentityIncompleteSnapshotPreservesLegacy(t *testing.T) {
	for _, kind := range []string{"filename-fallback", "payload-match", "covered-retirement", "unknown-retirement"} {
		t.Run(kind, func(t *testing.T) {
			item := notionIdentityItem("a", "same.txt", "A")
			item.Metadata[types.MetaKeyNotionAttachmentSnapshotComplete] = "false"
			old := notionIdentityRow("legacy", "page:same.txt", "same.txt", "old")
			if kind == "payload-match" {
				old = notionIdentityRow("legacy", "page:renamed.txt", "renamed.txt", "A")
			}
			if kind == "unknown-retirement" {
				old = notionIdentityRow("legacy", "page:history.txt", "history.txt", "history")
			}
			h, sink := notionIdentityHarness(t, []types.FetchedItem{item}, old)
			h.ds.SyncDeletions = true
			if kind == "covered-retirement" {
				sink.repo.rows["canonical"] = notionIdentityRow("canonical", item.ExternalID, item.FileName, "A")
			}
			require.ErrorContains(t, h.svc.ProcessSync(context.Background(), h.task), "incomplete")
			require.Empty(t, sink.events)
			require.Same(t, old, sink.repo.rows[old.ID])
			require.Zero(t, ingestAckOffset(mustNotionIdentityCursor(t, h)))
		})
	}
}

func TestProcessSyncNotionIdentityIncompleteSnapshotWithoutLegacyAction(t *testing.T) {
	item := notionIdentityItem("a", "same.txt", "A")
	item.Metadata[types.MetaKeyNotionAttachmentSnapshotComplete] = "false"
	old := notionIdentityRow("history", "page:history.txt", "history.txt", "history")
	h, sink := notionIdentityHarness(t, []types.FetchedItem{item}, old)
	h.ds.ConflictStrategy = types.ConflictStrategySkip
	require.NoError(t, h.svc.ProcessSync(context.Background(), h.task))
	require.Same(t, old, sink.repo.rows[old.ID])
	require.Len(t, sink.repo.rows, 2)
}

func TestProcessSyncNotionIdentityEmptyControlDoesNotCreateDocument(t *testing.T) {
	control := types.FetchedItem{ExternalID: "page", Metadata: map[string]string{
		"object_type": "page", types.MetaKeyNotionPageID: "page",
		types.MetaKeyNotionAttachmentSnapshotComplete: "true",
	}}
	h, sink := notionIdentityHarness(t, []types.FetchedItem{control},
		notionIdentityRow("history", "page:history.txt", "history.txt", "history"))
	h.ds.SyncDeletions = true
	require.NoError(t, h.svc.ProcessSync(context.Background(), h.task))
	require.Empty(t, sink.repo.rows)
	require.Equal(t, []string{"retire:history"}, sink.events)
}

func TestIngestItemNotionIdentityRejectsURLOnly(t *testing.T) {
	item := notionIdentityItem("a", "same.txt", "")
	item.URL = "https://example.com/file.txt"
	h, sink := notionIdentityHarness(t, nil)
	_, err := h.svc.ingestItem(context.Background(), h.ds, &item, nil)
	require.ErrorContains(t, err, "not fetched completely")
	require.Empty(t, sink.events)
}

func TestProcessSyncNotionIdentityWithoutLegacyPreservesPermanentRejection(t *testing.T) {
	for _, canonical := range []bool{false, true} {
		t.Run(fmt.Sprint(canonical), func(t *testing.T) {
			first := notionIdentityItem("a", "first.txt", "accepted first")
			video := notionIdentityItem("video", "video.mp4", "unsupported video")
			last := notionIdentityItem("z", "last.txt", "accepted last")
			h, sink := notionIdentityHarness(t, []types.FetchedItem{first, video, last})
			if canonical {
				sink.repo.rows["canonical"] = notionIdentityRow(
					"canonical", first.ExternalID, first.FileName, "previous")
			}
			require.NoError(t, h.svc.ProcessSync(context.Background(), h.task))
			log := h.syncLogRepo.logs[h.syncLogID]
			require.Equal(t, types.SyncLogStatusPartial, log.Status)
			require.Equal(t, 1, log.ItemsFailed)
			require.Equal(t, 3, ingestAckOffset(mustNotionIdentityCursor(t, h)))
			stored, err := sink.repo.FindByDataSourceExternalID(
				context.Background(), 1, "kb-1", h.ds.ID, last.ExternalID)
			require.NoError(t, err)
			require.NotNil(t, stored, "a permanent per-item rejection must not stop later current attachments")
		})
	}
}

func TestProcessSyncNotionIdentityMigrationOnlyFailureCanConverge(t *testing.T) {
	item := notionIdentityItem("a", "first.txt", "accepted first")
	video := notionIdentityItem("video", "video.mp4", "unsupported video")
	old := notionIdentityRow("legacy", "page:first.txt", "first.txt", "old")
	h, sink := notionIdentityHarness(t, []types.FetchedItem{item, video}, old)
	// The transition round does not acknowledge a partially accepted snapshot.
	require.Error(t, h.svc.ProcessSync(context.Background(), h.task))
	require.Zero(t, ingestAckOffset(mustNotionIdentityCursor(t, h)))
	require.NotContains(t, sink.repo.rows, old.ID)
	// Its committed canonical binding is durable. The retry has no legacy
	// actions and may acknowledge the ordinary permanent item rejection.
	require.NoError(t, h.svc.ProcessSync(context.Background(), h.task))
	require.Equal(t, types.SyncLogStatusPartial, h.syncLogRepo.logs[h.syncLogID].Status)
	require.Equal(t, 2, ingestAckOffset(mustNotionIdentityCursor(t, h)))
	require.Len(t, sink.repo.rows, 1)
}
