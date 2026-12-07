package repository

import (
	"context"
	"testing"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// invalidUTF8Reason builds the failure text from raw bytes so the test cannot be
// fooled by escape handling in an editor or a fixture: it must contain bytes
// that are not valid UTF-8.
func invalidUTF8Reason() string {
	return "delete failed: " + string([]byte{0xff, 0xfe}) + " boom"
}

// The settle write stores an arbitrary failure reason — a model API body, a
// docreader error. PostgreSQL rejects invalid UTF-8 outright, so an unsanitised
// value fails the update and strands the row in the transient deleting state,
// which is exactly what this write exists to prevent. SQLite stores the bytes
// as-is, so the check here is on the value that reached the database.
func TestUpdateActiveDeletingKnowledgeColumnsSanitizesErrorMessage(t *testing.T) {
	db, repo := chargeFixture(t, 7, 0, &types.Knowledge{
		ID: "k1", TenantID: 7, KnowledgeBaseID: "kb", ParseStatus: types.ParseStatusDeleting,
	})
	raw := invalidUTF8Reason()
	require.False(t, utf8.ValidString(raw), "the fixture must really carry invalid UTF-8")

	updated, err := repo.UpdateActiveDeletingKnowledgeColumns(context.Background(),
		7, "kb", "k1", map[string]interface{}{
			"parse_status":  types.ParseStatusFailed,
			"error_message": raw,
		})

	require.NoError(t, err)
	require.True(t, updated, "the row was still deleting, so the settle must land")
	var row types.Knowledge
	require.NoError(t, db.Where("id = ?", "k1").First(&row).Error)
	require.Equal(t, types.ParseStatusFailed, row.ParseStatus)
	require.True(t, utf8.ValidString(row.ErrorMessage),
		"invalid UTF-8 reaches PostgreSQL as an error and fails the settle: %q", row.ErrorMessage)
	require.Contains(t, row.ErrorMessage, "boom", "sanitising must not drop the readable part")
}

// A row that already moved on must not be touched: another delete may own it.
func TestUpdateActiveDeletingKnowledgeColumnsSkipsRowsThatMovedOn(t *testing.T) {
	db, repo := chargeFixture(t, 7, 0, &types.Knowledge{
		ID: "k2", TenantID: 7, KnowledgeBaseID: "kb", ParseStatus: types.ParseStatusFinalizing,
	})

	updated, err := repo.UpdateActiveDeletingKnowledgeColumns(context.Background(),
		7, "kb", "k2", map[string]interface{}{"parse_status": types.ParseStatusFailed})

	require.NoError(t, err)
	require.False(t, updated)
	var row types.Knowledge
	require.NoError(t, db.Where("id = ?", "k2").First(&row).Error)
	require.Equal(t, types.ParseStatusFinalizing, row.ParseStatus)
}
