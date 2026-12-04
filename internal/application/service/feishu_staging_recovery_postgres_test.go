package service

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/datasource"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func testSourceStagingRecoveryRoundTrip(
	ctx context.Context,
	t *testing.T,
	db *gorm.DB,
	original *knowledgeService,
	ds *types.DataSource,
	item *types.FetchedItem,
) {
	for _, name := range []string{
		"v1-failed-v2-published", "v3-after-v2-fetch-refused",
		"permanent-unsupported-remains-failed", "membership-revoked-before-publication",
	} {
		t.Run(name, func(t *testing.T) { testSourceStagingRecoveryScenario(ctx, t, db, original, ds, item, name) })
	}
}

func testSourceStagingRecoveryScenario(
	ctx context.Context,
	t *testing.T,
	db *gorm.DB,
	original *knowledgeService,
	ds *types.DataSource,
	item *types.FetchedItem,
	scenario string,
) {
	t.Helper()
	ctx = types.WithLegacyReceiptSet(ctx)
	tx := db.Begin()
	require.NoError(t, tx.Error)
	defer tx.Rollback()
	source := *ds
	source.Config = types.JSON(`{"resource_ids":["root"]}`)
	source.LegacyAccessState = "active"
	source.SyncSchedule = "0 0 2 * * *"
	source.SyncMode = "incremental"
	source.Status = types.DataSourceStatusError
	source.LastSyncResult = types.JSON(`{"failed":13}`)
	source.ErrorMessage = "retained source failures"
	require.NoError(
		t,
		tx.Model(ds).
			Updates(map[string]any{
				"config": source.Config, "legacy_access_state": "active",
				"sync_schedule": source.SyncSchedule, "sync_mode": "incremental",
				"status": source.Status, "last_sync_result": source.LastSyncResult,
				"error_message": source.ErrorMessage,
			}).
			Error,
	)
	actor := uuid.NewString()
	require.NoError(
		t,
		tx.Create(
			&types.User{
				ID:       actor,
				Username: actor,
				Email:    actor + "@example.invalid",
				TenantID: ds.TenantID,
				IsActive: true,
			},
		).Error,
	)
	require.NoError(
		t,
		tx.Create(
			&types.TenantMember{
				UserID:   actor,
				TenantID: ds.TenantID,
				Role:     types.TenantRoleOwner,
				Status:   types.TenantMemberStatusActive,
			},
		).Error,
	)
	// Application-source management already admits an active tenant owner even
	// when the KB was created by somebody else. Do not invent a creator gate.
	require.NoError(
		t,
		tx.Model(&types.KnowledgeBase{}).
			Where("id=?", ds.KnowledgeBaseID).
			UpdateColumn("creator_id", uuid.NewString()).
			Error,
	)
	ks := &knowledgeService{
		config:        original.config,
		repo:          repository.NewKnowledgeRepository(tx),
		kbService:     &legacyLiveKB{db: tx},
		modelService:  original.modelService,
		tenantService: original.tenantService,
		fileSvc:       original.fileSvc,
	}
	failed := *item
	failed.SourceResourceID = "root"
	failed.FileName = "source.unsupported"
	_, err := ks.StageFeishuLegacyItem(ctx, &source, &failed, nil)
	require.ErrorIs(t, err, ErrInvalidFileType, "the initial failure must be real, before ordinary document creation")
	var resource types.FeishuLegacyResource
	require.NoError(t, tx.Where("data_source_id=? AND external_id=?", ds.ID, item.ExternalID).First(&resource).Error)
	originalAttempt := resource.CurrentAttempt
	var beforeAttempt types.FeishuLegacyAttempt
	require.NoError(t, tx.First(&beforeAttempt, "id=?", originalAttempt).Error)
	var ordinary int64
	require.NoError(t, tx.Model(&types.Knowledge{}).Where("id=?", resource.KnowledgeID).Count(&ordinary).Error)
	require.Zero(t, ordinary, "no fabricated completed/pending ordinary document may admit the retry")
	identity := types.SyncDocumentDeferral{SourceResourceID: "root", ExternalID: item.ExternalID}
	failures := map[string]any{
		identity.Key(): map[string]any{
			"source_resource_id": "root",
			"external_id":        item.ExternalID,
			"source_version":     strconv.FormatInt(failed.UpdatedAt.Unix(), 10),
			"attempts":           3,
			"code":               "unsupported_file_type",
		},
	}
	cursor, err := json.Marshal(
		&types.SyncCursor{ConnectorCursor: map[string]any{"feishu_failed_documents_v1": failures}},
	)
	require.NoError(t, err)
	source.LastSyncCursor = cursor
	require.NoError(t, tx.Model(ds).UpdateColumn("last_sync_cursor", source.LastSyncCursor).Error)
	current := *item
	current.SourceResourceID = "root"
	current.UpdatedAt = failed.UpdatedAt.Add(time.Second)
	registry := datasource.NewConnectorRegistry()
	connector := &exactDocumentReparseConnector{kind: ds.Type, item: current}
	require.NoError(t, registry.Register(connector))
	svc := &DataSourceService{
		dsRepo:            repository.NewDataSourceRepository(tx),
		syncLogRepo:       repository.NewSyncLogRepository(tx),
		knowledgeService:  ks,
		kbService:         ks.kbService,
		connectorRegistry: registry,
		feishuIdentity:    &FeishuPersonalService{db: tx},
	}
	requestCtx := types.WithCaller(ctx, types.Caller{TenantID: ds.TenantID, UserID: actor, Role: types.TenantRoleOwner})
	requestCtx = context.WithValue(requestCtx, types.UserIDContextKey, actor)
	requestCtx = context.WithValue(
		requestCtx,
		types.PrincipalContextKey,
		types.Principal{Type: types.PrincipalWebUser, ID: actor},
	)
	plan, err := svc.StagingRecoveryPlan(requestCtx, ds.ID, resource.ID)
	require.NoError(t, err)
	require.Equal(t, 3, plan.OriginalAttempts)
	require.Equal(t, originalAttempt, plan.AttemptID)
	_, err = svc.RequestStagingRecovery(requestCtx, ds.ID, resource.ID, "stale-preview", nil)
	require.Error(t, err)
	for _, principal := range []types.Principal{
		{}, {Type: types.PrincipalWebUser, ID: "different-owner"}, {Type: types.PrincipalAPITenant, ID: actor},
	} {
		denied := context.WithValue(requestCtx, types.PrincipalContextKey, principal)
		_, err = svc.StagingRecoveryPlan(denied, ds.ID, resource.ID)
		var app *apperrors.AppError
		require.ErrorAs(t, err, &app)
		require.Equal(t, 403, app.HTTPCode)
	}
	foreign := types.WithCaller(
		requestCtx,
		types.Caller{TenantID: ds.TenantID + 1, UserID: actor, Role: types.TenantRoleOwner},
	)
	_, err = svc.StagingRecoveryPlan(foreign, ds.ID, resource.ID)
	require.Error(t, err)
	// User pause and root removal remain authoritative; neither creates work.
	require.NoError(t, tx.Model(ds).UpdateColumn("status", "paused").Error)
	_, err = svc.RequestStagingRecovery(requestCtx, ds.ID, resource.ID, plan.BindingSHA256, nil)
	require.Error(t, err)
	require.NoError(t, tx.Model(ds).UpdateColumn("status", "error").Error)
	require.NoError(t, tx.Model(ds).UpdateColumn("config", types.JSON(`{"resource_ids":["other-root"]}`)).Error)
	_, err = svc.RequestStagingRecovery(requestCtx, ds.ID, resource.ID, plan.BindingSHA256, nil)
	require.Error(t, err)
	require.NoError(t, tx.Model(ds).UpdateColumn("config", source.Config).Error)
	// A changed live model invalidates the preview even when its ID is stable.
	var kb types.KnowledgeBase
	require.NoError(t, tx.First(&kb, "id=?", ds.KnowledgeBaseID).Error)
	var model types.Model
	require.NoError(t, tx.First(&model, "id=?", kb.EmbeddingModelID).Error)
	previousModelName := model.Name
	require.NoError(t, tx.Model(&model).UpdateColumn("name", "changed").Error)
	_, err = svc.RequestStagingRecovery(requestCtx, ds.ID, resource.ID, plan.BindingSHA256, nil)
	require.Error(t, err)
	require.NoError(t, tx.Model(&model).UpdateColumn("name", previousModelName).Error)
	accepted, err := svc.RequestStagingRecovery(requestCtx, ds.ID, resource.ID, plan.BindingSHA256, nil)
	require.NoError(t, err)
	duplicate, err := svc.RequestStagingRecovery(requestCtx, ds.ID, resource.ID, plan.BindingSHA256, nil)
	require.NoError(t, err)
	require.Equal(t, accepted.ID, duplicate.ID)
	// Ownership can be withdrawn after acceptance. It must stop the exact intent
	// before connector access, retaining that intent's original attempt budget.
	require.NoError(
		t,
		tx.Model(&types.TenantMember{}).
			Where("user_id=? AND tenant_id=?", actor, ds.TenantID).
			UpdateColumn("status", types.TenantMemberStatusSuspended).
			Error,
	)
	config, err := source.ParseConfig()
	require.NoError(t, err)
	handled, err := svc.drainSourceDocumentReparse(ctx, &source, config, nil, nil)
	require.NoError(t, err)
	require.True(t, handled)
	store, err := repository.FeishuLegacyStoreFor(ks.repo)
	require.NoError(t, err)
	rejected, err := store.SourceStagingRecoveryStatus(ctx, &source, resource.ID)
	require.NoError(t, err)
	require.Equal(t, "failed", rejected.State)
	require.Equal(t, 1, rejected.Attempts)
	require.NoError(
		t,
		tx.Model(&types.TenantMember{}).
			Where("user_id=? AND tenant_id=?", actor, ds.TenantID).
			UpdateColumn("status", types.TenantMemberStatusActive).
			Error,
	)
	plan, err = svc.StagingRecoveryPlan(requestCtx, ds.ID, resource.ID)
	require.NoError(t, err)
	accepted, err = svc.RequestStagingRecovery(requestCtx, ds.ID, resource.ID, plan.BindingSHA256, nil)
	require.NoError(t, err)
	require.NotEqual(t, rejected.ID, accepted.ID)
	if scenario == "v3-after-v2-fetch-refused" {
		connector.snapshot = func(context.Context) (*types.FetchedItem, error) {
			v3 := current
			v3.UpdatedAt = v3.UpdatedAt.Add(time.Second)
			v3.Content = []byte("changed v3 snapshot must remain private")
			return &v3, nil
		}
	}
	if scenario == "permanent-unsupported-remains-failed" {
		connector.item = failed
	}
	if scenario == "membership-revoked-before-publication" {
		connector.snapshot = func(context.Context) (*types.FetchedItem, error) {
			require.NoError(
				t,
				tx.Model(&types.TenantMember{}).
					Where("user_id=? AND tenant_id=?", actor, ds.TenantID).
					UpdateColumn("status", types.TenantMemberStatusSuspended).
					Error,
			)
			fresh := current
			return &fresh, nil
		}
	}
	handled, err = svc.drainSourceDocumentReparse(ctx, &source, config, nil, nil)
	require.NoError(t, err)
	require.True(t, handled)
	status, err := store.SourceStagingRecoveryStatus(ctx, &source, resource.ID)
	require.NoError(t, err)
	var vectors int64
	require.NoError(
		t,
		tx.Raw("SELECT count(*) FROM embeddings WHERE knowledge_id=?", resource.KnowledgeID).Scan(&vectors).Error,
	)
	if scenario != "v1-failed-v2-published" {
		require.Equal(t, "failed", status.State, status.ErrorCode)
		expectedCode := "latest_source_snapshot_changed"
		if scenario == "permanent-unsupported-remains-failed" {
			expectedCode = "unsupported_file_type"
		}
		if scenario == "membership-revoked-before-publication" {
			expectedCode = "staging_recovery_authority_changed"
		}
		require.Equal(t, expectedCode, status.ErrorCode)
		require.NoError(t, tx.Model(&types.Knowledge{}).Where("id=?", resource.KnowledgeID).Count(&ordinary).Error)
		require.Zero(t, ordinary)
		require.Zero(t, vectors)
	} else {
		require.Equal(t, "completed", status.State, status.ErrorCode)
		var published types.Knowledge
		require.NoError(t, tx.First(&published, "id=?", resource.KnowledgeID).Error)
		require.Equal(t, types.ParseStatusCompleted, published.ParseStatus)
		require.Positive(t, vectors)
		confirmed, err := store.ConfirmSourceReparsePublication(
			ctx, &source, "root", item.ExternalID, strconv.FormatInt(current.UpdatedAt.Unix(), 10))
		require.NoError(t, err)
		require.True(t, confirmed, "normal traversal must recognize the actual v2 receipt")
	}
	var oldAttempt types.FeishuLegacyAttempt
	require.NoError(t, tx.First(&oldAttempt, "id=?", originalAttempt).Error)
	require.Equal(t, beforeAttempt.Manifest, oldAttempt.Manifest)
	require.Equal(t, beforeAttempt.SourceHash, oldAttempt.SourceHash)
	var retained types.DataSource
	require.NoError(t, tx.First(&retained, "id=?", ds.ID).Error)
	require.JSONEq(t, string(cursor), string(retained.LastSyncCursor))
	require.Equal(t, source.SyncSchedule, retained.SyncSchedule)
	require.Equal(t, "incremental", retained.SyncMode)
	var oldRequest types.TaskPendingOp
	require.NoError(t, tx.Where("payload->>'id'=?", rejected.ID).First(&oldRequest).Error)
	var oldPayload types.FeishuDocumentReparse
	require.NoError(t, json.Unmarshal(oldRequest.Payload, &oldPayload))
	require.Equal(t, 1, oldPayload.Attempts)
	require.Equal(t, 3, oldPayload.StagingRecovery.FailureAttempts)
	if scenario == "v1-failed-v2-published" {
		_, err = svc.StagingRecoveryPlan(requestCtx, ds.ID, resource.ID)
		require.Error(t, err, "already published documents must use the normal document path")
		owner, ok := types.SyncExecutionFromContext(ctx)
		require.True(t, ok)
		var run types.SyncLog
		require.NoError(t, tx.First(&run, "id=?", owner.SyncLogID).Error)
		localResult := &types.SyncResult{DocumentOnly: true, Total: 1, Updated: 1}
		resultJSON, err := localResult.ToJSON()
		require.NoError(t, err)
		require.NoError(
			t,
			svc.updateSyncRunResult(ctx, &source, &run, localResult, resultJSON, types.SyncLogStatusSuccess, "", false),
		)
		var finalSource types.DataSource
		require.NoError(t, tx.First(&finalSource, "id=?", ds.ID).Error)
		require.Equal(t, types.DataSourceStatusError, finalSource.Status)
		require.JSONEq(t, `{"failed":13}`, string(finalSource.LastSyncResult))
		require.Equal(t, "retained source failures", finalSource.ErrorMessage)
		require.JSONEq(t, string(cursor), string(finalSource.LastSyncCursor))
		var finalRun types.SyncLog
		require.NoError(t, tx.First(&finalRun, "id=?", run.ID).Error)
		require.Equal(t, types.SyncLogStatusSuccess, finalRun.Status)
		var local types.SyncResult
		require.NoError(t, json.Unmarshal(finalRun.Result, &local))
		require.True(t, local.DocumentOnly)
	}
}
