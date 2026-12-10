package repository

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// A worker that loaded its snapshot before the delete claimed the row must not
// be able to write that snapshot back. UpdateKnowledge is a full-row Save whose
// only WHERE is the primary key, so without a status guard the worker's stale
// 'processing' overwrites the claim: the row leaves the deleting state, its
// error message is cleared, the document reappears in the list, and enrichment
// starts fanning out subtasks again for a document the user asked to delete.
func TestUpdateKnowledgeMustNotResurrectADeletingRow(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+uuid.NewString()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.Knowledge{}))
	repo := NewKnowledgeRepository(db)
	ctx := context.Background()

	row := &types.Knowledge{
		ID:              "doc",
		TenantID:        7,
		KnowledgeBaseID: "kb",
		Title:           "doc",
		Type:            "file",
		ParseStatus:     types.ParseStatusProcessing,
	}
	require.NoError(t, repo.CreateKnowledge(ctx, row))

	// The worker read this snapshot before the delete arrived.
	stale, err := repo.GetKnowledgeByIDOnly(ctx, "doc")
	require.NoError(t, err)
	require.Equal(t, types.ParseStatusProcessing, stale.ParseStatus)

	// The request path claims the row for deletion.
	claimed, err := repo.ClaimKnowledgeForDeletion(
		ctx, 7, "kb", types.ParseStatusProcessing, []string{"doc"}, "delete claimed",
	)
	require.NoError(t, err)
	require.Equal(t, int64(1), claimed)

	// The worker finishes its attempt and writes its stale snapshot back.
	stale.ParseStatus = types.ParseStatusProcessing
	stale.ErrorMessage = ""
	require.NoError(t, repo.UpdateKnowledge(ctx, stale))

	current, err := repo.GetKnowledgeByIDOnly(ctx, "doc")
	require.NoError(t, err)
	require.Equal(t, types.ParseStatusDeleting, current.ParseStatus,
		"a stale worker write must not undo a claimed delete")
	require.Equal(t, "delete claimed", current.ErrorMessage,
		"the delete claim's message must survive the stale write")
}

// The guard must not turn UpdateKnowledge into a no-op for ordinary writes: a
// row in any other status still takes the full-row update, zero values included.
func TestUpdateKnowledgeStillWritesRowsThatAreNotBeingDeleted(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+uuid.NewString()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.Knowledge{}))
	repo := NewKnowledgeRepository(db)
	ctx := context.Background()

	row := &types.Knowledge{
		ID:              "doc",
		TenantID:        7,
		KnowledgeBaseID: "kb",
		Title:           "before",
		Type:            "file",
		ParseStatus:     types.ParseStatusProcessing,
		ErrorMessage:    "old failure",
	}
	require.NoError(t, repo.CreateKnowledge(ctx, row))

	row.Title = "after"
	row.ParseStatus = types.ParseStatusCompleted
	row.ErrorMessage = ""
	require.NoError(t, repo.UpdateKnowledge(ctx, row))

	current, err := repo.GetKnowledgeByIDOnly(ctx, "doc")
	require.NoError(t, err)
	require.Equal(t, "after", current.Title)
	require.Equal(t, types.ParseStatusCompleted, current.ParseStatus)
	require.Empty(t, current.ErrorMessage, "zero values must still be written")
}

// Column-wise writes bypass UpdateKnowledge, so the same guard has to sit on
// them: a datasource replacement or an empty manual document writes the status
// long after the caller decided the row was its own.
func TestUpdateKnowledgeColumnsMustNotResurrectADeletingRow(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+uuid.NewString()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.Knowledge{}))
	repo := NewKnowledgeRepository(db)
	ctx := context.Background()

	row := &types.Knowledge{
		ID:              "doc",
		TenantID:        7,
		KnowledgeBaseID: "kb",
		Title:           "doc",
		Type:            "file",
		ParseStatus:     types.ParseStatusProcessing,
	}
	require.NoError(t, repo.CreateKnowledge(ctx, row))
	claimed, err := repo.ClaimKnowledgeForDeletion(
		ctx, 7, "kb", types.ParseStatusProcessing, []string{"doc"}, "delete claimed",
	)
	require.NoError(t, err)
	require.Equal(t, int64(1), claimed)

	require.NoError(t, repo.UpdateKnowledgeColumns(ctx, "doc", map[string]interface{}{
		"parse_status":  types.ParseStatusPending,
		"error_message": "",
	}))

	current, err := repo.GetKnowledgeByIDOnly(ctx, "doc")
	require.NoError(t, err)
	require.Equal(t, types.ParseStatusDeleting, current.ParseStatus,
		"a column write must not undo a claimed delete")
	require.Equal(t, "delete claimed", current.ErrorMessage)
}

// The guard keys off the write, not the method: a column write that leaves the
// status alone still has to reach a deleting row, because the delete path itself
// records progress there.
func TestUpdateKnowledgeColumnsWithoutStatusStillWritesADeletingRow(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+uuid.NewString()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.Knowledge{}))
	repo := NewKnowledgeRepository(db)
	ctx := context.Background()

	row := &types.Knowledge{
		ID:              "doc",
		TenantID:        7,
		KnowledgeBaseID: "kb",
		Title:           "doc",
		Type:            "file",
		ParseStatus:     types.ParseStatusProcessing,
	}
	require.NoError(t, repo.CreateKnowledge(ctx, row))
	claimed, err := repo.ClaimKnowledgeForDeletion(
		ctx, 7, "kb", types.ParseStatusProcessing, []string{"doc"}, "delete claimed",
	)
	require.NoError(t, err)
	require.Equal(t, int64(1), claimed)

	require.NoError(t, repo.UpdateKnowledgeColumns(ctx, "doc", map[string]interface{}{
		"summary_status": types.SummaryStatusFailed,
	}))

	var current types.Knowledge
	require.NoError(t, db.Where("id = ?", "doc").First(&current).Error)
	require.Equal(t, types.ParseStatusDeleting, current.ParseStatus)
	require.Equal(t, types.SummaryStatusFailed, current.SummaryStatus,
		"a non-status column must still be written on a deleting row")
}

// The "skipped" contract: a write that does not land reports success (the worker
// paths must not spin on a row a delete owns) but the UnlessDeleting variants say
// so, which is what lets a user-facing caller answer with a conflict.
func TestUpdateKnowledgeReportsSkippedWritesWithoutFailing(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+uuid.NewString()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.Knowledge{}))
	repo := NewKnowledgeRepository(db)
	ctx := context.Background()

	missing := &types.Knowledge{ID: "never-existed", ParseStatus: types.ParseStatusProcessing}
	require.NoError(t, repo.UpdateKnowledge(ctx, missing), "a missing row must not error")
	written, err := repo.UpdateKnowledgeUnlessDeleting(ctx, missing)
	require.NoError(t, err)
	require.False(t, written, "a missing row must be reported as not written")

	row := &types.Knowledge{
		ID: "doc", TenantID: 7, KnowledgeBaseID: "kb", Title: "doc", Type: "file",
		ParseStatus: types.ParseStatusProcessing,
	}
	require.NoError(t, repo.CreateKnowledge(ctx, row))
	claimed, err := repo.ClaimKnowledgeForDeletion(
		ctx, 7, "kb", types.ParseStatusProcessing, []string{"doc"}, "delete claimed",
	)
	require.NoError(t, err)
	require.Equal(t, int64(1), claimed)

	written, err = repo.UpdateKnowledgeUnlessDeleting(ctx, row)
	require.NoError(t, err)
	require.False(t, written, "a claimed row must be reported as not written")

	written, err = repo.UpdateKnowledgeColumnsUnlessDeleting(ctx, "doc", map[string]interface{}{
		"parse_status": types.ParseStatusPending,
	})
	require.NoError(t, err)
	require.False(t, written)
}

// GORM resolves a map/column key through FieldsByDBName and then FieldsByName, so
// writing the Go field name produces the same SET clause. A guard that only knows
// the column name would let this write through.
func TestStatusGuardAcceptsTheGoFieldNameToo(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+uuid.NewString()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.Knowledge{}))
	repo := NewKnowledgeRepository(db)
	ctx := context.Background()

	row := &types.Knowledge{
		ID: "doc", TenantID: 7, KnowledgeBaseID: "kb", Title: "doc", Type: "file",
		ParseStatus: types.ParseStatusProcessing,
	}
	require.NoError(t, repo.CreateKnowledge(ctx, row))
	claimed, err := repo.ClaimKnowledgeForDeletion(
		ctx, 7, "kb", types.ParseStatusProcessing, []string{"doc"}, "delete claimed",
	)
	require.NoError(t, err)
	require.Equal(t, int64(1), claimed)

	require.NoError(t, repo.UpdateKnowledgeColumns(ctx, "doc", map[string]interface{}{
		"ParseStatus": types.ParseStatusPending,
	}))
	require.NoError(t, repo.UpdateKnowledgeColumn(ctx, "doc", "ParseStatus", types.ParseStatusPending))

	current, err := repo.GetKnowledgeByIDOnly(ctx, "doc")
	require.NoError(t, err)
	require.Equal(t, types.ParseStatusDeleting, current.ParseStatus,
		"the field-name spelling writes the same column, so it must hit the same guard")
}
