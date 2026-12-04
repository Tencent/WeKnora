package service

import (
	"bytes"
	"context"
	"errors"
	"log"
	"testing"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	gormlog "gorm.io/gorm/logger"
)

func TestEvaluationDatasetImportPrivateSQL(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			for _, fail := range []bool{false, true} {
				t.Run(map[bool]string{false: "success", true: "error"}[fail], func(t *testing.T) {
					const canary = "SYNTHETIC_EVALUATION_SQL_QUESTION_CANARY"
					db := datasetLibraryTestDB(t, dialect)
					var output bytes.Buffer
					db = db.Session(&gorm.Session{Logger: logger.WithPrivateGORMPayload(
						gormlog.New(log.New(&output, "", 0), gormlog.Config{LogLevel: gormlog.Info}),
					)})
					private := false
					err := db.Callback().Create().Before("gorm:create").Register("fixture_privacy", func(tx *gorm.DB) {
						private = logger.PrivatePayload(tx.Statement.Context)
						if fail {
							_ = tx.AddError(errors.New(canary))
						}
					})
					require.NoError(t, err)
					bundle := datasetLibraryBundle()
					bundle.Questions[0].Question = canary
					svc := NewDatasetService(db).(*DatasetService)
					ctx := types.WithExecutionTenant(context.Background(), 1)
					_, err = svc.ImportDatasetVersion(ctx, "private", bundle)
					if fail {
						require.ErrorContains(t, err, canary)
					} else {
						require.NoError(t, err)
					}
					require.True(t, private, "non-HTTP callers need the same private SQL context")
					require.NotContains(t, output.String(), canary)
				})
			}
		})
	}
}
