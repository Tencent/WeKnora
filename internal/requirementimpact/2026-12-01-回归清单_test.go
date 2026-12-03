package requirementimpact

import (
	"github.com/xuri/excelize/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestScopeKeepsEvidence(t *testing.T) {
	old := Snapshot{Table: "T", Complete: true}
	next := Snapshot{Table: "T", Complete: true, Rows: []Row{{"1", map[string]any{"x": 1}}}}
	r := []Rule{{ID: "R", Field: "T.x", Feature: "F", Source: "prd#R", Tests: []string{"B", "A"}}}
	s, e := BuildScope(old, next, r, r, true)
	if e != nil || s.NeedsReview || !slices.Equal(s.Features, []string{"F"}) || !slices.Equal(s.Tests, []string{"A", "B"}) || len(s.Changes[0].Matches) != 2 {
		t.Fatalf("%+v %v", s, e)
	}
}

func TestTowerWorkbookReplay(t *testing.T) {
	root := os.Getenv("DESIGN_REPLAY_ROOT")
	if root == "" {
		t.Skip("set DESIGN_REPLAY_ROOT to the local design checkout")
	}
	open := func(path string) *excelize.File {
		f, e := excelize.OpenFile(path)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { f.Close() })
		return f
	}
	sheet := "挑战奖励"
	snapshot := func(f *excelize.File) Snapshot {
		rows, e := f.GetRows(sheet)
		if e != nil || len(rows) < 2 || len(rows[0]) < 4 || !slices.Equal(rows[0][:4], []string{"奖励ID", "层数", "达标人数", "奖励"}) {
			t.Fatalf("template mismatch: %v", e)
		}
		s := Snapshot{Table: sheet, Complete: true}
		for _, row := range rows[1:] {
			if len(row) == 0 || row[0] == "" {
				continue
			}
			if len(row) < 4 {
				t.Fatal("partial row")
			}
			s.Rows = append(s.Rows, Row{row[0], map[string]any{"层数": row[1], "达标人数": row[2], "奖励": row[3]}})
		}
		return s
	}
	cfg := open(filepath.Join(root, "项目配置表", "Z_镇妖塔.xlsx"))
	old := snapshot(cfg)
	prd := open(filepath.Join(root, "策划文档", "Z_镇妖塔系统_李健.xlsx"))
	text, e := prd.GetCellValue("基础逻辑", "O209")
	if e != nil || !strings.Contains(text, "通关人数的达标奖励") {
		t.Fatal("PRD evidence mismatch")
	}
	if v, _ := cfg.GetCellValue(sheet, "C2"); v != "8" {
		t.Fatalf("unexpected baseline %s", v)
	}
	if e = cfg.SetCellInt(sheet, "C2", 9); e != nil {
		t.Fatal(e)
	}
	p := filepath.Join(t.TempDir(), "2026-12-01-镇妖塔变更.xlsx")
	if e = cfg.SaveAs(p); e != nil {
		t.Fatal(e)
	}
	next := snapshot(open(p))
	rules := []Rule{{ID: "奖励人数", Field: "挑战奖励.达标人数", Feature: "本服通关人数达标奖励", Source: "基础逻辑!O209", Tests: []string{"8人未达标", "9人达标"}}}
	s, e := BuildScope(old, next, rules, rules, false)
	if e != nil || !s.NeedsReview || len(s.Changes) != 1 || s.Changes[0].Change.RowID != "1" || s.Changes[0].Change.Before != "8" || s.Changes[0].Change.After != "9" || !slices.Equal(s.Features, []string{"本服通关人数达标奖励"}) || !slices.Equal(s.Tests, []string{"8人未达标", "9人达标"}) {
		t.Fatalf("%+v %v", s, e)
	}
	t.Logf("rows=%d changes=%d features=%v tests=%v", len(next.Rows), len(s.Changes), s.Features, s.Tests)
}
