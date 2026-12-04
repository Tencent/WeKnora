package repository

import (
	"context"
	"reflect"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// The baseline has a two-argument method. This test-only adapter calls the
// actual available ABI, so identical behavioral assertions run on both trees.
// It does not simulate a finalizer, database result, or attempt comparison.
func callFinalizerContract(t *testing.T, repo any, id string, attempt int) (int, bool, error) {
	t.Helper()
	method := reflect.ValueOf(repo).MethodByName("FinalizeSubtask")
	require.True(t, method.IsValid())
	args := []reflect.Value{reflect.ValueOf(context.Background()), reflect.ValueOf(id)}
	switch method.Type().NumIn() {
	case 2: // Actual pre-fence baseline.
	case 3:
		args = append(args, reflect.ValueOf(attempt))
	default:
		t.Fatal("unexpected finalizer ABI")
	}
	result := method.Call(args)
	require.Len(t, result, 3)
	var err error
	if !result[2].IsNil() {
		err = result[2].Interface().(error)
	}
	return int(result[0].Int()), result[1].Bool(), err
}

func TestFinalizeSubtaskAttemptContract(t *testing.T) {
	for _, tc := range []struct {
		name          string
		attempt       int
		latest        int
		missingSpans  bool
		wantRemaining int
		wantError     bool
	}{
		{"stale", 1, 2, false, 2, false},
		{"current", 2, 2, false, 1, false},
		{"legacy", 0, 2, false, 1, false},
		{"tracking_unavailable", 1, 0, false, 1, false},
		{"lookup_failure", 1, 0, true, 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupKnowledgeTestDB(t)
			if !tc.missingSpans {
				require.NoError(t, db.AutoMigrate(&types.KnowledgeProcessingSpan{}))
			}
			id := insertProcessingKnowledge(t, db)
			repo := NewKnowledgeRepository(db)
			seeded, err := repo.SetFinalizing(context.Background(), id, 2)
			require.NoError(t, err)
			require.True(t, seeded)
			if tc.latest > 0 {
				require.NoError(t, db.Create(&types.KnowledgeProcessingSpan{
					KnowledgeID: id, Attempt: tc.latest, SpanID: uuid.NewString(), Name: "knowledge_processing",
					Kind: types.SpanKindRoot, Status: types.SpanStatusRunning,
				}).Error)
			}
			_, promoted, err := callFinalizerContract(t, repo, id, tc.attempt)
			if tc.wantError {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			require.False(t, promoted)
			var row types.Knowledge
			require.NoError(t, db.Where("id = ?", id).First(&row).Error)
			require.Equal(t, tc.wantRemaining, row.PendingSubtasksCount)
			require.Equal(t, types.ParseStatusFinalizing, row.ParseStatus)
		})
	}
}
