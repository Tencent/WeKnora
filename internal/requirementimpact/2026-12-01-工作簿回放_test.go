package requirementimpact

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/xuri/excelize/v2"
)

func TestReplayWorkbooks(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, sheets map[string][][]string) string {
		t.Helper()
		f := excelize.NewFile()
		defer f.Close()
		for sheet, rows := range sheets {
			if _, err := f.NewSheet(sheet); err != nil {
				t.Fatal(err)
			}
			for i, row := range rows {
				cell, _ := excelize.CoordinatesToCellName(1, i+1)
				if err := f.SetSheetRow(sheet, cell, &row); err != nil {
					t.Fatal(err)
				}
			}
		}
		p := filepath.Join(dir, name)
		if err := f.SaveAs(p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	header := []string{"规则ID", "配置表.字段", "业务ID", "功能点", "测试点", "证据Sheet", "证据单元格"}
	prd := func(name, cell string) string {
		return write(name, map[string][][]string{
			"原文": {{"这条规则使用开放等级"}}, referenceSheet: {header, {"R1", "活动.等级", "001", "入口", "测试一\n测试二", "原文", cell}},
		})
	}
	before := WorkbookVersion{write("2026-12-01-旧配置.xlsx", map[string][][]string{"活动": {{"ID", "等级"}, {"001", "10"}, {"1", "20"}}}), prd("2026-12-01-旧需求.xlsx", "A1")}
	after := WorkbookVersion{write("2026-12-01-新配置.xlsx", map[string][][]string{"活动": {{"ID", "等级"}, {"1", "20"}, {"001", "15"}}}), prd("2026-12-01-新需求.xlsx", "A1")}
	report, err := ReplayWorkbooks(before, after, "活动", "B")
	if err != nil || !report.NeedsReview || len(report.Changes) != 1 || !slices.Equal(report.Tests, []string{"测试一", "测试二"}) {
		t.Fatalf("%+v %v", report, err)
	}
	item := report.Changes[0]
	if item.Change.RowID != "001" || len(item.Matches) != 2 || item.Matches[0].Rule.Source != "2026-12-01-旧需求.xlsx#原文!A1" {
		t.Fatalf("%+v", item)
	}
	after.Requirement = prd("2026-12-01-无效需求.xlsx", "B1")
	if _, err = ReplayWorkbooks(before, after, "活动", "B"); err == nil {
		t.Fatal("empty evidence accepted")
	}
}
