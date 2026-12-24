package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	filesvc "github.com/Tencent/WeKnora/internal/application/service/file"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	_ "github.com/duckdb/duckdb-go/v2"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
	"github.com/xuri/excelize/v2"
)

// The data-table path reads response.Content directly and never applies the
// document-summary JSON contract. A table or column description cut off at its
// own budget (512 / 2048 tokens) is still worth indexing, so these callers must
// keep returning it instead of failing the whole table summary task.
func TestTableDescriptionCallersKeepTruncatedReplies(t *testing.T) {
	truncated := &types.ChatResponse{
		Content:      "| country | capital |\n| --- | --- |\n| Alpha Republic | North",
		FinishReason: "length",
	}
	service := &DataTableSummaryService{}

	t.Run("table description", func(t *testing.T) {
		got, err := service.generateTableDescription(
			context.Background(),
			&fixedResponseSummaryChat{response: truncated},
			"data_analysis_table", "country TEXT, capital TEXT", "alpha / north city", "",
		)
		if err != nil {
			t.Fatalf("generateTableDescription() error = %v", err)
		}
		if !strings.Contains(got, truncated.Content) {
			t.Fatalf("truncated table description was dropped:\n%s", got)
		}
	})

	t.Run("column descriptions", func(t *testing.T) {
		got, err := service.generateColumnDescriptions(
			context.Background(),
			&fixedResponseSummaryChat{response: truncated},
			"data_analysis_table", "country TEXT, capital TEXT", "alpha / north city", "",
		)
		if err != nil {
			t.Fatalf("generateColumnDescriptions() error = %v", err)
		}
		if !strings.Contains(got, truncated.Content) {
			t.Fatalf("truncated column descriptions were dropped:\n%s", got)
		}
	})
}

func TestBuildSampleDataDescriptionIncludesDataAnalysisRows(t *testing.T) {
	service := &DataTableSummaryService{}
	result := &types.ToolResult{Data: map[string]interface{}{
		"rows": []map[string]string{
			{"date": "20250101", "status": "approved"},
			{"date": "20250102", "status": "pending"},
		},
	}}

	got := service.buildSampleDataDescription(context.Background(), result, 10)
	for _, want := range []string{
		`"date":"20250101"`,
		`"status":"approved"`,
		`"date":"20250102"`,
		`"status":"pending"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("sample description missing %s:\n%s", want, got)
		}
	}
}

func TestBuildSampleDataDescriptionSupportsDecodedRows(t *testing.T) {
	service := &DataTableSummaryService{}
	result := &types.ToolResult{Data: map[string]interface{}{
		"rows": []map[string]interface{}{
			{"date": "20250101", "count": float64(3)},
		},
	}}

	got := service.buildSampleDataDescription(context.Background(), result, 10)
	for _, want := range []string{`"date":"20250101"`, `"count":3`} {
		if !strings.Contains(got, want) {
			t.Errorf("sample description missing %s:\n%s", want, got)
		}
	}
}

func TestBuildSampleDataDescriptionLimitsRows(t *testing.T) {
	service := &DataTableSummaryService{}
	result := &types.ToolResult{Data: map[string]interface{}{
		"rows": []map[string]string{
			{"id": "first"},
			{"id": "second"},
		},
	}}

	got := service.buildSampleDataDescription(context.Background(), result, 1)
	if !strings.Contains(got, `"id":"first"`) {
		t.Fatalf("first row missing:\n%s", got)
	}
	if strings.Contains(got, `"id":"second"`) {
		t.Fatalf("sample limit was ignored:\n%s", got)
	}
}

type tableSummaryChatResult struct {
	response *types.ChatResponse
	err      error
}

type tableSummaryChatAPI = chat.Chat

type tableSummaryChat struct {
	tableSummaryChatAPI
	results []tableSummaryChatResult
	prompts []string
	calls   int
}

func (c *tableSummaryChat) Chat(
	_ context.Context, messages []chat.Message, _ *chat.ChatOptions,
) (*types.ChatResponse, error) {
	if len(messages) > 0 {
		c.prompts = append(c.prompts, messages[0].Content)
	}
	result := c.results[c.calls]
	c.calls++
	return result.response, result.err
}

type tableSummaryModelService struct {
	interfaces.ModelService
	model chat.Chat
}

func (s tableSummaryModelService) GetChatModel(context.Context, string) (chat.Chat, error) {
	return s.model, nil
}

func (s tableSummaryModelService) GetEmbeddingModel(context.Context, string) (embedding.Embedder, error) {
	return nil, nil // The recording index below does not call an embedding provider.
}

type tableSummaryTenantService struct {
	interfaces.TenantService
}

func (tableSummaryTenantService) GetTenantByID(_ context.Context, id uint64) (*types.Tenant, error) {
	return &types.Tenant{ID: id, RetrieverEngines: types.RetrieverEngines{Engines: []types.RetrieverEngineParams{{
		RetrieverType: types.VectorRetrieverType, RetrieverEngineType: types.PostgresRetrieverEngineType,
	}}}}, nil
}

type tableSummaryIndex struct {
	interfaces.RetrieveEngineService
	indexed []*types.IndexInfo
}

func (*tableSummaryIndex) EngineType() types.RetrieverEngineType {
	return types.PostgresRetrieverEngineType
}

func (*tableSummaryIndex) Support() []types.RetrieverType {
	return []types.RetrieverType{types.VectorRetrieverType}
}

func (e *tableSummaryIndex) BatchIndex(
	_ context.Context, _ embedding.Embedder, infos []*types.IndexInfo, _ []types.RetrieverType,
) error {
	e.indexed = append(e.indexed, infos...)
	return nil
}

type tableSummaryRegistry struct {
	interfaces.RetrieveEngineRegistry
	index *tableSummaryIndex
}

func (r tableSummaryRegistry) GetRetrieveEngineService(
	types.RetrieverEngineType,
) (interfaces.RetrieveEngineService, error) {
	return r.index, nil
}

// Exercise the handler boundary with a real CSV, DuckDB and chunk repository;
// model responses and vector indexing stay local through recording fixtures.
func newTableSummaryOutputFixture(t *testing.T, results ...tableSummaryChatResult) (
	*DataTableSummaryService, *asynq.Task, *documentWriteFixture, *tableSummaryChat, *tableSummaryIndex,
) {
	t.Helper()
	f := newDocumentWriteFixture(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "sales.csv")
	require.NoError(t, os.WriteFile(path, []byte("product,quantity\nbrush,3\nshampoo,2\n"), 0o600))
	require.NoError(t, f.db.Model(&types.Knowledge{}).Where("id = ?", "doc").Updates(map[string]any{
		"file_type": "csv", "file_path": path, "parse_status": types.ParseStatusCompleted,
	}).Error)
	db, err := sql.Open("duckdb", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	model := &tableSummaryChat{results: results}
	index := &tableSummaryIndex{}
	svc := &DataTableSummaryService{
		knowledgeService: f.svc, knowledgeBaseService: f.kbs, chunkService: f.chunks,
		modelService: tableSummaryModelService{model: model}, tenantService: tableSummaryTenantService{},
		fileService: filesvc.NewLocalFileService(dir, ""), sqlDB: db,
		retrieveEngine: tableSummaryRegistry{index: index},
	}
	payload, err := json.Marshal(DataTableSummaryPayload{TenantID: 7, KnowledgeID: "doc"})
	require.NoError(t, err)
	return svc, asynq.NewTask(types.TypeDataTableSummary, payload), f, model, index
}

func TestDataTableSummaryHandleRejectsInvalidOutput(t *testing.T) {
	providerErr := errors.New("provider unavailable")
	for stage, name := range []string{"table", "column"} {
		for _, tc := range []struct {
			name   string
			result tableSummaryChatResult
			want   error
		}{
			{name: "nil", want: errEmptySummaryOutput},
			{
				name: "whitespace", result: tableSummaryChatResult{response: &types.ChatResponse{Content: " \n\t "}},
				want: errEmptySummaryOutput,
			},
			{name: "provider error", result: tableSummaryChatResult{err: providerErr}, want: providerErr},
		} {
			t.Run(name+"/"+tc.name, func(t *testing.T) {
				results := []tableSummaryChatResult{
					{response: &types.ChatResponse{Content: "Product quantities"}},
					{response: &types.ChatResponse{Content: "Column details"}},
				}
				results[stage] = tc.result
				svc, task, f, model, index := newTableSummaryOutputFixture(t, results...)
				err := svc.Handle(context.Background(), task)
				require.ErrorIs(t, err, tc.want)
				require.NotErrorIs(t, err, asynq.SkipRetry)
				require.Equal(t, stage+1, model.calls, "generation must stop at the failing stage")
				require.Empty(t, index.indexed)
				chunks, err := f.chunkRepo.ListAllChunksByKnowledgeID(f.ctx, 7, "doc")
				require.NoError(t, err)
				require.Len(t, chunks, 1, "neither summary chunk may be published on failure")
				require.Equal(t, "original", chunks[0].Content)
				knowledge, err := f.svc.GetKnowledgeByID(f.ctx, "doc")
				require.NoError(t, err)
				require.Equal(t, types.ParseStatusCompleted, knowledge.ParseStatus)
			})
		}
	}
}

func TestDataTableSummaryHandlePreservesValidOutput(t *testing.T) {
	svc, task, f, model, index := newTableSummaryOutputFixture(t,
		tableSummaryChatResult{response: &types.ChatResponse{Content: " \nProduct quantities\n"}},
		tableSummaryChatResult{response: &types.ChatResponse{Content: "\n- product: item name\n- quantity: units\n"}},
	)
	require.NoError(t, svc.Handle(context.Background(), task))
	require.Equal(t, 2, model.calls)
	chunks, err := f.chunkRepo.ListChunksByKnowledgeIDAndTypes(f.ctx, 7, "doc", []types.ChunkType{
		types.ChunkTypeTableSummary, types.ChunkTypeTableColumn,
	})
	require.NoError(t, err)
	require.Len(t, chunks, 2)
	byType := make(map[types.ChunkType]*types.Chunk, len(chunks))
	for _, chunk := range chunks {
		byType[chunk.ChunkType] = chunk
		require.Equal(t, int(types.ChunkStatusIndexed), chunk.Status)
	}
	summary, column := byType[types.ChunkTypeTableSummary], byType[types.ChunkTypeTableColumn]
	require.NotNil(t, summary)
	require.NotNil(t, column)
	require.Equal(t, "# Table Summary\n\nTable name: dataset\n\n \nProduct quantities\n", summary.Content)
	require.Equal(t,
		"# Table Column Information\n\nTable name: dataset\n\n\n- product: item name\n- quantity: units\n",
		column.Content,
	)
	require.Equal(t, summary.ID, column.ParentChunkID)
	require.Len(t, index.indexed, 2)
	indexedContent := make(map[string]string, len(index.indexed))
	for _, info := range index.indexed {
		indexedContent[info.ChunkID] = info.Content
	}
	require.Equal(t, map[string]string{summary.ID: summary.Content, column.ID: column.Content}, indexedContent)
}

func TestDataTableSummaryHandleOversizedFirstRow(t *testing.T) {
	svc, task, f, model, index := newTableSummaryOutputFixture(t,
		tableSummaryChatResult{response: &types.ChatResponse{Content: "Product notes"}},
		tableSummaryChatResult{response: &types.ChatResponse{Content: "product, notes"}},
	)
	var doc types.Knowledge
	require.NoError(t, f.db.Where("id = ?", "doc").First(&doc).Error)
	longNote := strings.Repeat("长", 30000)
	require.NoError(t, os.WriteFile(doc.FilePath, []byte("product,notes\nbrush,"+longNote+"\n"), 0o600))
	require.NoError(t, svc.Handle(t.Context(), task))
	require.Len(t, index.indexed, 2)
	require.Len(t, model.prompts, 2)
	for _, prompt := range model.prompts {
		require.Contains(t, prompt, "- notes (VARCHAR)")
		require.Contains(t, prompt, "Sample data omitted")
		require.NotContains(t, prompt, longNote)
	}
}

func TestDataTableSummaryHandleMergedHeaderExcel(t *testing.T) {
	db, err := sql.Open("duckdb", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	for _, ext := range []string{"spatial", "excel"} {
		if _, err := db.Exec("INSTALL " + ext + "; LOAD " + ext + ";"); err != nil {
			t.Skipf("cannot install/load duckdb %s extension: %v", ext, err)
		}
	}

	f := newDocumentWriteFixture(t)
	dir := t.TempDir()
	xlsxPath := filepath.Join(dir, "sales_merged.xlsx")
	wb := excelize.NewFile()
	require.NoError(t, wb.SetCellValue("Sheet1", "A1", "2026 年度销售统计"))
	require.NoError(t, wb.MergeCell("Sheet1", "A1", "D1"))
	for i, h := range []string{"月份", "地区", "销售额", "占比"} {
		cell, err := excelize.CoordinatesToCellName(i+1, 2)
		require.NoError(t, err)
		require.NoError(t, wb.SetCellValue("Sheet1", cell, h))
	}
	for i, v := range []any{"1月", "华东", 100, 0.25} {
		cell, err := excelize.CoordinatesToCellName(i+1, 3)
		require.NoError(t, err)
		require.NoError(t, wb.SetCellValue("Sheet1", cell, v))
	}
	require.NoError(t, wb.SaveAs(xlsxPath))
	require.NoError(t, wb.Close())

	require.NoError(t, f.db.Model(&types.Knowledge{}).Where("id = ?", "doc").Updates(map[string]any{
		"file_type": "xlsx", "file_name": "sales_merged.xlsx",
		"file_path": xlsxPath, "parse_status": types.ParseStatusCompleted,
	}).Error)

	model := &tableSummaryChat{results: []tableSummaryChatResult{
		{response: &types.ChatResponse{Content: "Sales summary"}},
		{response: &types.ChatResponse{Content: "- 月份\n- 地区\n- 销售额\n- 占比"}},
	}}
	index := &tableSummaryIndex{}
	svc := &DataTableSummaryService{
		knowledgeService: f.svc, knowledgeBaseService: f.kbs, chunkService: f.chunks,
		modelService: tableSummaryModelService{model: model}, tenantService: tableSummaryTenantService{},
		fileService: filesvc.NewLocalFileService(dir, ""), sqlDB: db,
		retrieveEngine: tableSummaryRegistry{index: index},
	}
	payload, err := json.Marshal(DataTableSummaryPayload{TenantID: 7, KnowledgeID: "doc"})
	require.NoError(t, err)
	require.NoError(t, svc.Handle(context.Background(), asynq.NewTask(types.TypeDataTableSummary, payload)))
	require.Len(t, model.prompts, 2)
	for _, prompt := range model.prompts {
		require.Contains(t, prompt, "- 月份 (VARCHAR)")
		require.Contains(t, prompt, "- 地区 (VARCHAR)")
		require.Contains(t, prompt, "- 销售额 (VARCHAR)")
		require.Contains(t, prompt, "- 占比 (VARCHAR)")
		require.NotContains(t, prompt, "2026 年度销售统计")
		require.Contains(t, prompt, `"地区":"华东"`)
	}
}
