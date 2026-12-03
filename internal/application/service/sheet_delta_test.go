package service

import "testing"

func TestSheetReuseKeepsUnchangedSheet(t *testing.T) {
	previous := []sheetUnit{{Name: "玩法", Content: "旧规则", Hash: sheetHash("旧规则")}, {Name: "数值", Content: "1", Hash: sheetHash("1")}}
	current := []sheetUnit{{Name: "玩法", Content: "旧规则"}, {Name: "数值", Content: "2"}}
	plan := planSheetReuse(previous, current)
	if len(plan.Reused) != 1 || plan.Reused[0] != "玩法" {
		t.Fatalf("reused=%v", plan.Reused)
	}
	if len(plan.Changed) != 1 || plan.Changed[0].Name != "数值" || plan.Changed[0].Hash == "" {
		t.Fatalf("changed=%v", plan.Changed)
	}
	if len(plan.Removed) != 0 {
		t.Fatalf("removed=%v", plan.Removed)
	}
}

func TestSheetReuseRemovesDeletedSheetOnly(t *testing.T) {
	previous := []sheetUnit{{Name: "甲", Hash: sheetHash("a")}, {Name: "乙", Hash: sheetHash("b")}}
	plan := planSheetReuse(previous, []sheetUnit{{Name: "甲", Content: "a"}})
	if len(plan.Removed) != 1 || plan.Removed[0] != "乙" || len(plan.Reused) != 1 {
		t.Fatalf("plan=%+v", plan)
	}
}
