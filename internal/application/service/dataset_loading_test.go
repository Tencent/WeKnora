package service

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/parquet-go/parquet-go"
	"github.com/stretchr/testify/require"
)

func evaluationParquetFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, parquet.WriteFile(filepath.Join(dir, "queries.parquet"), []TextInfo{
		{ID: 20, Text: "second question"}, {ID: 10, Text: "first question"},
	}))
	require.NoError(t, parquet.WriteFile(filepath.Join(dir, "corpus.parquet"), []TextInfo{
		{ID: 0, Text: "first evidence"}, {ID: 1, Text: "second evidence"}, {ID: 2, Text: "distractor"},
	}))
	require.NoError(t, parquet.WriteFile(filepath.Join(dir, "answers.parquet"), []TextInfo{
		{ID: 100, Text: "first answer"}, {ID: 200, Text: "second answer"},
	}))
	require.NoError(t, parquet.WriteFile(filepath.Join(dir, "qrels.parquet"), []RelsInfo{
		{QID: 10, PID: 0}, {QID: 20, PID: 1},
	}))
	require.NoError(t, parquet.WriteFile(filepath.Join(dir, "qas.parquet"), []QaInfo{
		{QID: 10, AID: 100}, {QID: 20, AID: 200},
	}))
	return dir
}

func TestEvaluationDatasetReadFailuresReturnErrors(t *testing.T) {
	files := []string{"queries.parquet", "corpus.parquet", "answers.parquet", "qrels.parquet", "qas.parquet"}
	for _, file := range files {
		t.Run(file, func(t *testing.T) {
			dir := evaluationParquetFixture(t)
			require.NoError(t, os.Remove(filepath.Join(dir, file)))
			svc := &DatasetService{defaultDatasetDir: dir}
			pairs, err := svc.GetDatasetByID(t.Context(), "default")
			require.ErrorContains(t, err, file)
			require.Nil(t, pairs)
		})
	}
	t.Run("corrupt file", func(t *testing.T) {
		dir := evaluationParquetFixture(t)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "corpus.parquet"), []byte("invalid"), 0o600))
		pairs, err := (&DatasetService{defaultDatasetDir: dir}).GetDatasetByID(t.Context(), "default")
		require.Error(t, err)
		require.Nil(t, pairs)
	})
}

func TestEvaluationDatasetSelectionAndStableOrder(t *testing.T) {
	svc := &DatasetService{defaultDatasetDir: evaluationParquetFixture(t)}
	pairs, err := svc.GetDatasetByID(t.Context(), "different-dataset")
	require.ErrorContains(t, err, "unknown evaluation dataset")
	require.Nil(t, pairs, "never silently evaluate a different requested dataset")

	for range 20 {
		pairs, err = svc.GetDatasetByID(t.Context(), "default")
		require.NoError(t, err)
		require.Len(t, pairs, 2)
		require.Equal(t, 10, pairs[0].QID)
		require.Equal(t, "first answer", pairs[0].Answer)
		require.Equal(t, []int{0}, pairs[0].PIDs)
		require.Equal(t, []string{"first evidence"}, pairs[0].Passages)
		require.Equal(t, 20, pairs[1].QID)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	pairs, err = svc.GetDatasetByID(ctx, "default")
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, pairs)
}
