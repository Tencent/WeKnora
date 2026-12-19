package repository

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// knowledgesTestDDL mirrors the columns of `knowledges` that
// SetFinalizing / FinalizeSubtask / UpdateKnowledge actually read or write.
// We inline the DDL (instead of AutoMigrate) so the schema is explicit,
// and we include pending_subtasks_count from migration 000056 plus the
// processing/finalizing/completed columns the helpers care about.
const knowledgesTestDDL = `
CREATE TABLE IF NOT EXISTS knowledges (
    profile TEXT,
    id VARCHAR(36) PRIMARY KEY,
    tenant_id INTEGER NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL,
    type VARCHAR(50) NOT NULL DEFAULT '',
    title VARCHAR(255) NOT NULL DEFAULT '',
    description TEXT,
    source VARCHAR(2048) NOT NULL DEFAULT '',
    parse_status VARCHAR(50) NOT NULL DEFAULT 'unprocessed',
    enable_status VARCHAR(50) NOT NULL DEFAULT 'enabled',
    embedding_model_id VARCHAR(64),
    file_name VARCHAR(255),
    folder_path VARCHAR(1024) NOT NULL DEFAULT '',
    file_type VARCHAR(50),
    file_size BIGINT,
    file_path TEXT,
    file_hash VARCHAR(64),
    storage_size BIGINT NOT NULL DEFAULT 0,
    metadata TEXT,
    tag_id VARCHAR(36),
    summary_status VARCHAR(32) DEFAULT 'none',
    last_faq_import_result TEXT DEFAULT NULL,
    channel VARCHAR(50) NOT NULL DEFAULT 'web',
    pending_subtasks_count INT NOT NULL DEFAULT 0,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    processed_at DATETIME,
    error_message TEXT,
    deleted_at DATETIME
);
`

// setupKnowledgeTestDB returns an in-memory SQLite db with the knowledges
// table. SQLite has a single-writer constraint, so we cap MaxOpenConns at 1
// and set a busy timeout: concurrent goroutines line up on the same
// connection (just like production write workloads serialize at the row
// level). This is enough to exercise the atomic semantics of the helpers
// without flaking on "database table is locked".
func setupKnowledgeTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := "file:" + uuid.New().String() + "?mode=memory&cache=shared&_busy_timeout=5000"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.Exec(knowledgesTestDDL).Error)
	require.NoError(t, db.AutoMigrate(&types.KnowledgeProcessingSpan{}))
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

// insertProcessingKnowledge seeds a row in `processing` state ready for a
// SetFinalizing transition.
func insertProcessingKnowledge(t *testing.T, db *gorm.DB) string {
	t.Helper()
	id := uuid.New().String()
	require.NoError(t, db.Exec(`
		INSERT INTO knowledges (id, tenant_id, knowledge_base_id, type, title, source, parse_status, pending_subtasks_count)
		VALUES (?, 1, ?, 'document', 'finalize-test', 'manual', 'processing', 0)
	`, id, uuid.New().String()).Error)
	return id
}

// reloadKnowledgeRow returns the parse_status and pending_subtasks_count of
// a row directly via raw SQL — bypasses any GORM hook noise.
func reloadKnowledgeRow(t *testing.T, db *gorm.DB, id string) (status string, count int) {
	t.Helper()
	row := db.Raw(`SELECT parse_status, pending_subtasks_count FROM knowledges WHERE id = ?`, id).Row()
	require.NoError(t, row.Scan(&status, &count))
	return status, count
}

func reloadKnowledgeErrorMessage(t *testing.T, db *gorm.DB, id string) string {
	t.Helper()
	var msg string
	require.NoError(t, db.Raw(`SELECT COALESCE(error_message, '') FROM knowledges WHERE id = ?`, id).Scan(&msg).Error)
	return msg
}

func TestKnowledgeRepository_UpdateKnowledgeColumnsSanitizesErrorMessage(t *testing.T) {
	db := setupKnowledgeTestDB(t)
	repo := NewKnowledgeRepository(db)
	id := insertProcessingKnowledge(t, db)
	invalid := "parse failed " + string([]byte{0xef, 0xbc, 0x2e})

	require.NoError(t, repo.UpdateKnowledgeColumns(context.Background(), id, map[string]interface{}{
		"error_message": invalid,
	}))

	got := reloadKnowledgeErrorMessage(t, db, id)
	if !utf8.ValidString(got) {
		t.Fatalf("persisted error_message is invalid UTF-8: % x", []byte(got))
	}
	assert.Equal(t, "parse failed .", got)
}

func insertKnowledgeWithStatus(t *testing.T, db *gorm.DB, status string, deleted bool) string {
	t.Helper()
	id := uuid.New().String()
	deletedAt := interface{}(nil)
	if deleted {
		deletedAt = "2026-06-16 12:00:00"
	}
	require.NoError(t, db.Exec(`
		INSERT INTO knowledges (id, tenant_id, knowledge_base_id, type, title, source, parse_status, deleted_at)
		VALUES (?, 1, ?, 'document', 'delete-test', 'manual', ?, ?)
	`, id, uuid.New().String(), status, deletedAt).Error)
	return id
}

// TestFinalizeSubtask_Concurrent_ExactlyOnePromote spawns N goroutines that
// each call FinalizeSubtask after SetFinalizing(N), and asserts:
//   - the counter ends at zero,
//   - parse_status is "completed",
//   - exactly one caller observed promoted=true.
//
// This is the behavior the original "stuck pending_subtasks_count" bug
// violated: clobbered counters meant some callers saw a non-zero value
// after the true count had reached zero, and none of them promoted.
func TestFinalizeSubtask_Concurrent_ExactlyOnePromote(t *testing.T) {
	db := setupKnowledgeTestDB(t)
	repo := NewKnowledgeRepository(db).(*knowledgeRepository)
	ctx := context.Background()

	const n = 20
	id := insertProcessingKnowledge(t, db)

	transitioned, err := repo.SetFinalizing(ctx, id, n, 0)
	require.NoError(t, err)
	require.True(t, transitioned, "SetFinalizing should transition processing -> finalizing")

	var promoteWins atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, promoted, ferr := repo.FinalizeSubtask(ctx, id, 0)
			if ferr != nil {
				t.Errorf("FinalizeSubtask: %v", ferr)
				return
			}
			if promoted {
				promoteWins.Add(1)
			}
		}()
	}
	wg.Wait()

	assert.Equal(t, int32(1), promoteWins.Load(),
		"exactly one caller must observe promoted=true even under concurrent decrements")

	status, count := reloadKnowledgeRow(t, db, id)
	assert.Equal(t, types.ParseStatusCompleted, status)
	assert.Equal(t, 0, count)
}

// TestFinalizeSubtask_PartialDecrement_StaysFinalizing verifies the row
// remains in "finalizing" with the expected residual count when fewer
// callers decrement than were seeded — the promote guard must not fire
// early.
func TestFinalizeSubtask_PartialDecrement_StaysFinalizing(t *testing.T) {
	db := setupKnowledgeTestDB(t)
	repo := NewKnowledgeRepository(db).(*knowledgeRepository)
	ctx := context.Background()

	id := insertProcessingKnowledge(t, db)
	_, err := repo.SetFinalizing(ctx, id, 3, 0)
	require.NoError(t, err)

	for i := 0; i < 2; i++ {
		_, promoted, ferr := repo.FinalizeSubtask(ctx, id, 0)
		require.NoError(t, ferr)
		assert.False(t, promoted, "promote must not fire while count > 0")
	}

	status, count := reloadKnowledgeRow(t, db, id)
	assert.Equal(t, types.ParseStatusFinalizing, status)
	assert.Equal(t, 1, count)
}

// TestFinalizeSubtask_DecrementClampedAtZero verifies the safety-net
// clamp on the decrement: extra calls past the seeded count must not
// underflow pending_subtasks_count below zero. (Reconciliation's
// shortfall-release loop relies on this.)
func TestFinalizeSubtask_DecrementClampedAtZero(t *testing.T) {
	db := setupKnowledgeTestDB(t)
	repo := NewKnowledgeRepository(db).(*knowledgeRepository)
	ctx := context.Background()

	id := insertProcessingKnowledge(t, db)
	_, err := repo.SetFinalizing(ctx, id, 1, 0)
	require.NoError(t, err)

	// First decrement drains the only slot and promotes.
	_, promoted, err := repo.FinalizeSubtask(ctx, id, 0)
	require.NoError(t, err)
	assert.True(t, promoted)

	// Subsequent decrements must be no-ops, not underflow.
	for i := 0; i < 3; i++ {
		_, promoted, err := repo.FinalizeSubtask(ctx, id, 0)
		require.NoError(t, err)
		assert.False(t, promoted)
	}

	status, count := reloadKnowledgeRow(t, db, id)
	assert.Equal(t, types.ParseStatusCompleted, status)
	assert.Equal(t, 0, count, "pending_subtasks_count must be clamped at zero")
}

// A row no longer in finalizing (cancelled, failed by housekeeping) only has
// its counter decremented: reaching zero must not promote it to completed.
func TestFinalizeSubtask_NonFinalizingRowOnlyDecrements(t *testing.T) {
	for _, status := range []string{types.ParseStatusCancelled, types.ParseStatusFailed, types.ParseStatusProcessing} {
		t.Run(status, func(t *testing.T) {
			db := setupKnowledgeTestDB(t)
			repo := NewKnowledgeRepository(db).(*knowledgeRepository)
			id := insertKnowledgeWithStatus(t, db, status, false)
			require.NoError(t, db.Exec(`UPDATE knowledges SET pending_subtasks_count = 1 WHERE id = ?`, id).Error)

			count, promoted, err := repo.FinalizeSubtask(context.Background(), id, 0)

			require.NoError(t, err)
			assert.False(t, promoted)
			assert.Zero(t, count)
			got, n := reloadKnowledgeRow(t, db, id)
			assert.Equal(t, status, got)
			assert.Zero(t, n)
		})
	}
}

// Decrement and promote commit together: a promote that failed after its
// decrement had committed left the counter at zero with nobody left to
// promote the row. A failed promote must roll the decrement back so the
// retried release drains the same slot again.
func TestFinalizeSubtask_FailedPromoteRollsBackDecrement(t *testing.T) {
	db := setupKnowledgeTestDB(t)
	repo := NewKnowledgeRepository(db).(*knowledgeRepository)
	ctx := context.Background()
	id := insertProcessingKnowledge(t, db)
	_, err := repo.SetFinalizing(ctx, id, 1, 0)
	require.NoError(t, err)
	require.NoError(t, db.Exec(`
		CREATE TRIGGER refuse_promote BEFORE UPDATE OF parse_status ON knowledges
		WHEN NEW.parse_status = 'completed'
		BEGIN SELECT RAISE(ABORT, 'promote refused'); END
	`).Error)

	_, promoted, err := repo.FinalizeSubtask(ctx, id, 0)

	require.ErrorContains(t, err, "promote refused")
	assert.False(t, promoted)
	status, count := reloadKnowledgeRow(t, db, id)
	assert.Equal(t, types.ParseStatusFinalizing, status)
	assert.Equal(t, 1, count, "the decrement must roll back with the failed promote")

	require.NoError(t, db.Exec(`DROP TRIGGER refuse_promote`).Error)
	_, promoted, err = repo.FinalizeSubtask(ctx, id, 0)
	require.NoError(t, err)
	assert.True(t, promoted, "the retried release drains and promotes")
	status, count = reloadKnowledgeRow(t, db, id)
	assert.Equal(t, types.ParseStatusCompleted, status)
	assert.Zero(t, count)
}

// TestSetFinalizingAndFinalizeSubtask_ClearStaleErrorMessage is the
// regression test for stale error_message: a row that failed once keeps
// error_message set, and both entering finalizing (a new attempt) and
// promoting to completed (a successful finish) must clear it so the UI
// no longer shows an outdated failure.
func TestSetFinalizingAndFinalizeSubtask_ClearStaleErrorMessage(t *testing.T) {
	db := setupKnowledgeTestDB(t)
	repo := NewKnowledgeRepository(db).(*knowledgeRepository)
	ctx := context.Background()

	id := insertProcessingKnowledge(t, db)
	require.NoError(t, db.Exec(
		`UPDATE knowledges SET error_message = ? WHERE id = ?`,
		"Task interrupted due to application restart",
		id,
	).Error)

	transitioned, err := repo.SetFinalizing(ctx, id, 1, 0)
	require.NoError(t, err)
	require.True(t, transitioned)
	assert.Empty(t, reloadKnowledgeErrorMessage(t, db, id),
		"SetFinalizing must clear error_message from the previous attempt")

	require.NoError(t, db.Exec(
		`UPDATE knowledges SET error_message = ? WHERE id = ?`,
		"stale finalizing failure",
		id,
	).Error)
	_, promoted, err := repo.FinalizeSubtask(ctx, id, 0)
	require.NoError(t, err)
	require.True(t, promoted)
	assert.Empty(t, reloadKnowledgeErrorMessage(t, db, id),
		"promotion to completed must clear error_message")
}

// TestUpdateKnowledge_DoesNotClobberPendingCounter is the regression test
// for the original bug: a full-row Save with a stale in-memory counter
// must not write that stale value back, otherwise it overwrites atomic
// decrements made by other goroutines.
//
// Sequence:
//  1. SetFinalizing(N=5) -> counter=5
//  2. Caller A loads the row (sees counter=5)
//  3. FinalizeSubtask runs concurrently and decrements to counter=4
//  4. Caller A modifies an unrelated field (Title) and calls UpdateKnowledge
//  5. Counter must still be 4 (not 5).
func TestUpdateKnowledge_DoesNotClobberPendingCounter(t *testing.T) {
	db := setupKnowledgeTestDB(t)
	repo := NewKnowledgeRepository(db).(*knowledgeRepository)
	ctx := context.Background()

	id := insertProcessingKnowledge(t, db)
	_, err := repo.SetFinalizing(ctx, id, 5, 0)
	require.NoError(t, err)

	// Step 2: caller A snapshots the row with counter=5 in memory.
	loaded, err := repo.GetKnowledgeByID(ctx, 1, id)
	require.NoError(t, err)
	require.Equal(t, 5, loaded.PendingSubtasksCount)

	// Step 3: an enrichment subtask decrements concurrently.
	_, _, err = repo.FinalizeSubtask(ctx, id, 0)
	require.NoError(t, err)

	// Step 4: caller A persists an unrelated change. The in-memory copy
	// of PendingSubtasksCount is the STALE 5 — Save must NOT write it.
	loaded.Title = "renamed-after-stale-load"
	require.NoError(t, repo.UpdateKnowledge(ctx, loaded))

	// Step 5: the live counter is still 4, not clobbered back to 5.
	status, count := reloadKnowledgeRow(t, db, id)
	assert.Equal(t, types.ParseStatusFinalizing, status)
	assert.Equal(t, 4, count,
		"UpdateKnowledge must omit pending_subtasks_count so a stale in-memory value cannot clobber atomic decrements")

	// And the unrelated field WAS persisted.
	reloaded, err := repo.GetKnowledgeByID(ctx, 1, id)
	require.NoError(t, err)
	assert.Equal(t, "renamed-after-stale-load", reloaded.Title)
}

// TestUpdateKnowledge_PendingCounterOmittedOnReset verifies the inverse
// case the reparse paths rely on: even setting PendingSubtasksCount=0
// in memory and calling UpdateKnowledge does NOT persist that value.
// Reparse must use UpdateKnowledgeColumn explicitly.
func TestUpdateKnowledge_PendingCounterOmittedOnReset(t *testing.T) {
	db := setupKnowledgeTestDB(t)
	repo := NewKnowledgeRepository(db).(*knowledgeRepository)
	ctx := context.Background()

	id := insertProcessingKnowledge(t, db)
	_, err := repo.SetFinalizing(ctx, id, 7, 0)
	require.NoError(t, err)

	loaded, err := repo.GetKnowledgeByID(ctx, 1, id)
	require.NoError(t, err)

	// Caller tries to reset the counter via Save — this must be a no-op
	// for that column. The dedicated UpdateKnowledgeColumn is the only
	// path that actually writes pending_subtasks_count.
	loaded.PendingSubtasksCount = 0
	require.NoError(t, repo.UpdateKnowledge(ctx, loaded))

	_, count := reloadKnowledgeRow(t, db, id)
	assert.Equal(t, 7, count, "UpdateKnowledge with PendingSubtasksCount=0 must NOT persist the reset")

	// The explicit column write IS the supported path.
	require.NoError(t, repo.UpdateKnowledgeColumn(ctx, id, "pending_subtasks_count", 0))
	_, count = reloadKnowledgeRow(t, db, id)
	assert.Equal(t, 0, count)
}

func TestUpdateActiveDeletingKnowledgeColumns_GuardsStateAndSoftDelete(t *testing.T) {
	db := setupKnowledgeTestDB(t)
	repo := NewKnowledgeRepository(db).(*knowledgeRepository)
	ctx := context.Background()

	activeDeletingID := insertKnowledgeWithStatus(t, db, types.ParseStatusDeleting, false)
	activeCompletedID := insertKnowledgeWithStatus(t, db, types.ParseStatusCompleted, false)
	deletedDeletingID := insertKnowledgeWithStatus(t, db, types.ParseStatusDeleting, true)

	require.NoError(
		t,
		db.Exec(
			"UPDATE knowledges SET knowledge_base_id = ? WHERE id IN ?",
			"delete-kb",
			[]string{activeDeletingID, activeCompletedID, deletedDeletingID},
		).Error,
	)
	for _, scope := range []struct {
		tenant uint64
		kb     string
	}{{2, "delete-kb"}, {1, "other-kb"}, {0, "delete-kb"}, {1, ""}} {
		updated, err := repo.UpdateActiveDeletingKnowledgeColumns(
			ctx,
			scope.tenant,
			scope.kb,
			activeDeletingID,
			map[string]interface{}{"parse_status": types.ParseStatusFailed},
		)
		require.NoError(t, err)
		require.False(t, updated)
	}

	updated, err := repo.UpdateActiveDeletingKnowledgeColumns(
		ctx,
		1,
		"delete-kb",
		activeDeletingID,
		map[string]interface{}{
			"parse_status":  types.ParseStatusFailed,
			"error_message": "delete task exhausted retries",
		},
	)
	require.NoError(t, err)
	assert.True(t, updated)

	updated, err = repo.UpdateActiveDeletingKnowledgeColumns(
		ctx,
		1,
		"delete-kb",
		activeCompletedID,
		map[string]interface{}{
			"parse_status": types.ParseStatusFailed,
		},
	)
	require.NoError(t, err)
	assert.False(t, updated)

	updated, err = repo.UpdateActiveDeletingKnowledgeColumns(
		ctx,
		1,
		"delete-kb",
		deletedDeletingID,
		map[string]interface{}{
			"parse_status": types.ParseStatusFailed,
		},
	)
	require.NoError(t, err)
	assert.False(t, updated)

	status, _ := reloadKnowledgeRow(t, db, activeDeletingID)
	assert.Equal(t, types.ParseStatusFailed, status)
	status, _ = reloadKnowledgeRow(t, db, activeCompletedID)
	assert.Equal(t, types.ParseStatusCompleted, status)
	status, _ = reloadKnowledgeRow(t, db, deletedDeletingID)
	assert.Equal(t, types.ParseStatusDeleting, status)
}

func TestCompleteProcessingWithoutSubtasks(t *testing.T) {
	for _, tc := range []struct {
		status  string
		deleted bool
		want    bool
	}{
		{types.ParseStatusProcessing, false, true},
		{types.ParseStatusCancelled, false, false},
		{types.ParseStatusDeleting, false, false},
		{types.ParseStatusCompleted, false, false},
		{types.ParseStatusFinalizing, false, false},
		{types.ParseStatusProcessing, true, false},
	} {
		t.Run(tc.status+"/deleted="+fmt.Sprint(tc.deleted), func(t *testing.T) {
			db := setupKnowledgeTestDB(t)
			repo := NewKnowledgeRepository(db)
			id := insertKnowledgeWithStatus(t, db, tc.status, tc.deleted)
			require.NoError(t, db.Exec(
				`UPDATE knowledges SET summary_status = 'pending', error_message = 'old error' WHERE id = ?`, id,
			).Error)
			completed, err := repo.CompleteProcessingWithoutSubtasks(context.Background(), id, 0)
			require.NoError(t, err)
			require.Equal(t, tc.want, completed)
			status, count := reloadKnowledgeRow(t, db, id)
			var summary string
			require.NoError(t, db.Raw(`SELECT summary_status FROM knowledges WHERE id = ?`, id).Scan(&summary).Error)
			if tc.want {
				require.Equal(t, types.ParseStatusCompleted, status)
				require.Zero(t, count)
				require.Equal(t, types.SummaryStatusNone, summary)
				require.Empty(t, reloadKnowledgeErrorMessage(t, db, id))
				completed, err = repo.CompleteProcessingWithoutSubtasks(context.Background(), id, 0)
				require.NoError(t, err)
				require.False(t, completed, "duplicate delivery must not complete twice")
			} else {
				require.Equal(t, tc.status, status)
				require.Equal(t, types.SummaryStatusPending, summary)
				require.Equal(t, "old error", reloadKnowledgeErrorMessage(t, db, id))
			}
		})
	}
}

func TestRetryFailedKnowledgeSummariesSelectsAndClaimsOnlyFailedParsedDocuments(t *testing.T) {
	db := setupKnowledgeTestDB(t)
	repo := NewKnowledgeRepository(db)
	ctx := context.Background()
	for _, row := range [][]any{
		{"eligible", 1, "kb", "completed", "failed"},
		{"succeeded", 1, "kb", "completed", "completed"},
		{"pending", 1, "kb", "completed", "pending"},
		{"no-summary", 1, "kb", "completed", "none"},
		{"reparsing", 1, "kb", "pending", "failed"},
		{"other-kb", 1, "elsewhere", "completed", "failed"},
		{"other-workspace", 2, "kb", "completed", "failed"},
	} {
		require.NoError(t, db.Exec(`INSERT INTO knowledges
			(id, tenant_id, knowledge_base_id, parse_status, summary_status)
			VALUES (?, ?, ?, ?, ?)`, row...).Error)
	}
	rows, err := repo.ListFailedKnowledgeSummaries(ctx, 1, "kb")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, "eligible", rows[0].ID)

	claimed, err := repo.TransitionKnowledgeSummaryStatus(
		ctx, rows[0], types.SummaryStatusFailed, types.SummaryStatusPending,
	)
	require.NoError(t, err)
	require.True(t, claimed)
	claimed, err = repo.TransitionKnowledgeSummaryStatus(
		ctx, rows[0], types.SummaryStatusFailed, types.SummaryStatusPending,
	)
	require.NoError(t, err)
	require.False(t, claimed)
	rows, err = repo.ListFailedKnowledgeSummaries(ctx, 1, "kb")
	require.NoError(t, err)
	require.Empty(t, rows)
}
