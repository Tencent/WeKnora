package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	werrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func gitLabFixtureItem(i int) types.FetchedItem {
	return types.FetchedItem{
		ExternalID: fmt.Sprintf("gitlab:https://fixture.invalid/api/v4:1317:master:file-%d.md", i),
		Title: fmt.Sprintf(
			"file-%d.md",
			i,
		), FileName: fmt.Sprintf("file-%d.md", i), Content: []byte("source text"),
		Metadata: map[string]string{
			"gitlab_project_id": "1317", "gitlab_ref": "master", "gitlab_commit_sha": "commit-1",
			"gitlab_path": fmt.Sprintf("file-%d.md", i), "gitlab_content_sha256": "content-1",
		},
	}
}

func TestGitLabDurableFailureIsolation(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			f := newSinkRegressionFixture(t, dialect)
			f.ds.Type = types.ConnectorTypeGitLab
			require.NoError(t, f.db.Model(f.ds).UpdateColumn("type", f.ds.Type).Error)
			h := &streamSyncHandler{svc: f.svc, ds: f.ds, result: &types.SyncResult{}}
			for i := 0; i < 61; i++ {
				f.ks.failCreate = i == 3
				require.NoError(t, h.Emit(f.ctx, gitLabFixtureItem(i)))
			}
			require.Equal(t, 60, h.result.Created)
			require.Equal(t, 1, h.result.Failed)
			require.Equal(t, 1, h.result.DurableItemFailures)
			var count int64
			require.NoError(t, f.db.Model(&types.Knowledge{}).Count(&count).Error)
			require.EqualValues(t, 60, count)
			failures, err := f.svc.dsRepo.(gitLabFailureRepository).ListGitLabItemFailures(f.ctx, f.ds)
			require.NoError(t, err)
			require.Len(t, failures, 1)
			require.Equal(t, gitLabFixtureItem(3).ExternalID, failures[0].ExternalID)
			require.Equal(t, 1, failures[0].RetryCount)
			require.False(t, failures[0].NextRetryAt.IsZero())
			// Reconstruct the service after a worker restart. No in-memory queue owns this retry.
			restarted := &DataSourceService{dsRepo: repository.NewDataSourceRepository(f.db)}
			rh := &streamSyncHandler{svc: restarted, ds: f.ds, result: &types.SyncResult{}}
			pending, err := rh.PendingGitLabFiles(f.ctx, "1317", "master")
			require.NoError(t, err)
			require.Len(t, pending, 1)
			// A retry with no failure does not create any of the 60 accepted documents again.
			f.ks.failCreate = false
			for i := 0; i < 61; i++ {
				require.NoError(t, h.Emit(f.ctx, gitLabFixtureItem(i)))
			}
			require.Equal(t, 62, f.ks.creates, "61 initial attempts and only the failed item retried")
			failures, err = f.svc.dsRepo.(gitLabFailureRepository).ListGitLabItemFailures(f.ctx, f.ds)
			require.NoError(t, err)
			require.Empty(t, failures)
		})
	}
}

func TestGitLabExistingFinalizingVersionConflictIsDurable(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			f := newSinkRegressionFixture(t, dialect)
			f.ds.Type = types.ConnectorTypeGitLab
			require.NoError(t, f.db.Model(f.ds).UpdateColumn("type", f.ds.Type).Error)
			item := gitLabFixtureItem(1)
			item.FileName = "manifest.json"
			item.Content = []byte(`{"version":1}`)
			_, err := f.svc.ingestItem(f.ctx, f.ds, &item, nil)
			require.NoError(t, err)
			receipt := sinkReceipt(t, f)
			require.NoError(
				t,
				f.db.Model(&types.Knowledge{}).
					Where("id=?", receipt.KnowledgeID).
					Updates(map[string]any{
						"parse_status": "finalizing", "enable_status": "enabled", "pending_subtasks_count": 1,
					}).
					Error,
			)
			original := types.TaskPendingOp{
				TenantID: 7, Scope: "wiki_skipped_ops", ScopeID: f.ds.KnowledgeBaseID,
				TaskType: "wiki:ingest", DedupKey: receipt.KnowledgeID, Op: "ingest", FailCount: 2,
				Payload: json.RawMessage(`{"attempt":1}`), EnqueuedAt: time.Now().UTC(),
			}
			require.NoError(t, f.db.Create(&original).Error)
			require.NoError(t, f.db.First(&original, original.ID).Error)
			item.Content = []byte(`{"version":2}`)
			item.Metadata["gitlab_content_sha256"] = "content-2"
			_, err = f.svc.ingestItem(f.ctx, f.ds, &item, nil)
			require.ErrorIs(t, err, types.ErrOrdinaryCandidatePending)
			h := &streamSyncHandler{svc: f.svc, ds: f.ds, result: &types.SyncResult{}}
			require.NoError(t, h.Emit(f.ctx, item))
			require.Equal(t, "source_version_pending", h.result.Errors[0].Code)
			status, _ := streamingSyncOutcome(h.result)
			require.Equal(t, types.SyncLogStatusPartial, status,
				"durable held item remains an explicit partial failure")
			require.NoError(t, h.Emit(f.ctx, gitLabFixtureItem(2)), "a held version cannot block later files")
			var after types.TaskPendingOp
			require.NoError(t, f.db.First(&after, original.ID).Error)
			require.Equal(t, original, after)
			var current types.Knowledge
			require.NoError(t, f.db.First(&current, "id=?", receipt.KnowledgeID).Error)
			require.Equal(t, "finalizing", current.ParseStatus)
			require.Equal(t, 1, current.PendingSubtasksCount)
			require.Equal(t, 2, f.ks.creates, "only version one and the unrelated later file were created")
		})
	}
}

func TestGitLabCompensationRejectsStaleExecutionAndConfiguration(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		for _, change := range []string{"generation", "configuration"} {
			t.Run(dialect+"/"+change, func(t *testing.T) {
				f := newSinkRegressionFixture(t, dialect)
				f.ds.Type = types.ConnectorTypeGitLab
				require.NoError(t, f.db.Model(f.ds).UpdateColumn("type", f.ds.Type).Error)
				switch change {
				case "generation":
					require.NoError(t, f.db.Model(&types.SyncLog{}).Where("id=?", "sink-run").
						UpdateColumn("execution_generation", 2).Error)
				case "configuration":
					require.NoError(t, f.db.Model(f.ds).UpdateColumn("config", types.JSON(`{"changed":true}`)).Error)
					f.ds.Config = types.JSON(`{"type":"sink-fixture"}`)
				}
				repo := f.svc.dsRepo.(gitLabFailureRepository)
				require.Error(t, repo.RecordGitLabItemFailure(f.ctx, f.ds, &types.GitLabItemFailure{
					ExternalID: "file", ProjectID: "1317", Ref: "master", Path: "file.md", CommitSHA: "old",
				}))
				_, err := repo.ListGitLabItemFailures(f.ctx, f.ds)
				require.Error(t, err)
				require.Error(t, repo.ResolveGitLabItemFailure(f.ctx, f.ds, "file", "accepted"))
			})
		}
	}
}

func TestGitLabFailureClassification(t *testing.T) {
	require.NotEqual(t, werrors.ErrOfficeEncrypted, werrors.ErrImportPrerequisiteMissing)
	kb := &types.KnowledgeBase{}
	err := validateDefaultFileImportRequirements(t.Context(), kb, types.EffectiveProcessConfig{}, "png")
	var app *werrors.AppError
	require.ErrorAs(t, err, &app)
	require.Equal(t, werrors.ErrImportPrerequisiteMissing, app.Code)
	code, _ := syncItemFailure(err)
	require.Equal(t, "prerequisite_not_configured", code)
	for _, raw := range []string{"", `{"bad"`} {
		f := newSinkRegressionFixture(t, "sqlite")
		f.ds.Type = types.ConnectorTypeGitLab
		_, err := f.svc.ingestItem(
			f.ctx,
			f.ds,
			&types.FetchedItem{FileName: "manifest.json", Content: []byte(raw)},
			nil,
		)
		require.Error(t, err)
		code, message := syncItemFailure(err)
		require.Equal(t, "invalid_json_content", code)
		require.NotEmpty(t, message)
	}
	require.False(t, gitLabGlobalIngestFailure(errors.New("storage temporarily unavailable")))
	var f types.GitLabItemFailure
	require.NoError(t, json.Unmarshal([]byte(`{"project_id":"1317"}`), &f))
	require.Equal(t, "1317", f.ProjectID)
}

func TestGitLabFailedCompensationBlocksCheckpoint(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			f := newSinkRegressionFixture(t, dialect)
			f.ds.Type = types.ConnectorTypeGitLab
			require.NoError(t, f.db.Model(f.ds).UpdateColumn("type", f.ds.Type).Error)
			before := append(types.JSON(nil), f.ds.LastSyncCursor...)
			require.NoError(
				t,
				f.db.Callback().Create().Before("gorm:create").Register("reject_gitlab_retry", func(tx *gorm.DB) {
					if op, ok := tx.Statement.Dest.(*types.TaskPendingOp); ok &&
						op.Scope == types.GitLabItemRetryScope {
						_ = tx.AddError(errors.New("synthetic compensation persistence unavailable"))
					}
				}),
			)
			f.ks.failCreate = true
			h := &streamSyncHandler{svc: f.svc, ds: f.ds, result: &types.SyncResult{}}
			err := h.Emit(f.ctx, gitLabFixtureItem(1))
			require.Error(t, err)
			require.Zero(t, h.result.DurableItemFailures)
			require.ErrorIs(t, h.Checkpoint(f.ctx, &types.SyncCursor{}), err)
			require.ErrorIs(t, h.Emit(f.ctx, gitLabFixtureItem(2)), err, "a connector cannot ignore the failed receipt")
			var current types.DataSource
			require.NoError(t, f.db.First(&current, "id=?", f.ds.ID).Error)
			require.JSONEq(t, string(before), string(current.LastSyncCursor))
			var count int64
			require.NoError(
				t,
				f.db.Model(&types.TaskPendingOp{}).Where("scope=?", types.GitLabItemRetryScope).Count(&count).Error,
			)
			require.Zero(t, count)
		})
	}
}
