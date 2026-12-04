package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
	"sync"
	"testing"

	evaldata "github.com/Tencent/WeKnora/internal/evaluation/dataset"
	"github.com/Tencent/WeKnora/internal/testutil/syncdb"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func datasetLibraryTestDB(t *testing.T, dialect string) *gorm.DB {
	t.Helper()
	if dialect == "postgres" && os.Getenv("SYNC_EXECUTION_POSTGRES_DSN") != "" {
		config, err := pgx.ParseConfig(os.Getenv("SYNC_EXECUTION_POSTGRES_DSN"))
		require.NoError(t, err)
		require.Equal(t, "weknora_evaluation_dataset_test", config.Database, "use the isolated evaluation dataset DB")
	}
	db := syncdb.Open(t, dialect)
	directory := "sqlite"
	if dialect == "postgres" {
		directory = "versioned"
	}
	for range 2 {
		raw, err := os.ReadFile("../../../migrations/" + directory + "/003056_evaluation_dataset_versions.up.sql")
		require.NoError(t, err)
		require.NoError(t, db.Exec(string(raw)).Error, "actual migration must be idempotent")
	}
	return db
}

func datasetLibraryBundle() *evaldata.Bundle {
	source := evaldata.Citation{RepositorySHA: strings.Repeat("a", 40), Path: "spec.md", LineStart: 1, LineEnd: 1}
	b := &evaldata.Bundle{
		SchemaVersion: 1,
		Questions: []evaldata.Question{{
			ID: "q", Kind: "answerable", Question: "Question", ReferenceAnswer: "Answer",
			RelevantPassageIDs: []string{"evidence"}, ExpectedCitations: []evaldata.Citation{source},
			ExpectedAccess: "allow", Modes: []string{"hybrid"},
			ReviewStatus: "REVIEW_REQUIRED", ExecutionStatus: "NOT_RUN",
		}},
	}
	for _, id := range []string{"evidence", "distractor"} {
		text := "Private fixture " + id
		digest := sha256.Sum256([]byte(text))
		b.Corpus = append(b.Corpus, evaldata.Passage{
			ID: id, Text: text, Source: source, ContentSHA256: hex.EncodeToString(digest[:]),
		})
	}
	return b
}

func TestEvaluationDatasetLibraryPersistenceIsolationAndVersioning(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := datasetLibraryTestDB(t, dialect)
			svc := NewDatasetService(db).(*DatasetService)
			one := types.WithExecutionTenant(context.Background(), 1)
			two := types.WithExecutionTenant(context.Background(), 2)
			b := datasetLibraryBundle()
			first, err := svc.ImportDatasetVersion(one, "spec", b)
			require.NoError(t, err)
			require.Empty(t, first.Payload)
			again, err := svc.ImportDatasetVersion(one, "spec", b)
			require.NoError(t, err)
			require.Equal(t, first.CreatedAt, again.CreatedAt)
			require.Equal(t, first.Version, again.Version)
			b.Questions[0].ReferenceAnswer = "Revised answer"
			second, err := svc.ImportDatasetVersion(one, "spec", b)
			require.NoError(t, err)
			require.NotEqual(t, first.Version, second.Version)
			reopened := NewDatasetService(db).(*DatasetService)
			old, err := reopened.GetDatasetVersion(one, "spec", first.Version)
			require.NoError(t, err)
			require.Equal(t, "Answer", old.Questions[0].ReferenceAnswer)
			_, err = reopened.GetDatasetVersion(two, "spec", first.Version)
			require.ErrorIs(t, err, gorm.ErrRecordNotFound)
			other, err := reopened.ListDatasetVersions(two, "spec")
			require.NoError(t, err)
			require.Empty(t, other)
			_, err = reopened.GetDatasetVersion(context.Background(), "spec", first.Version)
			require.Error(t, err)
			ref := "jsonl:spec:" + first.Version
			pairs, err := reopened.GetDatasetByID(one, ref)
			require.NoError(t, err)
			require.Len(t, pairs, 1)
			require.Len(t, pairs[0].PIDs, 1, "distractors must not be added to ground truth")
			corpus, err := reopened.DatasetPassages(one, ref)
			require.NoError(t, err)
			require.Len(t, corpus, 2, "complete corpus retains distractors")
			// Code rollback keeps immutable user-authored versions.
			dir := "sqlite"
			if dialect == "postgres" {
				dir = "versioned"
			}
			down, err := os.ReadFile("../../../migrations/" + dir + "/003056_evaluation_dataset_versions.down.sql")
			require.NoError(t, err)
			require.NoError(t, db.Exec(string(down)).Error)
			rows, err := svc.ListDatasetVersions(one, "spec")
			require.NoError(t, err)
			require.Len(t, rows, 2)
			require.Empty(t, rows[0].Payload)
		})
	}
}

func TestEvaluationDatasetLibraryConcurrentImport(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := datasetLibraryTestDB(t, dialect)
			svc := NewDatasetService(db).(*DatasetService)
			ctx := types.WithExecutionTenant(context.Background(), 1)
			b := datasetLibraryBundle()
			var wg sync.WaitGroup
			failures := make(chan error, 8)
			for range 8 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					_, err := svc.ImportDatasetVersion(ctx, "same", b)
					failures <- err
				}()
			}
			wg.Wait()
			close(failures)
			for err := range failures {
				require.NoError(t, err)
			}
			rows, err := svc.ListDatasetVersions(ctx, "same")
			require.NoError(t, err)
			require.Len(t, rows, 1)
		})
	}
}

func TestEvaluationDatasetLibraryRejectsCorruptionAndUnsupportedRuns(t *testing.T) {
	db := datasetLibraryTestDB(t, "sqlite")
	svc := NewDatasetService(db).(*DatasetService)
	ctx := types.WithExecutionTenant(context.Background(), 1)
	b := datasetLibraryBundle()
	b.Questions[0].Kind = "no-answer"
	b.Questions[0].RelevantPassageIDs, b.Questions[0].ExpectedCitations = nil, nil
	row, err := svc.ImportDatasetVersion(ctx, "negative", b)
	require.NoError(t, err)
	// Every model/KB dependency is nil: admission must reject before accessing
	// them, creating temporary data or starting an unbudgeted background task.
	e := &EvaluationService{dataset: svc}
	_, err = e.Evaluation(ctx, "jsonl:negative:"+row.Version, "", "", "")
	require.ErrorContains(t, err, "no-answer")
	require.NoError(t, db.Model(&types.EvaluationDatasetVersion{}).
		Where("tenant_id=? AND dataset_id=? AND version=?", 1, "negative", row.Version).
		Update("payload", types.JSON(`{"schema_version":1,"questions":[],"corpus":[]}`)).Error)
	_, err = svc.GetDatasetVersion(ctx, "negative", row.Version)
	require.ErrorContains(t, err, "integrity")
	for _, id := range []string{"../private", "default", "bad:name"} {
		_, err = svc.ImportDatasetVersion(ctx, id, b)
		require.Error(t, err)
	}
}
