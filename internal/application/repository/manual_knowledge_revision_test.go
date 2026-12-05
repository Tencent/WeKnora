package repository

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func manualRevisionDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.Knowledge{}, &types.ManualKnowledgeRevision{}))
	return db
}

func manualSource(t *testing.T, content string, version int) *types.Knowledge {
	t.Helper()
	k := &types.Knowledge{
		ID: "document", TenantID: 7, KnowledgeBaseID: "kb", Title: "Runbook",
		Type: types.KnowledgeTypeManual, CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	require.NoError(t, k.SetManualMetadata(types.NewManualKnowledgeMetadata(content, "draft", version)))
	return k
}

func TestManualRevisionSnapshotsFullSourceAndRejectsStaleWrites(t *testing.T) {
	db := manualRevisionDB(t)
	repo := NewKnowledgeRepository(db)
	ctx := types.WithCaller(context.Background(), types.Caller{TenantID: 7, UserID: "editor"})
	k := manualSource(t, "# Wi-Fi\nOld instructions\n", 1)
	require.NoError(t, repo.SaveManualKnowledgeRevision(ctx, k, 0))
	stale := *k
	k.Title = "IT runbook"
	require.NoError(t, k.SetManualMetadata(types.NewManualKnowledgeMetadata("# Wi-Fi\nNew instructions\n", "draft", 2)))
	require.NoError(t, repo.SaveManualKnowledgeRevision(ctx, k, 1))
	require.NoError(t, stale.SetManualMetadata(types.NewManualKnowledgeMetadata("stale edit", "draft", 2)))
	require.ErrorIs(t, repo.SaveManualKnowledgeRevision(ctx, &stale, 1), ErrManualKnowledgeConflict)
	old, err := repo.GetManualKnowledgeRevision(ctx, 7, k.ID, 1)
	require.NoError(t, err)
	require.Equal(t, "# Wi-Fi\nOld instructions\n", old.Content)
	require.Equal(t, "editor", old.EditorID)
	latest, err := repo.GetManualKnowledgeRevision(ctx, 7, k.ID, 2)
	require.NoError(t, err)
	require.Equal(t, "IT runbook", latest.Title)
	rows, err := repo.ListManualKnowledgeRevisions(ctx, 7, k.ID, 0, 1)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, 2, rows[0].Version)
	require.Empty(t, rows[0].Content, "listing must not load every full-source snapshot")
	rows, err = repo.ListManualKnowledgeRevisions(ctx, 7, k.ID, 2, 20)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, 1, rows[0].Version)
	_, err = repo.GetManualKnowledgeRevision(ctx, 8, k.ID, 1)
	require.ErrorIs(t, err, ErrKnowledgeNotFound)
	stored, err := repo.GetKnowledgeByID(ctx, 7, k.ID)
	require.NoError(t, err)
	meta, err := stored.ManualMetadata()
	require.NoError(t, err)
	require.Equal(t, latest.Content, meta.Content)
}

func TestManualRevisionKeepsLegacyBaselineAndSkipsUnchangedContent(t *testing.T) {
	db := manualRevisionDB(t)
	repo := NewKnowledgeRepository(db)
	ctx := context.Background()
	k := manualSource(t, "Original", 7)
	require.NoError(t, repo.CreateKnowledge(ctx, k))
	require.NoError(t, k.SetManualMetadata(types.NewManualKnowledgeMetadata("Revised", "draft", 8)))
	require.NoError(t, repo.SaveManualKnowledgeRevision(ctx, k, 7))
	baseline, err := repo.GetManualKnowledgeRevision(ctx, 7, k.ID, 7)
	require.NoError(t, err)
	require.Empty(t, baseline.EditorID, "pre-tracking editor is unknown")
	require.Equal(t, "Original", baseline.Content)
	require.NoError(t, k.SetManualMetadata(types.NewManualKnowledgeMetadata("Revised", "publish", 9)))
	require.NoError(t, repo.SaveManualKnowledgeRevision(ctx, k, 8))
	rows, err := repo.ListManualKnowledgeRevisions(ctx, 7, k.ID, 0, 20)
	require.NoError(t, err)
	require.Len(t, rows, 2, "status-only saves must not invent a content revision")
}

func TestManualRevisionHistoryFailureRollsBackSourceCreation(t *testing.T) {
	db := manualRevisionDB(t)
	require.NoError(t, db.Migrator().DropTable(&types.ManualKnowledgeRevision{}))
	k := manualSource(t, "Must not survive", 1)
	require.Error(t, NewKnowledgeRepository(db).SaveManualKnowledgeRevision(context.Background(), k, 0))
	var count int64
	require.NoError(t, db.Model(&types.Knowledge{}).Count(&count).Error)
	require.Zero(t, count)
}

func TestManualRevisionHistoryFailureRollsBackSourceEdit(t *testing.T) {
	db := manualRevisionDB(t)
	repo := NewKnowledgeRepository(db)
	ctx := context.Background()
	k := manualSource(t, "Original", 1)
	require.NoError(t, repo.SaveManualKnowledgeRevision(ctx, k, 0))
	require.NoError(t, db.Exec(`CREATE TRIGGER reject_revision BEFORE INSERT ON manual_knowledge_revisions
		WHEN NEW.version = 2 BEGIN SELECT RAISE(ABORT, 'history unavailable'); END`).Error)
	require.NoError(t, k.SetManualMetadata(types.NewManualKnowledgeMetadata("Must roll back", "draft", 2)))
	require.Error(t, repo.SaveManualKnowledgeRevision(ctx, k, 1))
	stored, err := repo.GetKnowledgeByID(ctx, 7, k.ID)
	require.NoError(t, err)
	meta, err := stored.ManualMetadata()
	require.NoError(t, err)
	require.Equal(t, "Original", meta.Content)
	require.Equal(t, 1, meta.Version)
}

func TestManualRevisionStaleWorkersCannotRollBackSource(t *testing.T) {
	db := manualRevisionDB(t)
	repo := NewKnowledgeRepository(db)
	ctx := context.Background()
	k := manualSource(t, "Original", 1)
	require.NoError(t, repo.SaveManualKnowledgeRevision(ctx, k, 0))
	stale := *k
	k.Title = "New title"
	require.NoError(t, k.SetManualMetadata(types.NewManualKnowledgeMetadata("New source", "draft", 2)))
	require.NoError(t, repo.SaveManualKnowledgeRevision(ctx, k, 1))
	stale.Description = "Worker summary"
	require.NoError(t, repo.UpdateKnowledge(ctx, &stale))
	require.NoError(t, repo.UpdateKnowledgeBatch(ctx, []*types.Knowledge{&stale}))
	metadata, err := stale.Metadata.Map()
	require.NoError(t, err)
	metadata["process_overrides"] = map[string]any{"enable_summary": false}
	encoded, err := json.Marshal(metadata)
	require.NoError(t, err)
	require.NoError(t, repo.UpdateKnowledgeColumn(ctx, k.ID, "metadata", types.JSON(encoded)))
	stored, err := repo.GetKnowledgeByID(ctx, 7, k.ID)
	require.NoError(t, err)
	meta, err := stored.ManualMetadata()
	require.NoError(t, err)
	require.Equal(t, "New source", meta.Content)
	require.Equal(t, 2, meta.Version)
	require.Equal(t, "New title", stored.Title)
	require.Equal(t, "Worker summary", stored.Description)
}
