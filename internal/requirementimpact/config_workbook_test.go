package requirementimpact

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/xuri/excelize/v2"
)

func TestConfigWorkbookFieldBlock(t *testing.T) {
	f := excelize.NewFile()
	defer f.Close()
	_, err := f.NewSheet("数据")
	require.NoError(t, err)
	require.NoError(t, f.SetSheetRow("数据", "B2", &[]string{"ID", "名称", "", "名称"}))
	require.NoError(t, f.SetSheetRow("数据", "B3", &[]string{"1", "配置值", "", "辅助值"}))
	require.NoError(t, f.SetCellStr("数据", "E4", "仅辅助内容"))
	read := func() (ConfigWorkbook, error) {
		b, err := f.WriteToBuffer()
		require.NoError(t, err)
		return ReadConfigWorkbook(b)
	}
	workbook, err := read()
	require.NoError(t, err)
	require.Empty(t, workbook.Issues)
	require.Len(t, workbook.Sheets, 1)
	sheet := workbook.Sheets[0]
	require.Len(t, sheet.Snapshot.Rows, 1)
	require.Equal(t, map[string]any{"ID": "1", "名称": "配置值"}, sheet.Snapshot.Rows[0].Values)
	require.Len(t, sheet.Snapshot.Rows[0].ID, 64, "row id must be a sha256 hex fingerprint")
	require.NotContains(t, sheet.Description, "辅助")
	require.NotContains(t, sheet.Description, "业务主键")
}

// A sheet whose first column repeats (the real B_百世书 突破模板 shape) used
// to be rejected as "业务主键重复". With content fingerprints every row is
// distinct by its full content, so the sheet publishes without any key
// declaration.
func TestConfigWorkbookRepeatedFirstColumnPublishes(t *testing.T) {
	f := excelize.NewFile()
	defer f.Close()
	_, err := f.NewSheet("突破模板")
	require.NoError(t, err)
	require.NoError(t, f.SetSheetRow("突破模板", "A1", &[]string{"模板id", "突破等级", "属性"}))
	require.NoError(t, f.SetSheetRow("突破模板", "A2", &[]string{"201", "309", "441_80"}))
	require.NoError(t, f.SetSheetRow("突破模板", "A3", &[]string{"201", "609", "444_10000"}))
	b, err := f.WriteToBuffer()
	require.NoError(t, err)
	workbook, err := ReadConfigWorkbook(b)
	require.NoError(t, err)
	require.Empty(t, workbook.Issues)
	require.Len(t, workbook.Sheets, 1)
	rows := workbook.Sheets[0].Snapshot.Rows
	require.Len(t, rows, 2)
	require.NotEqual(t, rows[0].ID, rows[1].ID)
	require.Equal(t, "201", rows[0].Values["模板id"])
	require.Equal(t, "441_80", rows[0].Values["属性"])
}

// Identical rows collapse to one record; the fingerprint is independent of
// column order because fields are sorted by header name before hashing.
func TestConfigWorkbookFingerprintIgnoresColumnOrderAndDedupes(t *testing.T) {
	mk := func(header []string, row []string) ConfigWorkbook {
		f := excelize.NewFile()
		defer f.Close()
		require.NoError(t, f.SetSheetRow("Sheet1", "A1", &header))
		require.NoError(t, f.SetSheetRow("Sheet1", "A2", &row))
		require.NoError(t, f.SetSheetRow("Sheet1", "A3", &row))
		b, err := f.WriteToBuffer()
		require.NoError(t, err)
		w, err := ReadConfigWorkbook(b)
		require.NoError(t, err)
		return w
	}
	a := mk([]string{"ID", "名称"}, []string{"1", "a"})
	b := mk([]string{"名称", "ID"}, []string{"a", "1"})
	require.Len(t, a.Sheets[0].Snapshot.Rows, 1, "duplicate rows must collapse")
	require.Equal(t, a.Sheets[0].Snapshot.Rows[0].ID, b.Sheets[0].Snapshot.Rows[0].ID)
}

func TestConfigWorkbookDuplicateHeaderIsSheetIssue(t *testing.T) {
	f := excelize.NewFile()
	defer f.Close()
	require.NoError(t, f.SetSheetRow("Sheet1", "A1", &[]string{"ID", "名称", "名称"}))
	require.NoError(t, f.SetSheetRow("Sheet1", "A2", &[]string{"1", "a", "b"}))
	b, err := f.WriteToBuffer()
	require.NoError(t, err)
	workbook, err := ReadConfigWorkbook(b)
	require.NoError(t, err)
	require.Empty(t, workbook.Sheets)
	require.Equal(t, []string{"Sheet1"}, workbook.SkippedSheets)
	require.Equal(t, "config_sheet_invalid", workbook.Issues[0].Code)
	require.Contains(t, workbook.Issues[0].Message, "表头为空或重复")
}

func TestConfigWorkbookRealSamples(t *testing.T) {
	dir := os.Getenv("WEKNORA_WORKBOOK_REAL_SAMPLES")
	if dir == "" {
		t.Skip("requires real workbook samples")
	}
	for name, tables := range map[string][]string{"B_标签.xlsx": {"Sheet1"}, "B_表情.xlsx": {"表情", "Sheet2"}} {
		t.Run(name, func(t *testing.T) {
			f, err := os.Open(filepath.Join(dir, name))
			require.NoError(t, err)
			defer f.Close()
			workbook, err := ReadConfigWorkbook(f)
			require.NoError(t, err)
			var names []string
			for _, s := range workbook.Sheets {
				names = append(names, s.Snapshot.Table)
				t.Logf("sheet=%s rows=%d", s.Snapshot.Table, len(s.Snapshot.Rows))
			}
			require.Equal(t, tables, names)
		})
	}
}
