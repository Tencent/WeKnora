package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type datasourceReplacementChunks struct {
	replaceFileChunks
	deleted int
	err     error
}

func (c *datasourceReplacementChunks) DeleteByKnowledgeList(context.Context, uint64, []string) error {
	c.deleted++
	return c.err
}

type datasourceReplacementTenant struct{ interfaces.TenantRepository }

func (datasourceReplacementTenant) AdjustStorageUsed(context.Context, uint64, int64) error {
	return nil
}

type datasourceReplacementQueue struct {
	t          *testing.T
	repo       interfaces.KnowledgeRepository
	oldID      string
	queued     int
	externalID string
}

func (q *datasourceReplacementQueue) Enqueue(task *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	if task.Type() == types.TypeDocumentProcess {
		var payload types.DocumentProcessPayload
		require.NoError(q.t, json.Unmarshal(task.Payload(), &payload))
		_, err := q.repo.GetKnowledgeByID(context.Background(), 7, q.oldID)
		require.Error(q.t, err, "retirement must commit before a worker can start")
		created, err := q.repo.GetKnowledgeByID(context.Background(), 7, payload.KnowledgeID)
		require.NoError(q.t, err, "replacement must commit before a worker can start")
		require.Equal(q.t, "ds-1", created.GetMetadata()["datasource_id"])
		externalID := q.externalID
		if externalID == "" {
			externalID = "doc-1"
		}
		require.Equal(q.t, externalID, created.GetMetadata()["external_id"])
		q.queued++
	}
	return &asynq.TaskInfo{ID: "task-1", Queue: types.QueueDefault}, nil
}

func datasourceReplacementFixture(t *testing.T) (
	*replaceFileHarness, *gorm.DB, *datasourceReplacementChunks, *datasourceReplacementQueue,
) {
	t.Helper()
	h := newReplaceFileHarness(t)
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "datasource.db")), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&types.Knowledge{}, &types.KnowledgeTag{}, &types.KnowledgeTagRelation{}))
	repo := repository.NewKnowledgeRepository(db)
	h.original.Metadata = types.JSON(`{"datasource_id":"ds-1","external_id":"doc-1"}`)
	require.NoError(t, repo.CreateKnowledge(h.ctx, &h.original))
	h.svc.repo = repo
	chunks := &datasourceReplacementChunks{}
	h.svc.chunkRepo = chunks
	h.svc.tenantRepo = datasourceReplacementTenant{}
	queue := &datasourceReplacementQueue{t: t, repo: repo, oldID: h.original.ID}
	h.svc.task = queue
	return h, db, chunks, queue
}

func TestDataSourceReplacementPreservesOldResourcesOnFailure(t *testing.T) {
	for _, stage := range []string{"validation", "json", "storage", "insert"} {
		t.Run(stage, func(t *testing.T) {
			h, db, chunks, queue := datasourceReplacementFixture(t)
			item := &types.FetchedItem{ExternalID: "doc-1", Content: []byte("new content"), FileName: "doc.md"}
			switch stage {
			case "validation":
				item.FileName = "doc.unsupported"
			case "json":
				item.FileName, item.Content = "doc.json", []byte("invalid JSON")
			case "storage":
				h.store.saveErr = errors.New("storage unavailable")
			case "insert":
				require.NoError(t, db.Exec(`CREATE TRIGGER fail_replacement BEFORE INSERT ON knowledges
					BEGIN SELECT RAISE(FAIL, 'forced insert failure'); END`).Error)
			}
			ds := &DataSourceService{knowledgeService: h.svc}
			_, err := ds.ingestItem(h.ctx,
				&types.DataSource{ID: "ds-1", TenantID: 7, KnowledgeBaseID: "kb-1"}, item, nil)
			require.Error(t, err)
			old, err := h.svc.repo.GetKnowledgeByID(h.ctx, 7, h.original.ID)
			require.NoError(t, err)
			require.Equal(t, h.original.FilePath, old.FilePath)
			require.Equal(t, types.ParseStatusCompleted, old.ParseStatus)
			require.Zero(t, chunks.deleted)
			require.Zero(t, queue.queued)
			for _, path := range h.store.deleted {
				require.NotEqual(t, h.original.FilePath, path)
			}
			if stage == "insert" {
				require.Equal(t, []string{"new/file.md"}, h.store.deleted, "discard only the staged new file")
			}
		})
	}
}

func TestDataSourceReplacementCommitsBeforeEnqueueAndCleanup(t *testing.T) {
	for _, kind := range []string{"file", "url", "file_url"} {
		t.Run(kind, func(t *testing.T) {
			h, _, chunks, queue := datasourceReplacementFixture(t)
			tenant := h.ctx.Value(types.TenantInfoContextKey).(*types.Tenant)
			tenant.StorageQuota, tenant.StorageUsed = 100, 100
			require.NoError(t, h.svc.repo.UpdateKnowledgeColumn(h.ctx, h.original.ID, "storage_size", int64(10)))
			item := &types.FetchedItem{ExternalID: "doc-1", FileName: "doc.md"}
			switch kind {
			case "file":
				item.Content = []byte("new content")
			case "url":
				item.URL, item.FileName = "https://example.com/doc", ""
			case "file_url":
				item.URL = "https://example.com/doc.md"
			}
			ds := &DataSourceService{knowledgeService: h.svc}
			updated, err := ds.ingestItem(h.ctx,
				&types.DataSource{ID: "ds-1", TenantID: 7, KnowledgeBaseID: "kb-1"}, item, nil)
			require.NoError(t, err)
			require.True(t, updated)
			require.Equal(t, 1, queue.queued)
			require.Equal(t, 1, chunks.deleted)
			require.Contains(t, h.store.deleted, h.original.FilePath)
			created, err := h.svc.repo.FindByDataSourceExternalID(h.ctx, 7, "kb-1", "ds-1", "doc-1")
			require.NoError(t, err)
			require.NotNil(t, created)
			require.Equal(t, kind, created.Type)
			require.NotEqual(t, h.original.ID, created.ID)
		})
	}
}

func TestDataSourceReplacementCleanupFailureKeepsCommittedReplacement(t *testing.T) {
	h, db, chunks, queue := datasourceReplacementFixture(t)
	chunks.err = errors.New("index cleanup unavailable")
	ds := &DataSourceService{knowledgeService: h.svc}
	_, err := ds.ingestItem(h.ctx, &types.DataSource{ID: "ds-1", TenantID: 7, KnowledgeBaseID: "kb-1"},
		&types.FetchedItem{ExternalID: "doc-1", Content: []byte("new content"), FileName: "doc.md"}, nil)
	require.NoError(t, err)
	require.Equal(t, 1, queue.queued)
	require.NotContains(t, h.store.deleted, h.original.FilePath)
	var retired types.Knowledge
	require.NoError(t, db.Unscoped().First(&retired, "id = ?", h.original.ID).Error)
	require.True(t, retired.DeletedAt.Valid)
	created, err := h.svc.repo.FindByDataSourceExternalID(h.ctx, 7, "kb-1", "ds-1", "doc-1")
	require.NoError(t, err)
	require.NotNil(t, created)
}

type uncertainReplacementRepo struct {
	interfaces.KnowledgeRepository
	committed bool
	failReads bool
}

func (r *uncertainReplacementRepo) ReplaceKnowledge(
	ctx context.Context, before, after *types.Knowledge, tags []string,
) error {
	if err := r.KnowledgeRepository.ReplaceKnowledge(ctx, before, after, tags); err != nil {
		return err
	}
	r.committed = true
	return errors.New("commit acknowledgement lost")
}

func (r *uncertainReplacementRepo) GetKnowledgeByID(
	ctx context.Context, tenant uint64, id string,
) (*types.Knowledge, error) {
	if r.committed && r.failReads {
		return nil, errors.New("database unavailable")
	}
	return r.KnowledgeRepository.GetKnowledgeByID(ctx, tenant, id)
}

func TestDataSourceReplacementRetainsFileOnUncertainCommit(t *testing.T) {
	for _, failReads := range []bool{false, true} {
		t.Run(map[bool]string{false: "commit confirmed", true: "reads unavailable"}[failReads], func(t *testing.T) {
			h, _, chunks, queue := datasourceReplacementFixture(t)
			h.svc.repo = &uncertainReplacementRepo{KnowledgeRepository: h.svc.repo, failReads: failReads}
			ds := &DataSourceService{knowledgeService: h.svc}
			_, err := ds.ingestItem(h.ctx, &types.DataSource{ID: "ds-1", TenantID: 7, KnowledgeBaseID: "kb-1"},
				&types.FetchedItem{ExternalID: "doc-1", Content: []byte("new content"), FileName: "doc.md"}, nil)
			require.NotContains(t, h.store.deleted, "new/file.md", "a committed row may reference this file")
			if failReads {
				require.ErrorContains(t, err, "commit acknowledgement lost")
				require.Zero(t, queue.queued)
				require.Zero(t, chunks.deleted)
			} else {
				require.NoError(t, err)
				require.Equal(t, 1, queue.queued)
				require.Equal(t, 1, chunks.deleted)
			}
		})
	}
}

func notionMigrationFixture(t *testing.T) (*replaceFileHarness, *gorm.DB, *datasourceReplacementChunks,
	*datasourceReplacementQueue, *types.FetchedItem, map[string]string,
) {
	t.Helper()
	h, db, chunks, queue := datasourceReplacementFixture(t)
	require.NoError(t, db.AutoMigrate(&types.DataSource{}))
	require.NoError(t, db.Create(&types.DataSource{
		ID: "ds-1", TenantID: 7, KnowledgeBaseID: "kb-1", Type: types.ConnectorTypeNotion,
	}).Error)
	oldMetadata, err := json.Marshal(map[string]string{
		"datasource_id": "ds-1", "external_id": "page:a.md", "source_resource_id": "page",
		"channel": types.ChannelNotion, "object_type": "attachment",
	})
	require.NoError(t, err)
	require.NoError(t, h.svc.repo.UpdateKnowledgeColumns(h.ctx, h.original.ID, map[string]interface{}{
		"channel": types.ChannelNotion, "metadata": types.JSON(oldMetadata),
	}))
	before, err := h.svc.repo.GetKnowledgeByID(h.ctx, 7, h.original.ID)
	require.NoError(t, err)
	h.original = *before
	metadata := map[string]string{
		"datasource_id": "ds-1", "external_id": types.SubtreeChildID("page", "file", "block"),
		"source_resource_id": "page", "channel": types.ChannelNotion, "object_type": "attachment",
		types.MetaKeyNotionPageID: "page", types.MetaKeyNotionBlockID: "block",
		types.MetaKeyLegacyExternalID: "page:a.md", types.MetaKeyNotionIdentityAssignment: "filename_fallback",
		types.MetaKeyNotionAttachmentSnapshotComplete: "true",
	}
	item := &types.FetchedItem{
		ExternalID: metadata["external_id"], SourceResourceID: "page", FileName: "a.md", Content: []byte("new body"),
		Metadata: metadata,
		IdentityMigration: &types.DataSourceIdentityMigration{
			PreviousKnowledgeID: before.ID, PreviousExternalID: "page:a.md", PreviousUpdatedAt: before.UpdatedAt,
		},
	}
	queue.externalID = item.ExternalID
	return h, db, chunks, queue, item, metadata
}

func TestNotionIdentityMigrationPreservesAtomicReplacement(t *testing.T) {
	for _, assignment := range []string{"filename_fallback", "payload_match", "payload_match_uppercase"} {
		t.Run(assignment, func(t *testing.T) {
			h, _, chunks, queue, item, metadata := notionMigrationFixture(t)
			metadata[types.MetaKeyNotionIdentityAssignment] = strings.TrimSuffix(assignment, "_uppercase")
			if strings.HasPrefix(assignment, "payload_match") {
				item.Content, item.FileName = []byte(replaceFileOldContent), "renamed.md"
			}
			if assignment == "payload_match_uppercase" {
				require.NoError(t, h.svc.repo.UpdateKnowledgeColumn(h.ctx, h.original.ID,
					"file_hash", strings.ToUpper(h.original.FileHash)))
				current, err := h.svc.repo.GetKnowledgeByID(h.ctx, h.original.TenantID, h.original.ID)
				require.NoError(t, err)
				item.IdentityMigration.PreviousUpdatedAt = current.UpdatedAt
			}
			created, err := h.svc.ReplaceKnowledgeFromDataSource(h.ctx, h.original.ID,
				item, metadata, nil, types.ChannelNotion)
			require.NoError(t, err)
			require.NotNil(t, created)
			require.Equal(t, item.ExternalID, created.GetMetadata()["external_id"])
			require.Equal(t, 1, queue.queued)
			require.Equal(t, 1, chunks.deleted)
			require.Contains(t, h.store.deleted, h.original.FilePath)
		})
	}
}

func TestNotionIdentityMigrationRejectsChangedScopeAndPreservesOldBytesOnFailure(t *testing.T) {
	for _, change := range []string{
		"missing-plan", "snapshot-id", "snapshot-external", "snapshot-time",
		"datasource", "page", "block", "channel", "object", "incomplete", "unknown-proof", "assignment",
		"fallback-name", "payload", "storage", "insert", "claimed",
	} {
		t.Run(change, func(t *testing.T) {
			h, db, chunks, queue, item, metadata := notionMigrationFixture(t)
			channel := types.ChannelNotion
			switch change {
			case "missing-plan":
				item.IdentityMigration = nil
			case "snapshot-id":
				item.IdentityMigration.PreviousKnowledgeID = "other"
			case "snapshot-external":
				item.IdentityMigration.PreviousExternalID = "page:other.md"
			case "snapshot-time":
				item.IdentityMigration.PreviousUpdatedAt = h.original.UpdatedAt.Add(time.Second)
			case "datasource":
				metadata["datasource_id"] = "other-source"
			case "page":
				metadata[types.MetaKeyNotionPageID] = "other-page"
			case "block":
				metadata[types.MetaKeyNotionBlockID] = "other-block"
			case "channel":
				channel = "web"
			case "object":
				metadata["object_type"] = "page"
			case "incomplete":
				metadata[types.MetaKeyNotionAttachmentSnapshotComplete] = "false"
			case "unknown-proof":
				delete(metadata, types.MetaKeyNotionAttachmentSnapshotComplete)
			case "assignment":
				metadata[types.MetaKeyNotionIdentityAssignment] = "first-arrival"
			case "fallback-name":
				item.FileName = "different.md"
			case "payload":
				metadata[types.MetaKeyNotionIdentityAssignment] = "payload_match"
			case "storage":
				h.store.saveErr = errors.New("storage unavailable")
			case "insert":
				require.NoError(t, db.Exec(`CREATE TRIGGER fail_notion_insert BEFORE INSERT ON knowledges
					BEGIN SELECT RAISE(FAIL, 'forced Notion insert failure'); END`).Error)
			case "claimed":
				data, err := json.Marshal(metadata)
				require.NoError(t, err)
				require.NoError(t, h.svc.repo.CreateKnowledge(h.ctx, &types.Knowledge{
					ID: "claimed", TenantID: 7, KnowledgeBaseID: "kb-1", Type: "file", Channel: types.ChannelNotion,
					Metadata: types.JSON(data),
				}))
			}
			_, err := h.svc.ReplaceKnowledgeFromDataSource(h.ctx, h.original.ID, item, metadata, nil, channel)
			require.Error(t, err)
			old, err := h.svc.repo.GetKnowledgeByID(h.ctx, 7, h.original.ID)
			require.NoError(t, err)
			require.Equal(t, "page:a.md", old.GetMetadata()["external_id"])
			require.Equal(t, h.original.FilePath, old.FilePath)
			require.Zero(t, chunks.deleted)
			require.Zero(t, queue.queued)
			require.NotContains(t, h.store.deleted, h.original.FilePath)
		})
	}
}

type uncertainNotionCreateRepo struct {
	interfaces.KnowledgeRepository
	commit, readFailure bool
}

func (r *uncertainNotionCreateRepo) CreateKnowledge(ctx context.Context, knowledge *types.Knowledge) error {
	if r.commit {
		if err := r.KnowledgeRepository.CreateKnowledge(ctx, knowledge); err != nil {
			return err
		}
	}
	return errors.New("create acknowledgement lost")
}

func (r *uncertainNotionCreateRepo) GetKnowledgeByID(
	ctx context.Context, tenantID uint64, id string,
) (*types.Knowledge, error) {
	if r.readFailure {
		return nil, errors.New("read unavailable")
	}
	return r.KnowledgeRepository.GetKnowledgeByID(ctx, tenantID, id)
}

func TestNotionCanonicalCreateAcknowledgementDoesNotDeletePublishedOrUncertainFile(t *testing.T) {
	for _, commit := range []bool{false, true} {
		for _, unavailable := range []bool{false, true} {
			t.Run(fmt.Sprintf("committed=%t/read-unavailable=%t", commit, unavailable), func(t *testing.T) {
				h, _, _, _, _, metadata := notionMigrationFixture(t)
				h.svc.task = h.tasks
				h.svc.repo = &uncertainNotionCreateRepo{
					KnowledgeRepository: h.svc.repo, commit: commit, readFailure: unavailable,
				}
				created, err := h.svc.CreateKnowledgeFromFile(h.ctx, "kb-1", newMultipartFileHeader(t, "a.md", "fresh"),
					metadata, nil, "a.md", nil, types.ChannelNotion, nil)
				if commit && !unavailable {
					require.NoError(t, err)
					require.NotNil(t, created)
					require.Len(t, h.tasks.payloads, 1)
				} else {
					require.ErrorContains(t, err, "create acknowledgement lost")
					require.Empty(t, h.tasks.payloads)
				}
				if !commit && !unavailable {
					require.Contains(t, h.store.deleted, "new/file.md")
				} else {
					require.NotContains(t, h.store.deleted, "new/file.md")
				}
			})
		}
	}
}

type uncertainNotionRetirementRepo struct {
	interfaces.KnowledgeRepository
	commit bool
}

func (r *uncertainNotionRetirementRepo) RetireNotionAttachment(ctx context.Context, before *types.Knowledge) error {
	if r.commit {
		if err := r.KnowledgeRepository.RetireNotionAttachment(ctx, before); err != nil {
			return err
		}
	}
	return errors.New("retirement acknowledgement lost")
}

func TestNotionRetirementOnlyCleansAfterConfirmedCAS(t *testing.T) {
	for _, outcome := range []string{"success", "cleanup-fails", "not-committed", "acknowledgement-lost", "stale"} {
		t.Run(outcome, func(t *testing.T) {
			h, db, chunks, _, item, _ := notionMigrationFixture(t)
			switch outcome {
			case "cleanup-fails":
				chunks.err = errors.New("index unavailable")
			case "not-committed", "acknowledgement-lost":
				h.svc.repo = &uncertainNotionRetirementRepo{
					KnowledgeRepository: h.svc.repo, commit: outcome == "acknowledgement-lost",
				}
			case "stale":
				item.IdentityMigration.PreviousUpdatedAt = h.original.UpdatedAt.Add(time.Second)
			}
			err := h.svc.RetireNotionAttachment(h.ctx, "kb-1", "ds-1", "page", item.IdentityMigration)
			if outcome == "success" || outcome == "cleanup-fails" {
				require.NoError(t, err)
				require.Equal(t, 1, chunks.deleted)
			} else {
				require.Error(t, err)
				require.Zero(t, chunks.deleted)
				require.NotContains(t, h.store.deleted, h.original.FilePath)
			}
			if outcome == "success" {
				require.Contains(t, h.store.deleted, h.original.FilePath)
				return
			}
			var persisted types.Knowledge
			require.NoError(t, db.Unscoped().First(&persisted, "id = ?", h.original.ID).Error)
			require.Equal(t, outcome == "cleanup-fails" || outcome == "acknowledgement-lost", persisted.DeletedAt.Valid)
		})
	}
}
