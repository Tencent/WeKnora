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
		return ReadConfigWorkbook(b, nil)
	}
	workbook, err := read()
	require.NoError(t, err)
	require.Empty(t, workbook.Issues)
	require.Len(t, workbook.Sheets, 1)
	require.Equal(t, []Row{{ID: "1", Values: map[string]any{"名称": "配置值"}}}, workbook.Sheets[0].Snapshot.Rows)
	require.NotContains(t, workbook.Sheets[0].Description, "辅助")
	require.NoError(t, f.SetSheetRow("数据", "B5", &[]string{"1", "重复"}))
	workbook, err = read()
	require.NoError(t, err)
	require.Empty(t, workbook.Sheets)
	require.Len(t, workbook.Issues, 1)
	require.Equal(t, "config_key_required", workbook.Issues[0].Code)
	require.Contains(t, workbook.Issues[0].Message, "业务主键重复")
}

func TestConfigWorkbookExplicitCompositeKey(t *testing.T) {
	f := excelize.NewFile()
	defer f.Close()
	_, err := f.NewSheet("突破模板")
	require.NoError(t, err)
	require.NoError(t, f.SetSheetRow("突破模板", "A1", &[]string{"模板id", "突破等级", "突破属性"}))
	require.NoError(t, f.SetSheetRow("突破模板", "A2", &[]string{"201", "309", "441_80"}))
	require.NoError(t, f.SetSheetRow("突破模板", "A3", &[]string{"201", "609", "444_10000"}))
	b, err := f.WriteToBuffer()
	require.NoError(t, err)
	workbook, err := ReadConfigWorkbook(b, map[string][]string{"突破模板": {"模板id", "突破等级"}})
	require.NoError(t, err)
	require.Empty(t, workbook.Issues)
	require.Len(t, workbook.Sheets, 1)
	rows := workbook.Sheets[0].Snapshot.Rows
	require.Len(t, rows, 2)
	require.Equal(t, `{"模板id":"201","突破等级":"309"}`, rows[0].ID)
	require.Equal(t, `{"模板id":"201","突破等级":"609"}`, rows[1].ID)
	require.Equal(t, map[string]any{"突破属性": "441_80"}, rows[0].Values)
}

func TestConfigWorkbookMissingDeclaredKeyIsSheetIssue(t *testing.T) {
	f := excelize.NewFile()
	defer f.Close()
	require.NoError(t, f.SetSheetRow("Sheet1", "A1", &[]string{"ID", "名称"}))
	require.NoError(t, f.SetSheetRow("Sheet1", "A2", &[]string{"1", "a"}))
	b, err := f.WriteToBuffer()
	require.NoError(t, err)
	workbook, err := ReadConfigWorkbook(b, map[string][]string{"Sheet1": {"不存在"}})
	require.NoError(t, err)
	require.Empty(t, workbook.Sheets)
	require.Equal(t, []string{"Sheet1"}, workbook.SkippedSheets)
	require.Equal(t, "config_key_invalid", workbook.Issues[0].Code)
	require.Contains(t, workbook.Issues[0].Message, "不存在")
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
			workbook, err := ReadConfigWorkbook(f, nil)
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
