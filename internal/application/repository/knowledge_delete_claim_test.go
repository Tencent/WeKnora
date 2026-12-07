package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// insertDeleteClaimKnowledge seeds a row for the delete-claim CAS tests.
func insertDeleteClaimKnowledge(t *testing.T, db *gorm.DB, parseStatus string) (id, kbID string) {
	t.Helper()
	return insertDeleteClaimKnowledgeRow(t, db, 7, parseStatus)
}

// insertDeleteClaimKnowledgeRow seeds a row owned by the given tenant.
func insertDeleteClaimKnowledgeRow(
	t *testing.T, db *gorm.DB, tenantID uint64, parseStatus string,
) (id, kbID string) {
	t.Helper()
	id, kbID = uuid.New().String(), uuid.New().String()
	require.NoError(t, db.Exec(`
		INSERT INTO knowledges (id, tenant_id, knowledge_base_id, type, title, source, parse_status)
		VALUES (?, ?, ?, 'document', 'delete-claim-test', 'manual', ?)
	`, id, tenantID, kbID, parseStatus).Error)
	return id, kbID
}

// reloadDeleteClaimRow reads back the columns MarkKnowledgeDeleting writes.
func reloadDeleteClaimRow(
	t *testing.T, db *gorm.DB, id string,
) (parseStatus, knowledgeBaseID, errorMessage string) {
	t.Helper()
	row := db.Raw(
		`SELECT parse_status, knowledge_base_id, COALESCE(error_message, '') FROM knowledges WHERE id = ?`, id,
	).Row()
	require.NoError(t, row.Scan(&parseStatus, &knowledgeBaseID, &errorMessage))
	return parseStatus, knowledgeBaseID, errorMessage
}

// TestMarkKnowledgeDeletingIgnoresConcurrentUpdatedAt is AC1b: every finishing
// enrichment subtask rewrites updated_at, so the claim must not compare it —
// otherwise a delete issued during the fan-out window could never be claimed.
func TestMarkKnowledgeDeletingIgnoresConcurrentUpdatedAt(t *testing.T) {
	db := setupKnowledgeTestDB(t)
	repo := NewKnowledgeRepository(db)
	id, _ := insertDeleteClaimKnowledge(t, db, types.ParseStatusFinalizing)

	before, err := repo.GetKnowledgeByID(context.Background(), 7, id)
	require.NoError(t, err)

	// Emulate a subtask finishing between the read and the claim.
	bumped := before.UpdatedAt.Add(time.Hour)
	require.NoError(t, db.Exec(`UPDATE knowledges SET updated_at = ? WHERE id = ?`, bumped, id).Error)

	claimed, err := repo.MarkKnowledgeDeleting(context.Background(), before, "deleting")
	require.NoError(t, err)
	require.True(t, claimed, "stale updated_at must not block the claim")

	status, _, msg := reloadDeleteClaimRow(t, db, id)
	require.Equal(t, types.ParseStatusDeleting, status)
	require.Equal(t, "deleting", msg)
}

// TestDeleteReclaimsStrandedDeletingRow is AC5: a row left in 'deleting' by a
// delete that failed midway must stay claimable, otherwise the user's retry
// looks successful while nothing happens until housekeeping rewrites the row.
func TestDeleteReclaimsStrandedDeletingRow(t *testing.T) {
	db := setupKnowledgeTestDB(t)
	repo := NewKnowledgeRepository(db)
	id, _ := insertDeleteClaimKnowledge(t, db, types.ParseStatusDeleting)

	before, err := repo.GetKnowledgeByID(context.Background(), 7, id)
	require.NoError(t, err)
	require.Equal(t, types.ParseStatusDeleting, before.ParseStatus)

	claimed, err := repo.MarkKnowledgeDeleting(context.Background(), before, "deleting again")
	require.NoError(t, err)
	require.True(t, claimed, "a stranded 'deleting' row must be claimable again")

	status, _, msg := reloadDeleteClaimRow(t, db, id)
	require.Equal(t, types.ParseStatusDeleting, status)
	require.Equal(t, "deleting again", msg)
}

// TestMarkKnowledgeDeletingRejectsMovedRow pins the guard that keeps a delete
// from claiming a document that now belongs to another knowledge base.
func TestMarkKnowledgeDeletingRejectsMovedRow(t *testing.T) {
	db := setupKnowledgeTestDB(t)
	repo := NewKnowledgeRepository(db)
	id, _ := insertDeleteClaimKnowledge(t, db, types.ParseStatusProcessing)

	before, err := repo.GetKnowledgeByID(context.Background(), 7, id)
	require.NoError(t, err)

	require.NoError(t, db.Exec(`UPDATE knowledges SET knowledge_base_id = ? WHERE id = ?`, "moved-kb", id).Error)

	claimed, err := repo.MarkKnowledgeDeleting(context.Background(), before, "deleting")
	require.NoError(t, err)
	require.False(t, claimed, "a moved row must not be claimed")

	status, kbID, msg := reloadDeleteClaimRow(t, db, id)
	require.Equal(t, types.ParseStatusProcessing, status)
	require.Equal(t, "moved-kb", kbID)
	require.Empty(t, msg)
}

// TestMarkKnowledgeDeletingRejectsChangedStatus pins the parse_status half of
// the claim predicate: a row a parse or cancel moved on since the snapshot was
// read must not be hijacked into 'deleting'.
func TestMarkKnowledgeDeletingRejectsChangedStatus(t *testing.T) {
	db := setupKnowledgeTestDB(t)
	repo := NewKnowledgeRepository(db)
	id, _ := insertDeleteClaimKnowledge(t, db, types.ParseStatusProcessing)

	before, err := repo.GetKnowledgeByID(context.Background(), 7, id)
	require.NoError(t, err)
	require.Equal(t, types.ParseStatusProcessing, before.ParseStatus)

	require.NoError(t, db.Exec(
		`UPDATE knowledges SET parse_status = ? WHERE id = ?`, types.ParseStatusCompleted, id).Error)

	claimed, err := repo.MarkKnowledgeDeleting(context.Background(), before, "deleting")
	require.NoError(t, err)
	require.False(t, claimed, "a row whose status moved on must not be claimed")

	status, _, msg := reloadDeleteClaimRow(t, db, id)
	require.Equal(t, types.ParseStatusCompleted, status)
	require.Empty(t, msg)
}

// TestMarkKnowledgeDeletingRejectsOtherTenant pins the tenant half of the claim
// predicate: the claim must never cross a tenant boundary, even with a valid ID.
func TestMarkKnowledgeDeletingRejectsOtherTenant(t *testing.T) {
	db := setupKnowledgeTestDB(t)
	repo := NewKnowledgeRepository(db)
	id, _ := insertDeleteClaimKnowledge(t, db, types.ParseStatusProcessing)

	before, err := repo.GetKnowledgeByID(context.Background(), 7, id)
	require.NoError(t, err)

	require.NoError(t, db.Exec(`UPDATE knowledges SET tenant_id = 9 WHERE id = ?`, id).Error)

	claimed, err := repo.MarkKnowledgeDeleting(context.Background(), before, "deleting")
	require.NoError(t, err)
	require.False(t, claimed, "a row owned by another tenant must not be claimed")

	status, _, msg := reloadDeleteClaimRow(t, db, id)
	require.Equal(t, types.ParseStatusProcessing, status)
	require.Empty(t, msg)
}

// TestDeleteKnowledgeListReportingReturnsOnlyOwnedRows pins the arbitration the
// delete executor depends on: a row a concurrent delete already removed is not
// reported as ours, and a second call over the same IDs owns nothing at all.
func TestDeleteKnowledgeListReportingReturnsOnlyOwnedRows(t *testing.T) {
	db := setupKnowledgeTestDB(t)
	repo := NewKnowledgeRepository(db)
	keptID, _ := insertDeleteClaimKnowledge(t, db, types.ParseStatusCompleted)
	goneID, _ := insertDeleteClaimKnowledge(t, db, types.ParseStatusCompleted)
	require.NoError(t, db.Where("id = ?", goneID).Delete(&types.Knowledge{}).Error)

	owned, err := repo.DeleteKnowledgeListReporting(context.Background(), 7, []string{keptID, goneID})
	require.NoError(t, err)
	require.Equal(t, []string{keptID}, owned)

	owned, err = repo.DeleteKnowledgeListReporting(context.Background(), 7, []string{keptID, goneID})
	require.NoError(t, err)
	require.Empty(t, owned, "a second delete owns none of the already removed rows")
}
