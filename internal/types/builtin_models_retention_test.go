package types

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func seedBuiltinRetentionModels(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, id := range []string{"retained-model", "not-in-current-file"} {
		require.NoError(t, db.Create(&Model{
			ID: id, Name: id, Type: ModelTypeKnowledgeQA, Source: ModelSourceRemote,
			Status: ModelStatusActive, IsBuiltin: true, ManagedBy: BuiltinModelManagedBy,
		}).Error)
	}
}

func requireBuiltinRetentionModels(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, id := range []string{"retained-model", "not-in-current-file"} {
		live, deleted := countModels(t, db, id)
		require.Equal(t, int64(1), live, "incomplete reconcile must retain %s", id)
		require.Zero(t, deleted)
	}
}

func TestBuiltinReconcileIncompleteConfigPreservesModels(t *testing.T) {
	for name, body := range map[string]string{
		"missing-list": "unrelated_key: true\n",
		"null-list":    "builtin_models: null\n",
		"empty-file":   "",
		"invalid-entry": `builtin_models:
  - id: retained-model
    name: retained-model
    type: MisspelledType
    source: remote
`,
		"missing-id": `builtin_models:
  - name: retained-model
    type: KnowledgeQA
    source: remote
`,
	} {
		t.Run(name, func(t *testing.T) {
			db := setupBuiltinModelsDB(t)
			seedBuiltinRetentionModels(t, db)
			require.NoError(t, LoadBuiltinModelsConfig(context.Background(), db, writeYAML(t, body)))
			requireBuiltinRetentionModels(t, db)
		})
	}
}

func TestBuiltinReconcileWriteFailurePreservesModels(t *testing.T) {
	db := setupBuiltinModelsDB(t)
	seedBuiltinRetentionModels(t, db)
	require.NoError(t, db.Exec(`CREATE TRIGGER reject_model_fixture BEFORE INSERT ON models
WHEN NEW.id = 'retained-model' BEGIN SELECT RAISE(ABORT, 'controlled model write failure'); END`).Error)
	body := `builtin_models:
  - id: retained-model
    name: revised-model
    type: KnowledgeQA
    source: remote
`
	require.NoError(t, LoadBuiltinModelsConfig(context.Background(), db, writeYAML(t, body)))
	requireBuiltinRetentionModels(t, db)
	var model Model
	require.NoError(t, db.First(&model, "id = ?", "retained-model").Error)
	require.Equal(t, "retained-model", model.Name)
}

func TestBuiltinReconcileLookupFailurePreservesModels(t *testing.T) {
	db := setupBuiltinModelsDB(t)
	seedBuiltinRetentionModels(t, db)
	const callback = "fixture:reject-model-lookup"
	lookupError := errors.New("controlled model lookup failure")
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register(callback, func(tx *gorm.DB) {
		require.ErrorIs(t, tx.AddError(lookupError), lookupError)
	}))
	body := `builtin_models:
  - id: retained-model
    name: revised-model
    type: KnowledgeQA
    source: remote
`
	err := LoadBuiltinModelsConfig(context.Background(), db, writeYAML(t, body))
	require.NoError(t, db.Callback().Query().Remove(callback))
	require.NoError(t, err)
	requireBuiltinRetentionModels(t, db)
}

func TestBuiltinReconcileDefaultResetFailurePreservesModels(t *testing.T) {
	db := setupBuiltinModelsDB(t)
	seedBuiltinRetentionModels(t, db)
	const callback = "fixture:reject-default-update"
	updateError := errors.New("controlled default update failure")
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register(callback, func(tx *gorm.DB) {
		require.ErrorIs(t, tx.AddError(updateError), updateError)
	}))
	body := `builtin_models:
  - id: retained-model
    name: revised-model
    type: KnowledgeQA
    source: remote
    is_default: true
`
	err := LoadBuiltinModelsConfig(context.Background(), db, writeYAML(t, body))
	require.NoError(t, db.Callback().Update().Remove(callback))
	require.NoError(t, err)
	requireBuiltinRetentionModels(t, db)
}
