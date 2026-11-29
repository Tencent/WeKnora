package service

import (
	"context"
	"errors"
	"testing"

	fixture "github.com/Tencent/WeKnora/internal/testutil/documentaccess"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestPersonalPublishedChunkLookupErrors(t *testing.T) {
	for _, method := range []string{"tenant", "by-id"} {
		for _, scenario := range []string{"missing", "retired", "database-failure", "source-restricted"} {
			t.Run(method+"/"+scenario, func(t *testing.T) {
				f := fixture.New(t)
				chunks := &chunkService{
					personalRecovery: &PersonalRecovery{service: &FeishuPersonalService{db: f.DB}},
				}
				id := "missing-chunk"
				var expected error
				switch scenario {
				case "missing":
					expected = ErrChunkNotFound
				case "retired":
					id, expected = "public-doc-chunk", ErrChunkNotFound
					require.NoError(t, f.DB.Exec("UPDATE chunks SET deleted_at=CURRENT_TIMESTAMP WHERE id=?", id).Error)
				case "database-failure", "source-restricted":
					expected = errors.New("synthetic database failure")
					if scenario == "source-restricted" {
						expected = types.ErrLegacySourceRestricted
					}
					require.NoError(t, f.DB.Callback().Query().Before("gorm:query").Register(
						"chunk-error-fixture", func(db *gorm.DB) { _ = db.AddError(expected) },
					))
				}
				var row *types.Chunk
				var err error
				if method == "tenant" {
					row, err = chunks.GetChunkByID(context.Background(), id)
				} else {
					row, err = chunks.GetChunkByIDOnly(context.Background(), id)
				}
				require.Nil(t, row)
				require.ErrorIs(t, err, expected)
				if scenario == "database-failure" || scenario == "source-restricted" {
					require.NotErrorIs(t, err, ErrChunkNotFound)
				}
			})
		}
	}
}
