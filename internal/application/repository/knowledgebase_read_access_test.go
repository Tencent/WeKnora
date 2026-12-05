package repository

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestKBReadAccessPersistsAndSurvivesStaleSettingsSave(t *testing.T) {
	db := setupKBTestDB(t)
	require.NoError(t, db.Exec("ALTER TABLE knowledge_bases ADD COLUMN read_access JSON").Error)
	repo := NewKnowledgeBaseRepository(db)
	ctx := context.Background()
	kb := &types.KnowledgeBase{ID: "kb", TenantID: 7, Name: "IT", EmbeddingModelID: "embed", SummaryModelID: "chat"}
	require.NoError(t, repo.CreateKnowledgeBase(ctx, kb))
	stale, err := repo.GetKnowledgeBaseByID(ctx, kb.ID)
	require.NoError(t, err)
	policy := &types.KBReadAccess{Mode: "restricted", Roles: []types.TenantRole{types.TenantRoleContributor}}
	require.NoError(t, repo.SetKnowledgeBaseReadAccess(ctx, 7, kb.ID, policy))
	stale.Name = "IT runbooks"
	require.NoError(t, repo.UpdateKnowledgeBase(ctx, stale))
	got, err := repo.GetKnowledgeBaseByID(ctx, kb.ID)
	require.NoError(t, err)
	require.Equal(t, policy, got.ReadAccess)
	require.Equal(t, stale.Name, got.Name)
	require.ErrorIs(t, repo.SetKnowledgeBaseReadAccess(ctx, 8, kb.ID, &types.KBReadAccess{Mode: "workspace"}),
		ErrKnowledgeBaseNotFound)
	require.NoError(t, repo.SetKnowledgeBaseReadAccess(ctx, 7, kb.ID, &types.KBReadAccess{Mode: "workspace"}))
	got, err = repo.GetKnowledgeBaseByID(ctx, kb.ID)
	require.NoError(t, err)
	require.Equal(t, "workspace", got.ReadAccess.Mode)
}
