package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestPersonalRecoveryExactAccessMetadataHidesPrivateOwner(t *testing.T) {
	f := v2PostgresFixture(t)
	t.Setenv("FEISHU_PERSONAL_EXACT_RECOVERY", "1")
	require.NoError(t, f.db.AutoMigrate(&types.KnowledgeBase{}))
	f.s.kbs = &v2QuickKB{db: f.db}
	kb, err := f.s.CreatePrivateKnowledgeBase(f.ctx, "private metadata lookup")
	require.NoError(t, err)
	payload, err := json.Marshal(map[string]string{"knowledge_base_id": kb.ID})
	require.NoError(t, err)
	require.NoError(t, f.db.Create(&types.TaskPendingOp{
		Scope: types.PersonalExactReceiptScope, ScopeID: "private-metadata", TenantID: 1,
		DedupKey: "private-metadata", Op: "staging", EnqueuedAt: time.Now(), Payload: payload,
	}).Error)
	svc := &knowledgeBaseService{personalRecovery: f.p}
	caller := func(user string) context.Context {
		ctx := types.WithPrincipal(f.userContext(user), types.Principal{Type: types.PrincipalWebUser, ID: user})
		return types.WithCaller(ctx, types.Caller{TenantID: 1, UserID: user, Role: types.TenantRoleContributor})
	}
	row, err := svc.GetKnowledgeBaseAccessMetadata(caller("A"), kb.ID)
	require.NoError(t, err)
	require.Equal(t, "A", row.PrivateOwnerID)
	row, err = svc.GetKnowledgeBaseAccessMetadata(caller("B"), kb.ID)
	require.Nil(t, row)
	require.ErrorIs(t, err, repository.ErrKnowledgeBaseNotFound)
	ctx, cancel := context.WithCancel(caller("B"))
	cancel()
	_, err = svc.GetKnowledgeBaseAccessMetadata(ctx, kb.ID)
	require.ErrorIs(t, err, context.Canceled, "a failed database observation is not a permission verdict")
}

func TestPersonalRecoveryExactAccessMetadataPreservesStorageSelection(t *testing.T) {
	f := newMVPFixture(t)
	t.Setenv("FEISHU_PERSONAL_EXACT_RECOVERY", "1")
	require.NoError(t, f.db.AutoMigrate(&types.KnowledgeBase{}, &types.DataSource{}))
	require.NoError(t, f.db.Exec(`CREATE TABLE feishu_legacy_resources (
id text PRIMARY KEY,tenant_id bigint,knowledge_base_id text,knowledge_id text,state text)`).Error)
	require.NoError(t, f.db.Create(&types.DataSource{
		ID: "held-sibling", TenantID: 1, KnowledgeBaseID: "kb", Type: "feishu_drive",
		LegacyAccessState: "revoked", Config: types.JSON(`{}`),
	}).Error)
	require.NoError(t, f.db.Exec(`UPDATE knowledge_bases SET
storage_backend_id='bound-storage',storage_provider_config='{"provider":"local","unexpected_secret":"secret-marker"}',
description='restricted-description',generated_profile='{"summary":"restricted-profile"}' WHERE id='kb'`).Error)
	require.NoError(t, f.db.Create(&types.TaskPendingOp{
		Scope: types.PersonalExactReceiptScope, ScopeID: "exact", TenantID: 1,
		DedupKey: "exact", Op: "staging", EnqueuedAt: time.Now(),
		Payload: json.RawMessage(`{"knowledge_base_id":"kb"}`),
	}).Error)
	require.NoError(t, f.db.Exec("UPDATE tenant_members SET role='viewer' WHERE user_id='B'").Error)
	types.EnableLegacyReadGuards(f.db)
	ctx := types.WithPrincipal(personalUser("B"), types.Principal{Type: types.PrincipalWebUser, ID: "B"})
	ctx = types.WithCaller(ctx, types.Caller{TenantID: 1, UserID: "B", Role: types.TenantRoleViewer})
	svc := &knowledgeBaseService{personalRecovery: f.p}
	row, err := svc.GetKnowledgeBaseAccessMetadata(ctx, "kb")
	require.NoError(t, err)
	require.NotNil(t, row.StorageBackendID)
	require.Equal(t, "bound-storage", *row.StorageBackendID)
	require.NotNil(t, row.StorageProviderConfig)
	require.Equal(t, "local", row.StorageProviderConfig.Provider)
	data, err := json.Marshal(row)
	require.NoError(t, err)
	require.NotContains(t, string(data), "restricted-description")
	require.NotContains(t, string(data), "restricted-profile")
	require.NotContains(t, string(data), "secret-marker")
	var protected types.KnowledgeBase
	require.NoError(t, f.db.WithContext(ctx).Where("id='kb'").First(&protected).Error,
		"workspace metadata stays available during source recovery")
	require.ErrorIs(t, types.CheckLegacySourceRead(f.db.WithContext(ctx), "exact", "kb"),
		types.ErrLegacySourceRestricted, "metadata access does not authorize an unfinished document")
	foreign := types.WithCaller(ctx, types.Caller{TenantID: 2, UserID: "B", Role: types.TenantRoleViewer})
	_, err = svc.GetKnowledgeBaseAccessMetadata(foreign, "kb")
	require.Error(t, err)
}
