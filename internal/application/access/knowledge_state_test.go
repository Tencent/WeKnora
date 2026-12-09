package access

import (
	"net/http"
	"testing"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestRejectDeletingKnowledge(t *testing.T) {
	t.Run("missing row stays a not-found", func(t *testing.T) {
		err := RejectDeletingKnowledge(nil)

		appErr, ok := apperrors.IsAppError(err)
		require.True(t, ok)
		require.Equal(t, http.StatusNotFound, appErr.HTTPCode)
	})

	t.Run("a claimed delete is a conflict", func(t *testing.T) {
		err := RejectDeletingKnowledge(&types.Knowledge{ParseStatus: types.ParseStatusDeleting})

		appErr, ok := apperrors.IsAppError(err)
		require.True(t, ok)
		require.Equal(t, http.StatusConflict, appErr.HTTPCode)
		require.Contains(t, appErr.Message, "being deleted")
	})

	// Cancelled is deliberately included: a cancelled row is restartable
	// (ReparseKnowledge writes it back to pending), so it must not be refused.
	for _, status := range []string{
		types.ParseStatusPending,
		types.ParseStatusProcessing,
		types.ParseStatusFinalizing,
		types.ParseStatusCompleted,
		types.ParseStatusFailed,
		types.ParseStatusCancelled,
	} {
		t.Run("status "+status+" passes", func(t *testing.T) {
			require.NoError(t, RejectDeletingKnowledge(&types.Knowledge{ParseStatus: status}))
		})
	}
}
