package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// insertKnowledgeInKB seeds a knowledge row in the given KB with the given
// parse_status so we can assert the list filter's visibility rules.
func insertKnowledgeInKB(t *testing.T, db *gorm.DB, tenantID uint64, kbID, status string) string {
	t.Helper()
	id := uuid.New().String()
	require.NoError(t, db.Exec(`
		INSERT INTO knowledges (id, tenant_id, knowledge_base_id, type, title, source, parse_status)
		VALUES (?, ?, ?, 'file', 'list-filter-test', 'manual', ?)
	`, id, tenantID, kbID, status).Error)
	return id
}

// TestListPaged_ExcludesDeletingByDefault documents the fix for issue #2192:
// a knowledge row that is mid-deletion (parse_status = 'deleting') must not
// appear in the default document list, otherwise a successful async delete
// keeps showing the entry until the row is physically gone. Rows in other
// states (including the terminal 'failed' a stuck delete resolves to) stay
// visible, and an explicit parse_status=deleting filter can still surface them.
func TestListPaged_ExcludesDeletingByDefault(t *testing.T) {
	db := setupKnowledgeTestDB(t)
	repo := NewKnowledgeRepository(db).(*knowledgeRepository)
	ctx := context.Background()

	const tenantID = uint64(1)
	kbID := uuid.New().String()

	completedID := insertKnowledgeInKB(t, db, tenantID, kbID, "completed")
	failedID := insertKnowledgeInKB(t, db, tenantID, kbID, "failed")
	deletingID := insertKnowledgeInKB(t, db, tenantID, kbID, types.ParseStatusDeleting)

	page := &types.Pagination{Page: 1, PageSize: 100}

	// Default listing (no explicit parse_status): deleting rows are hidden.
	rows, total, err := repo.ListPagedKnowledgeByKnowledgeBaseID(
		ctx, tenantID, kbID, page, types.KnowledgeListFilter{},
	)
	require.NoError(t, err)
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	assert.ElementsMatch(t, []string{completedID, failedID}, ids,
		"default list must include completed + failed but exclude deleting")
	assert.Equal(t, int64(2), total, "count must match the filtered rows")

	// Explicit parse_status=deleting still surfaces the in-flight row so
	// operators / tooling can inspect stuck deletes.
	rows, total, err = repo.ListPagedKnowledgeByKnowledgeBaseID(
		ctx, tenantID, kbID, page,
		types.KnowledgeListFilter{ParseStatus: types.ParseStatusDeleting},
	)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, deletingID, rows[0].ID)
	assert.Equal(t, int64(1), total)
}

func TestListPaged_KeywordCanIncludeDescription(t *testing.T) {
	db := setupKnowledgeTestDB(t)
	repo := NewKnowledgeRepository(db)
	ctx := context.Background()
	const tenantID = uint64(1)
	kbID := uuid.NewString()
	literal := insertKnowledgeInKB(t, db, tenantID, kbID, types.ParseStatusCompleted)
	filler := insertKnowledgeInKB(t, db, tenantID, kbID, types.ParseStatusCompleted)
	require.NoError(t, db.Exec("UPDATE knowledges SET description = ? WHERE id = ?", "报告 MIKO_100% 已发布", literal).Error)
	require.NoError(t, db.Exec("UPDATE knowledges SET description = ? WHERE id = ?", "报告 mikoX1009 已发布", filler).Error)

	page := &types.Pagination{Page: 1, PageSize: 1}
	filter := types.KnowledgeListFilter{Keyword: "miko_100%", ParseStatus: types.ParseStatusCompleted}
	rows, total, err := repo.ListPagedKnowledgeByKnowledgeBaseID(ctx, tenantID, kbID, page, filter)
	require.NoError(t, err)
	require.Empty(t, rows)
	require.Zero(t, total)

	filter.KeywordInDescription = true
	rows, total, err = repo.ListPagedKnowledgeByKnowledgeBaseID(ctx, tenantID, kbID, page, filter)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, literal, rows[0].ID)
	require.EqualValues(t, 1, total)
}

// The deletion UI must use the exact-ID batch endpoint: a row missing from
// the default list may only be hidden while cleanup is still in progress.
func TestGetKnowledgeBatch_TracksDeletionUntilSoftDelete(t *testing.T) {
	db := setupKnowledgeTestDB(t)
	repo := NewKnowledgeRepository(db).(*knowledgeRepository)
	ctx := context.Background()
	kbID := uuid.New().String()
	id := insertKnowledgeInKB(t, db, 1, kbID, types.ParseStatusDeleting)
	otherTenantID := insertKnowledgeInKB(t, db, 2, kbID, types.ParseStatusDeleting)

	rows, err := repo.GetKnowledgeBatch(ctx, 1, []string{id, otherTenantID})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, id, rows[0].ID)
	assert.Equal(t, types.ParseStatusDeleting, rows[0].ParseStatus)

	updated, err := repo.UpdateActiveDeletingKnowledgeColumns(ctx, 1, kbID, id, map[string]interface{}{
		"parse_status": types.ParseStatusFailed,
	})
	require.NoError(t, err)
	require.True(t, updated)
	rows, err = repo.GetKnowledgeBatch(ctx, 1, []string{id})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, types.ParseStatusFailed, rows[0].ParseStatus)

	require.NoError(t, repo.DeleteKnowledgeList(ctx, 1, []string{id}))
	rows, err = repo.GetKnowledgeBatch(ctx, 1, []string{id})
	require.NoError(t, err)
	assert.Empty(t, rows)
}

func TestListPaged_AppliesFileTypesAndCreationRangeBeforePagination(t *testing.T) {
	db := setupKnowledgeTestDB(t)
	repo := NewKnowledgeRepository(db).(*knowledgeRepository)
	ctx := context.Background()
	zone := time.FixedZone("UTC+8", 8*3600)
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, zone)
	end := start.AddDate(0, 0, 1)
	for _, row := range []struct {
		id, kind, fileType, filename, title string
		created                             time.Time
		tenant                              int
	}{
		{"match-first", "file", "DOCX", "z-last.docx", "A renamed document", start, 1},
		{"match-old", "file", "", "A file.DoC", "Z restored document", start.Add(time.Hour).UTC(), 1},
		{"too-early", "file", "docx", "early.docx", "Earlier", start.Add(-time.Second), 1},
		{"too-late", "file", "docx", "late.docx", "Later", end, 1},
		{"type-wins", "file", "txt", "wrong.docx", "Other type", start, 1},
		{"not-a-file", "manual", "", "note.docx", "Note", start, 1},
		{"other-tenant", "file", "docx", "other.docx", "Private", start, 2},
	} {
		require.NoError(t, db.Exec(`INSERT INTO knowledges
			(id, tenant_id, knowledge_base_id, type, title, file_type, file_name, parse_status, created_at, updated_at)
			VALUES (?, ?, 'word-filter', ?, ?, ?, ?, 'completed', ?, ?)`, row.id, row.tenant,
			row.kind, row.title, row.fileType, row.filename, row.created, end.Add(time.Hour)).Error)
	}
	filter := types.KnowledgeListFilter{
		FileTypes: []string{"doc", "docx"}, CreatedFrom: start.UTC(), CreatedBefore: end.UTC(),
		SortBy: types.KnowledgeListSortByTitle, SortOrder: types.KnowledgeListSortAscending,
	}
	for i, id := range []string{"match-first", "match-old"} {
		rows, total, err := repo.ListPagedKnowledgeByKnowledgeBaseID(ctx, 1, "word-filter",
			&types.Pagination{Page: i + 1, PageSize: 1}, filter)
		require.NoError(t, err)
		require.Equal(t, int64(2), total)
		require.Equal(t, []string{id}, knowledgeIDs(rows))
	}
}
