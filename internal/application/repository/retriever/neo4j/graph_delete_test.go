package neo4j

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/neo4j/neo4j-go-driver/v6/neo4j"
	"github.com/stretchr/testify/require"
)

func TestDelGraphReadsBatchOutcomes(t *testing.T) {
	readErr := errors.New("result interrupted")
	for _, tc := range []struct {
		name     string
		results  []deleteBatchResult
		wantErr  string
		wantRuns int
	}{
		{"both stages succeed", []deleteBatchResult{{}, {}}, "", 2},
		{"relationship batch fails", []deleteBatchResult{{failedBatches: 1}, {}}, "delete relationships", 1},
		{"node operations fail", []deleteBatchResult{{}, {failedOperations: 2}}, "delete nodes", 2},
		{"terminated", []deleteBatchResult{{terminated: true}, {}}, "delete relationships", 1},
		{"result read fails", []deleteBatchResult{{err: readErr}, {}}, readErr.Error(), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx := &deleteGraphTx{results: tc.results}
			repo := NewNeo4jRepository(deleteGraphDriver{tx: tx})
			err := repo.DelGraph(context.Background(), []types.NameSpace{{KnowledgeBase: "kb", Knowledge: "doc"}})
			if tc.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tc.wantErr)
			}
			require.Equal(t, tc.wantRuns, tx.runs)
		})
	}
}

type deleteGraphDriver struct {
	neo4j.Driver
	tx *deleteGraphTx
}

func (d deleteGraphDriver) NewSession(context.Context, neo4j.SessionConfig) neo4j.Session {
	return deleteGraphSession{tx: d.tx}
}

type deleteGraphSession struct {
	neo4j.Session
	tx *deleteGraphTx
}

func (s deleteGraphSession) ExecuteWrite(
	_ context.Context, work neo4j.ManagedTransactionWork, _ ...func(*neo4j.TransactionConfig),
) (any, error) {
	return work(s.tx)
}

func (s deleteGraphSession) Close(context.Context) error { return nil }

type deleteGraphTx struct {
	neo4j.ManagedTransaction
	results []deleteBatchResult
	runs    int
	queries []string
	params  []map[string]any
}

func (tx *deleteGraphTx) Run(_ context.Context, query string, params map[string]any) (neo4j.Result, error) {
	tx.queries = append(tx.queries, query)
	tx.params = append(tx.params, params)
	result := tx.results[tx.runs]
	tx.runs++
	return result, nil
}

type deleteBatchResult struct {
	neo4j.Result
	failedBatches    int64
	failedOperations int64
	terminated       bool
	err              error
}

func (r deleteBatchResult) Single(context.Context) (*neo4j.Record, error) {
	if r.err != nil {
		return nil, r.err
	}
	return &neo4j.Record{
		Keys:   []string{"failedBatches", "failedOperations", "wasTerminated"},
		Values: []any{r.failedBatches, r.failedOperations, r.terminated},
	}, nil
}

func TestDelGraphBindsBothLabelsAsData(t *testing.T) {
	tx := &deleteGraphTx{results: make([]deleteBatchResult, 2)}
	repo := NewNeo4jRepository(deleteGraphDriver{tx: tx})
	ns := types.NameSpace{KnowledgeBase: "kb-legacy name", Knowledge: "doc-1"}
	require.NoError(t, repo.DelGraph(context.Background(), []types.NameSpace{ns}))
	require.Len(t, tx.queries, 2)
	for i, q := range tx.queries {
		require.NotContains(t, q, "legacy name")
		require.Contains(t, q, "$labels")
		require.Equal(t, []string{"ENTITYkb_legacy name", "ENTITYdoc_1"}, tx.params[i]["labels"])
		require.Equal(t, ns.Knowledge, tx.params[i]["knowledge_id"])
	}
}

func TestDelGraphRejectsIncompleteBatchBeforeWriting(t *testing.T) {
	tx := &deleteGraphTx{results: make([]deleteBatchResult, 4)}
	repo := NewNeo4jRepository(deleteGraphDriver{tx: tx})
	ns := types.NameSpace{KnowledgeBase: "kb", Knowledge: "doc"}
	require.Error(t, repo.DelGraph(context.Background(), []types.NameSpace{ns, {Knowledge: "doc"}}))
	require.Zero(t, tx.runs)
}
