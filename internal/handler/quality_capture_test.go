package handler_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	repo "github.com/Tencent/WeKnora/internal/application/repository/quality"
	"github.com/Tencent/WeKnora/internal/database"
	"github.com/Tencent/WeKnora/internal/retrieval/trace"
	"github.com/Tencent/WeKnora/internal/types"
)

// Check online writes separately from the engine timing experiment. A fixed
// arrival rate keeps this a reproducible light-load check, not a throughput SLA.
func TestQualityCaptureDelivery(t *testing.T) {
	if os.Getenv("WEKNORA_TRACE_BENCH") != "1" {
		t.Skip("opt-in delivery experiment")
	}
	require.NotEmpty(t, os.Getenv("WEKNORA_REPOSITORY_TEST_POSTGRES_DSN"))
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			var db *gorm.DB
			if backend == "postgres" {
				db = qualityPostgres(t)
			} else {
				path := filepath.Join(t.TempDir(), "观测.sqlite")
				require.NoError(t, database.RunMigrationsWithOptions("", database.MigrationOptions{SQLiteDBPath: path}))
				var err error
				db, err = database.OpenSQLite(path, &gorm.Config{})
				require.NoError(t, err)
				t.Cleanup(func() { require.NoError(t, database.CloseDB(db)) })
			}
			f := newQualityHTTP(t, db)
			const planned = 300
			turns := make([][2]string, planned)
			for i := range turns {
				f.turn(t)
				turns[i] = [2]string{f.session, f.message}
			}
			checkQuality(t, f.request(f.other, "PUT", "/sampling", "summary", 0, `{"mode":"summary"}`), 200)
			origin := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(41))
			origin = types.WithPrincipal(origin, types.Principal{Type: types.PrincipalWebUser, ID: f.owner})
			origin = types.WithPrincipalAuthSource(origin, types.AuthSourceWeb)
			func() {
				f.collector.Start()
				defer func() { require.NoError(t, f.collector.Close()) }()
				arrival := time.NewTicker(20 * time.Millisecond)
				defer arrival.Stop()
				for _, ids := range turns {
					<-arrival.C
					session := &types.Session{ID: ids[0], TenantID: 41, UserID: f.owner}
					ctx, c := f.collector.Begin(t.Context(), origin, session, ids[1], "差旅", false)
					require.NotNil(t, c)
					trace.Scope(ctx, "kb", []string{"kb"}, 1)
					trace.Mark(ctx, "final", "ok", 20, 5)
					c.Finish("completed")
				}
			}()
			var stored int64
			require.NoError(t, db.Model(&repo.Trace{}).Where("coverage=?", "summary").Count(&stored).Error)
			t.Logf("planned=%d stored=%d dropped=%d", planned, stored, f.collector.Dropped())
			require.EqualValues(t, planned, stored+int64(f.collector.Dropped()))
			require.Less(t, planned-stored, int64(planned/100))
		})
	}
}
