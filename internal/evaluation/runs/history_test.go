package runs

import (
	"context"
	"fmt"
	"sort"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestEvaluationHistoryKeysetPagination(t *testing.T) {
	for _, pg := range []bool{false, true} {
		name := "sqlite"
		if pg {
			name = "postgres"
		}
		t.Run(name, func(t *testing.T) {
			s, db := fixture(t, pg)
			ctx := context.Background()
			stamp := time.Date(2026, 1, 2, 3, 4, 5, 123456000, time.UTC)
			var expected []string
			for i := range 8 {
				row, err := s.Create(ctx, 1, fmt.Sprintf("history-%d", i), map[string]string{"dataset": "fixed"}, 1, 2)
				require.NoError(t, err)
				require.NoError(
					t,
					db.Model(&Run{}).Where("tenant_id=? AND id=?", 1, row.ID).UpdateColumn("created_at", stamp).Error,
				)
				expected = append(expected, row.ID)
			}
			sort.Sort(sort.Reverse(sort.StringSlice(expected)))
			foreign, err := s.Create(ctx, 2, "foreign-history", map[string]string{}, 1, 2)
			require.NoError(t, err)
			foreignID := "00000000-0000-0000-0000-000000000001"
			require.NoError(t, db.Model(&Run{}).Where("tenant_id=? AND id=?", 2, foreign.ID).
				Updates(map[string]any{"id": foreignID, "created_at": stamp}).Error)
			foreign.ID = foreignID
			rows, next, err := s.ListPage(ctx, 1, 3, "")
			require.NoError(t, err)
			require.Len(t, rows, 3)
			require.Equal(t, expected[2], next)
			var got []string
			for _, row := range rows {
				got = append(got, row.ID)
			}
			// A newly inserted run belongs before this immutable cursor, not on
			// an older page. Equal timestamps still use the unique ID tie-breaker.
			newer, err := s.Create(ctx, 1, "newer-history", map[string]string{}, 1, 2)
			require.NoError(t, err)
			require.NoError(t, db.Model(&Run{}).Where("tenant_id=? AND id=?", 1, newer.ID).
				UpdateColumn("created_at", stamp.Add(time.Hour)).Error)
			for page := 0; next != ""; page++ {
				require.Less(t, page, 4)
				rows, next, err = s.ListPage(ctx, 1, 3, next)
				require.NoError(t, err)
				require.LessOrEqual(t, len(rows), 3)
				for _, row := range rows {
					require.Equal(t, uint64(1), row.TenantID)
					got = append(got, row.ID)
				}
			}
			require.Equal(t, expected, got)
			for _, id := range []string{foreign.ID, uuid.NewString()} {
				_, _, err = s.ListPage(ctx, 1, 3, id)
				require.ErrorIs(t, err, gorm.ErrRecordNotFound)
			}
			legacy, err := s.List(ctx, 1, 3)
			require.NoError(t, err)
			require.Len(t, legacy, 3)
			// Reading history never admits invocations or spends model budget.
			var count int64
			require.NoError(t, db.Model(&Item{}).Count(&count).Error)
			require.Zero(t, count)
		})
	}
}
