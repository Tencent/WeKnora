package tools

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	_ "github.com/duckdb/duckdb-go/v2"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// newPlainDuckDB opens an in-memory DuckDB without optional extensions; CSV
// loading needs none of them.
func newPlainDuckDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("duckdb", ":memory:")
	if err != nil {
		t.Fatalf("open duckdb: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func writeCSV(t *testing.T, name string, rows ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(strings.Join(rows, "\n")+"\n"), 0o600); err != nil {
		t.Fatalf("write csv: %v", err)
	}
	return path
}

type csvFileService struct {
	interfaces.FileService
	files map[string]string // file path -> CSV content
}

func (s *csvFileService) GetFile(_ context.Context, filePath string) (io.ReadCloser, error) {
	content, ok := s.files[filePath]
	if !ok {
		return nil, fmt.Errorf("no such file %q", filePath)
	}
	return io.NopCloser(strings.NewReader(content)), nil
}

func testTableTool(doc *types.Knowledge, files interfaces.FileService, db *sql.DB, session string) *QueryTableTool {
	doc.KnowledgeBaseID = "kb"
	loader := NewTableLoader(nil, nil, files, db, session)
	service := &mapKnowledgeService{docs: map[string]*types.Knowledge{doc.ID: doc}}
	return NewQueryTableTool(loader, service, types.SearchTargets{
		{Type: types.SearchTargetTypeKnowledge, KnowledgeBaseID: "kb", KnowledgeIDs: []string{doc.ID}},
	})
}

func TestQueryTableRejectsUnknownInputBeforeLoading(t *testing.T) {
	ctx := context.Background()
	service := &mapKnowledgeService{}
	tool := NewQueryTableTool(nil, service, nil)
	for _, raw := range []string{
		`{"knowledge_id":"a","sql":"SELECT 1"}`,
		`{"knowledge_id":"a","query":{"sql":"SELECT 1"}}`,
		`{"knowledge_id":"a","query":{"fields":["id"],"table":"other"}}`,
		`{"knowledge_id":"a","query":{"where":[{"field":"id","op":"eq","value":"1","expression":"1"}]}}`,
		`{"knowledge_id":"a","query":{"aggregates":[{"fn":"count","sql":"SELECT 1"}]}}`,
		`{"knowledge_id":"a","query":{"path":"other.csv"}}`,
		`{"knowledge_id":"a","query":null}`,
		`{"knowledge_id":"a","query":{}} {}`,
	} {
		result, err := tool.Execute(ctx, []byte(raw))
		require.Error(t, err, raw)
		require.False(t, result.Success)
	}
	require.Zero(t, service.lookups)
	registry := NewToolRegistry()
	registry.RegisterTool(tool)
	_, err := registry.GetTool("data_analysis")
	require.Error(t, err)
	require.NotContains(t, string(tool.schema), `"sql"`)
	res, err := registry.ExecuteTool(ctx, "data_analysis", []byte(`{"knowledge_id":"a","sql":"SELECT 1"}`))
	require.NoError(t, err)
	require.False(t, res.Success)
	require.Contains(t, res.Error, "query_table")
	for _, raw := range []string{
		`{"knowledge_id":"a","query":{},"sql":"SELECT 1"}`,
		`{"knowledge_id":"a","query":{"where":[{"field":"id","op":"is_null","sql":"SELECT 1"}]}}`,
	} {
		res, _ = registry.ExecuteTool(ctx, ToolQueryTable, []byte(raw))
		require.False(t, res.Success)
		require.Contains(t, res.Error, "sql")
	}
	require.Zero(t, service.lookups)
}

func TestQueryTableHasNoImplicitSourceScope(t *testing.T) {
	doc := &types.Knowledge{ID: "doc", KnowledgeBaseID: "kb"}
	service := &mapKnowledgeService{docs: map[string]*types.Knowledge{doc.ID: doc}}
	for _, targets := range []types.SearchTargets{
		nil,
		{{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "other"}},
		{{Type: types.SearchTargetTypeKnowledge, KnowledgeBaseID: "kb", KnowledgeIDs: []string{"other-doc"}}},
	} {
		tool := NewQueryTableTool(nil, service, targets)
		result, err := tool.Execute(context.Background(), []byte(`{"knowledge_id":"doc","query":{}}`))
		require.Error(t, err)
		require.False(t, result.Success)
	}
}

func TestQueryTableLoadErrorsKeepStorageDetailsPrivate(t *testing.T) {
	doc := &types.Knowledge{ID: "a", FilePath: "private-storage/orders.csv", FileType: "csv"}
	tool := testTableTool(doc, &csvFileService{}, newPlainDuckDB(t), "private")
	defer tool.Cleanup(t.Context())
	result, err := tool.Execute(t.Context(), []byte(`{"knowledge_id":"a","query":{}}`))
	require.Error(t, err)
	require.False(t, result.Success)
	require.NotContains(t, err.Error(), doc.FilePath)
	require.NotContains(t, result.Error, doc.FilePath)
}

func TestTableLoaderRejectsUnsupportedFilesBeforeOpening(t *testing.T) {
	loader := NewTableLoader(nil, nil, &csvFileService{}, nil, "non-table")
	_, err := loader.LoadFromKnowledge(t.Context(), &types.Knowledge{ID: "a", FileType: "pdf"})
	require.ErrorContains(t, err, "unsupported file type")
}

func TestQueryTableKeepsLabelsAndValuesOutOfStatements(t *testing.T) {
	header := "Order \"Status\"\u00a0列"
	value := "A\u00a0B's 20%_"
	alias := "合计 \"人民币\""
	schema := &TableSchema{TableName: "k_docs", Columns: []ColumnInfo{{Name: header}, {Name: "amount"}}}
	q := TableQuery{
		Where:      []TableFilter{{Field: header, Op: "eq", Value: &value}},
		Aggregates: []TableAggregate{{Field: "amount", Fn: "sum", As: alias}},
		OrderBy:    []TableOrder{{Field: alias, Dir: "desc"}},
	}
	plan, err := compileTableQuery(schema, q)
	require.NoError(t, err)
	for _, token := range []string{header, value, alias, "amount"} {
		require.NotContains(t, plan.statement, token)
	}
	require.Equal(t, []any{value, 51, 0}, plan.args)
	q.Where[0].Value = new("different")
	other, err := compileTableQuery(schema, q)
	require.NoError(t, err)
	require.Equal(t, plan.statement, other.statement)

	doc := &types.Knowledge{ID: "source-1", FilePath: "orders.csv", FileType: "csv"}
	csv := "\"Order \"\"Status\"\"\u00a0列\",amount\n" + value + ",10\nA B's 20%_,200\n" + value + ",50\n"
	files := &csvFileService{files: map[string]string{doc.FilePath: csv}}
	tool := testTableTool(doc, files, newPlainDuckDB(t), "labels")
	defer tool.Cleanup(context.Background())
	q.Where[0].Value = &value
	args, err := json.Marshal(QueryTableInput{KnowledgeID: doc.ID, Query: &q})
	require.NoError(t, err)
	result, err := tool.Execute(context.Background(), args)
	require.NoError(t, err)
	require.Equal(t, []map[string]string{{alias: "60"}}, result.Data["rows"])
	require.NotContains(t, result.Output, doc.ID)
	require.Equal(t, 1, tool.knowledgeService.(*mapKnowledgeService).lookups)
}

func TestTablePlanRejectsInvalidOperations(t *testing.T) {
	schema := &TableSchema{TableName: "k_doc", Columns: []ColumnInfo{{Name: "id"}, {Name: "region"}}}
	for _, q := range []TableQuery{
		{Fields: []string{"missing"}},
		{Fields: []string{"id", "id"}},
		{Fields: []string{"region"}, Aggregates: []TableAggregate{{Fn: "count"}}},
		{Where: []TableFilter{{Field: "id", Op: "unknown", Value: new("1")}}},
		{Where: []TableFilter{{Field: "id", Op: "eq"}}},
		{Where: []TableFilter{{Field: "id", Op: "is_null", Value: new("1")}}},
		{Where: []TableFilter{{Field: "id", Op: "contains", Numeric: true, Value: new("1")}}},
		{Where: make([]TableFilter, 21)},
		{GroupBy: make([]TableGroup, 4)},
		{GroupBy: []TableGroup{{Field: "id", Bucket: "decade"}}},
		{Aggregates: []TableAggregate{{Fn: "other", Field: "id"}}},
		{Aggregates: []TableAggregate{{Fn: "sum"}}},
		{Aggregates: []TableAggregate{{Fn: "count", As: "n"}, {Fn: "count", As: "n"}}},
		{OrderBy: []TableOrder{{Field: "missing"}}},
		{OrderBy: []TableOrder{{Field: "id", Dir: "random"}}},
		{Limit: -1},
		{Limit: 201},
		{Offset: -1},
	} {
		_, err := compileTableQuery(schema, q)
		require.Error(t, err, "%+v", q)
	}
}

func TestTableQueryIsolatesConcurrentDocuments(t *testing.T) {
	db := newPlainDuckDB(t)
	loader := NewTableLoader(nil, nil, nil, db, "concurrent")
	ctx := context.Background()
	defer loader.Cleanup(ctx)
	var schemas []*TableSchema
	for i := 1; i <= 4; i++ {
		name := fmt.Sprintf("k_doc_%d", i)
		schema, err := loader.loadFromCSV(ctx, writeCSV(t, name+".csv", "id", strconv.Itoa(i)), name)
		require.NoError(t, err)
		schemas = append(schemas, schema)
	}
	var wg sync.WaitGroup
	for range 20 {
		for i, schema := range schemas {
			wg.Go(func() {
				result, err := loader.Query(ctx, schema, TableQuery{})
				if err != nil || !strings.Contains(result.Output, fmt.Sprintf(`"id":"%d"`, i+1)) {
					t.Errorf("unexpected document %d: %+v %v", i, result, err)
				}
			})
		}
	}
	wg.Wait()
	foreign := NewTableLoader(nil, nil, nil, db, "other")
	_, err := foreign.Query(ctx, schemas[0], TableQuery{})
	require.Error(t, err)
}

func TestTableSchemaAndQueryShareTheAuthorizedSnapshot(t *testing.T) {
	ctx := context.Background()
	doc := &types.Knowledge{ID: "snapshot", FilePath: "snapshot.csv", FileType: "csv"}
	files := &csvFileService{files: map[string]string{doc.FilePath: "销售额,订单编号\n10,001\n20,002\n"}}
	tool := testTableTool(doc, files, newPlainDuckDB(t), "snapshot")
	defer tool.Cleanup(ctx)
	schemaTool := NewDataSchemaTool(tool.knowledgeService, &readDocChunkRepo{}).WithTableLoader(tool.loader)
	_, err := schemaTool.Execute(ctx, []byte(`{"knowledge_id":"snapshot"}`))
	require.Error(t, err, "a schema request without search targets must fail closed")
	require.Empty(t, tool.loader.loadedTables)
	schemaTool.WithSearchTargets(tool.targets)
	schemaResult, err := schemaTool.Execute(ctx, []byte(`{"knowledge_id":"snapshot"}`))
	require.NoError(t, err)
	require.Contains(t, schemaResult.Output, "- 订单编号 (VARCHAR)")
	require.EqualValues(t, 2, schemaResult.Data["row_count"])
	require.NotContains(t, schemaResult.Output, tool.loader.tableName(doc))

	// Reading the same file twice could change which header a column index refers to.
	delete(files.files, doc.FilePath)
	result, err := tool.Execute(ctx, []byte(`{"knowledge_id":"snapshot","query":{"fields":["订单编号"]}}`))
	require.NoError(t, err)
	require.Contains(t, result.Output, `"订单编号":"001"`)
	schemaTool.WithSearchTargets(nil)
	_, err = schemaTool.Execute(ctx, []byte(`{"knowledge_id":"snapshot"}`))
	require.Error(t, err)
}

func TestTableQueryOperations(t *testing.T) {
	ctx := context.Background()
	loader := NewTableLoader(nil, nil, nil, newPlainDuckDB(t), "operations")
	defer loader.Cleanup(ctx)
	path := writeCSV(t, "sales.csv", "id,region,amount,day,note",
		"01,East,10,2026-01-05,first",
		"02,West,2,2026-02-06,second",
		"03,East,0.10,2026-01-07,",
		"04,West,0.20,2026-02-08,100%_real",
		"05,East,,2026-02-09,last")
	schema, err := loader.loadFromCSV(ctx, path, "sales")
	require.NoError(t, err)
	query := func(q TableQuery) *types.ToolResult {
		t.Helper()
		result, err := loader.Query(ctx, schema, q)
		require.NoError(t, err)
		require.True(t, result.Success)
		return result
	}
	stats := query(TableQuery{
		Aggregates: []TableAggregate{
			{Fn: "sum", Field: "amount"},
			{Fn: "avg", Field: "amount"},
			{Fn: "min", Field: "amount"},
			{Fn: "max", Field: "amount"},
			{Fn: "count_distinct", Field: "region"},
			{Fn: "count"},
			{Fn: "count", Field: "amount"},
		},
	})
	require.Equal(t, []map[string]string{{
		"sum_amount": "12.3", "avg_amount": "3.075", "min_amount": "0.1", "max_amount": "10",
		"count_distinct_region": "2", "count": "5", "count_amount": "4",
	}}, stats.Data["rows"])
	filtered := query(TableQuery{
		Where:   []TableFilter{{Field: "amount", Op: "gte", Value: new("2"), Numeric: true}},
		GroupBy: []TableGroup{{Field: "region"}},
		Aggregates: []TableAggregate{
			{Fn: "sum", Field: "amount", As: "total"}, {Fn: "share_pct", Field: "amount", As: "pct"},
		},
		OrderBy: []TableOrder{{Field: "total", Dir: "desc"}},
		Limit:   1,
	})
	require.Equal(t, []map[string]string{{"region": "East", "total": "10", "pct": "83.33"}}, filtered.Data["rows"])
	require.Equal(t, true, filtered.Data["truncated"])
	require.Equal(t, 1, filtered.Data["next_offset"])
	paged := query(TableQuery{
		Fields: []string{"id", "amount"}, Where: []TableFilter{{Field: "amount", Op: "not_null"}},
		OrderBy: []TableOrder{{Field: "amount", Dir: "desc", Numeric: true}}, Limit: 1, Offset: 1,
	})
	require.Equal(t, []map[string]string{{"id": "02", "amount": "2"}}, paged.Data["rows"])
	buckets := query(TableQuery{
		GroupBy: []TableGroup{{Field: "day", Bucket: "month"}}, OrderBy: []TableOrder{{Field: "day"}},
	})
	require.Equal(t, []map[string]string{
		{"day": "2026-01-01", "count": "2"}, {"day": "2026-02-01", "count": "3"},
	}, buckets.Data["rows"])
	matches := query(TableQuery{
		Fields: []string{"id"},
		Where: []TableFilter{
			{Field: "note", Op: "contains", Value: new("%_")}, {Field: "region", Op: "starts_with", Value: new("W")},
		},
	})
	require.Equal(t, []map[string]string{{"id": "04"}}, matches.Data["rows"])
	empty := query(TableQuery{Where: []TableFilter{{Field: "id", Op: "eq", Value: new("never")}}})
	require.Equal(t, 0, empty.Data["row_count"])
	require.Contains(t, empty.Output, "No matching records")
	_, err = loader.Query(ctx, schema, TableQuery{Aggregates: []TableAggregate{{Fn: "sum", Field: "region"}}})
	require.Error(t, err, "invalid numeric data must not silently give a partial total")
	require.NotContains(t, err.Error(), "East")
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = loader.Query(canceled, schema, TableQuery{})
	require.ErrorIs(t, err, context.Canceled)
}

func TestTableQueryPagesRemainStableForTiedResults(t *testing.T) {
	loader := NewTableLoader(nil, nil, nil, newPlainDuckDB(t), "pages")
	defer loader.Cleanup(t.Context())
	path := writeCSV(t, "pages.csv", "rowid,region,units", "03,West,2", "02,East,2", "01,North,2")
	schema, err := loader.loadFromCSV(t.Context(), path, "pages")
	require.NoError(t, err)

	checkPages := func(q TableQuery, field string, want []string) {
		t.Helper()
		q.Limit = 1
		for offset, value := range want {
			q.Offset = offset
			result, err := loader.Query(t.Context(), schema, q)
			require.NoError(t, err)
			rows := result.Data["rows"].([]map[string]string)
			require.Len(t, rows, 1)
			require.Equal(t, value, rows[0][field])
			require.Equal(t, offset < len(want)-1, result.Data["truncated"])
		}
	}
	// Preserve source order for detail ties, including documents with a rowid header.
	checkPages(TableQuery{
		Fields: []string{"rowid", "units"}, OrderBy: []TableOrder{{Field: "units", Numeric: true}},
	}, "rowid", []string{"03", "02", "01"})
	// Equal aggregates must have a stable secondary sort across separate runs.
	checkPages(TableQuery{
		GroupBy: []TableGroup{{Field: "region"}}, OrderBy: []TableOrder{{Field: "count", Dir: "desc"}},
	}, "region", []string{"East", "North", "West"})
}

func TestTableQueryBoundsOutput(t *testing.T) {
	ctx := WithOutputBudget(context.Background(), maxTableOutputBytes)
	loader := NewTableLoader(nil, nil, nil, newPlainDuckDB(t), "bounds")
	defer loader.Cleanup(ctx)
	large := strings.Repeat("a", maxTableOutputBytes/2+1)
	path := writeCSV(t, "large.csv", "id,note", "1,"+large, "2,"+large, "3,"+large+large)
	schema, err := loader.loadFromCSV(ctx, path, "large_rows")
	require.NoError(t, err)
	result, err := loader.Query(ctx, schema, TableQuery{OrderBy: []TableOrder{{Field: "id"}}})
	require.NoError(t, err)
	require.Equal(t, 1, result.Data["row_count"])
	require.Equal(t, true, result.Data["truncated"])
	require.Equal(t, 1, result.Data["next_offset"])
	_, err = loader.Query(ctx, schema, TableQuery{Where: []TableFilter{{Field: "id", Op: "eq", Value: new("3")}}})
	require.ErrorIs(t, err, ErrTableRowTooLarge)
}

func TestTableQueryRespectsRegistryBudget(t *testing.T) {
	ctx := context.Background()
	doc := &types.Knowledge{ID: "doc", FilePath: "rows.csv", FileType: "csv"}
	large := strings.Repeat("表", 100)
	files := &csvFileService{files: map[string]string{"rows.csv": "id,note\n1," + large + "\n2," + large + "\n"}}
	tool := testTableTool(doc, files, newPlainDuckDB(t), "budget")
	defer tool.Cleanup(ctx)
	registry := NewToolRegistry()
	registry.RegisterTool(tool)
	registry.SetMaxToolOutputSize(220)
	result, err := registry.ExecuteTool(ctx, ToolQueryTable, []byte(`{"knowledge_id":"doc","query":{}}`))
	require.NoError(t, err)
	require.True(t, result.Success, result.Error)
	require.Equal(t, 1, result.Data["next_offset"])
	first, footer, _ := strings.Cut(result.Output, "\n")
	require.True(t, json.Valid([]byte(first)))
	require.Contains(t, first, large)
	require.Contains(t, footer, "offset 1")
}
