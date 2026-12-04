package requirementimpact

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/xuri/excelize/v2"
)

const contractFixture = `<ExcelConfig><files>
<file path="E:\SixLines\ProjectXX\Design\项目配置表\B_百世书.xlsx"><sheets>
<sheet sheet_name="百世书" json_file_name="DictBaiShiShu"><columns>
<column colunm_excel_name="书籍ID" column_json_name="id" column_json_type="number" colunm_lite_ignore="false"/>
<column colunm_excel_name="书籍名称" column_json_name="name" column_json_type="string" colunm_lite_ignore="false"/>
<column colunm_excel_name="底图资源" column_json_name="bg" column_json_type="string" colunm_lite_ignore="true"/>
</columns></sheet>
</sheets></file></files></ExcelConfig>`

func contractWorkbook(t *testing.T) []byte {
	t.Helper()
	f := excelize.NewFile()
	defer f.Close()
	_, err := f.NewSheet("百世书")
	require.NoError(t, err)
	require.NoError(t, f.SetSheetRow("百世书", "A1",
		&[]string{"书籍ID", "书籍名称", "底图资源", "策划看"}))
	require.NoError(t, f.SetSheetRow("百世书", "A2", &[]string{"101", "八卦经", "book_res", "note"}))
	require.NoError(t, f.SetSheetRow("百世书", "A3", &[]string{"", "首列空应丢弃", "", ""}))
	require.NoError(t, f.SetSheetRow("百世书", "A4", &[]string{"201", "玄元册", "book_res2", "x"}))
	// Undeclared helper sheet: must be ignored without diagnostics.
	_, err = f.NewSheet("策划看")
	require.NoError(t, err)
	require.NoError(t, f.SetSheetRow("策划看", "A1", &[]string{"说明文字"}))
	b, err := f.WriteToBuffer()
	require.NoError(t, err)
	return b.Bytes()
}

func TestContractPublishesDeclaredColumnsAndIgnoresUndeclaredSheets(t *testing.T) {
	contract, err := ParseExportContract(strings.NewReader(contractFixture))
	require.NoError(t, err)
	decl := contract.Workbook("项目配置表/B_百世书.xlsx")
	require.Len(t, decl, 1)
	require.Len(t, decl[0].Columns, 2, "lite_ignore column must not be exported")

	wb, err := ReadConfigWorkbookWithContract(bytes.NewReader(contractWorkbook(t)), decl)
	require.NoError(t, err)
	require.Empty(t, wb.Issues, "undeclared sheets are not diagnostics")
	require.Len(t, wb.Sheets, 1)
	rows := wb.Sheets[0].Snapshot.Rows
	require.Len(t, rows, 2, "first-column-empty row dropped like the export tool")
	// json_name keys; the undeclared right-side column is excluded.
	require.Equal(t, map[string]any{"id": "101", "name": "八卦经"}, rows[0].Values)
	require.Len(t, rows[0].ID, 64, "row identity stays a content fingerprint")
	require.Contains(t, wb.Sheets[0].Description, "id（书籍ID）")
}

func TestContractDriftIsReportedNotSilentlyDropped(t *testing.T) {
	f := excelize.NewFile()
	defer f.Close()
	require.NoError(t, f.SetSheetRow("Sheet1", "A1", &[]string{"书籍ID", "备注"}))
	require.NoError(t, f.SetSheetRow("Sheet1", "A2", &[]string{"1", "a"}))
	b, err := f.WriteToBuffer()
	require.NoError(t, err)

	contract, err := ParseExportContract(strings.NewReader(contractFixture))
	require.NoError(t, err)
	decl := contract.Workbook("B_百世书.xlsx")
	// Point the declaration at Sheet1 so the sheet exists but a column is gone.
	decl[0].Sheet = "Sheet1"
	wb, err := ReadConfigWorkbookWithContract(bytes.NewReader(b.Bytes()), decl)
	require.NoError(t, err)
	require.Len(t, wb.Sheets, 1, "remaining columns still publish")
	require.Len(t, wb.Sheets[0].Snapshot.Rows, 1)
	require.Len(t, wb.Issues, 1)
	require.Equal(t, "config_contract_drift", wb.Issues[0].Code)
	require.Contains(t, wb.Issues[0].Message, "书籍名称")
}

func TestDefaultExportContractParsesAndCoversRealWorkbook(t *testing.T) {
	contract, err := DefaultExportContract()
	require.NoError(t, err)
	require.NotEmpty(t, contract.Files)
	decl := contract.Workbook("some/design/项目配置表/G_怪物表.xlsx")
	require.NotEmpty(t, decl)
	for _, s := range decl {
		require.NotEmpty(t, s.Columns)
	}
}

// End-to-end inside the package: contract reader -> ApplyConfigWorkbook ->
// LoadSnapshot readback, the same store calls ingestGitLabWorkbook makes.
// Re-delivery must be idempotent; a contract drift on one sheet must not
// publish that sheet's stale columns nor wipe the other sheets.
func TestContractWorkbookAppliesAndReadsBack(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	contract, err := ParseExportContract(strings.NewReader(contractFixture))
	require.NoError(t, err)
	decl := contract.Workbook("B_百世书.xlsx")

	wb, err := ReadConfigWorkbookWithContract(bytes.NewReader(contractWorkbook(t)), decl)
	require.NoError(t, err)
	require.NoError(t, store.ApplyConfigWorkbook(ctx, 7, "kb", "doc-1", wb))
	snap, err := store.LoadSnapshot(ctx, 7, "kb", "doc-1", "百世书")
	require.NoError(t, err)
	require.Len(t, snap.Rows, 2)
	var got map[string]any
	for _, r := range snap.Rows {
		if r.Values["id"] == "201" {
			got = r.Values
		}
	}
	require.Equal(t, map[string]any{"id": "201", "name": "玄元册"}, got)

	// Re-apply the same version: no churn, same fingerprints.
	require.NoError(t, store.ApplyConfigWorkbook(ctx, 7, "kb", "doc-1", wb))
	again, err := store.LoadSnapshot(ctx, 7, "kb", "doc-1", "百世书")
	require.NoError(t, err)
	require.Equal(t, snap, again)
}
