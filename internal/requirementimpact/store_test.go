package requirementimpact

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	"github.com/xuri/excelize/v2"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(db)
	if err := s.AutoMigrate(); err != nil {
		t.Fatal(err)
	}
	return s
}

func workbookBytes(t *testing.T, sheets map[string][][]string) []byte {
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
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// One-cell change: full scan, exactly one row written, report traces to PRD.
func TestIngestSingleCellChange(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	header := []string{"规则ID", "配置表.字段", "业务ID", "功能点", "测试点", "证据Sheet", "证据单元格"}
	prd := workbookBytes(t, map[string][][]string{
		"基础逻辑":         {{"本服通关人数的达标奖励"}},
		referenceSheet: {header, {"R1", "挑战奖励.达标人数", "1", "本服通关人数达标奖励", "8人未达标\n9人达标", "基础逻辑", "A1"}},
	})
	if _, err := IngestWorkbook(ctx, s, 1, "kb", "prd-1", "prd.xlsx", bytes.NewReader(prd), "", ""); err != nil {
		t.Fatal(err)
	}
	cfg := func(v string) []byte {
		return workbookBytes(t, map[string][][]string{
			"挑战奖励": {{"奖励ID", "层数", "达标人数"}, {"1", "50", v}, {"2", "100", "8"}, {"3", "150", "8"}},
		})
	}
	first, err := IngestWorkbook(ctx, s, 1, "kb", "cfg-1", "old.xlsx", bytes.NewReader(cfg("8")), "挑战奖励", "C")
	if err != nil || first.Stats.WrittenRows != 3 || len(first.Reports) != 0 {
		t.Fatalf("first=%+v err=%v", first, err)
	}
	second, err := IngestWorkbook(ctx, s, 1, "kb", "cfg-2", "new.xlsx", bytes.NewReader(cfg("9")), "挑战奖励", "C")
	if err != nil {
		t.Fatal(err)
	}
	if second.Stats.ScannedRows != 3 || second.Stats.WrittenRows != 1 || len(second.Reports) != 1 {
		t.Fatalf("second=%+v", second)
	}
	rep := second.Reports[0]
	if rep.Status != "needs_review" || rep.Mode != "incremental" || rep.BeforeKnowledgeID != "cfg-1" {
		t.Fatalf("report=%+v", rep)
	}
	if len(rep.Scope.Changes) != 1 || rep.Scope.Changes[0].Change.RowID != "1" ||
		rep.Scope.Changes[0].Change.Before != "8" || rep.Scope.Changes[0].Change.After != "9" {
		t.Fatalf("changes=%+v", rep.Scope.Changes)
	}
	if !slices.Equal(rep.Scope.Features, []string{"本服通关人数达标奖励"}) ||
		!slices.Equal(rep.Scope.Tests, []string{"8人未达标", "9人达标"}) {
		t.Fatalf("scope=%+v", rep.Scope)
	}
	if got := rep.Scope.Changes[0].Matches[0].Rule.Source; got != "prd.xlsx#基础逻辑!A1" {
		t.Fatalf("source=%s", got)
	}
	// Unchanged rows keep their original ingest pointer: only row 1 was rewritten.
	owner := ""
	if err := s.db.Raw("SELECT knowledge_id FROM config_rows WHERE tenant_id = 1 AND knowledge_base_id = 'kb' AND table_name = '挑战奖励' ORDER BY updated_at DESC LIMIT 1").Scan(&owner).Error; err != nil {
		t.Fatal(err)
	}
	snap, err := s.LoadSnapshot(ctx, 1, "kb", owner, "挑战奖励")
	if err != nil || len(snap.Rows) != 3 {
		t.Fatalf("snap=%+v err=%v", snap, err)
	}
	// Rows are knowledge-partitioned: cfg-2 owns a complete copy of the sheet
	// (row 1 updated, rows 2-3 carried over from cfg-1).
	var rows []ConfigRow
	s.db.Where("table_name = ? AND knowledge_id = ?", "挑战奖励", "cfg-2").Find(&rows)
	if len(rows) != 3 {
		t.Fatalf("cfg-2 partition has %d rows, want 3", len(rows))
	}
	for _, r := range rows {
		if r.RowID == "1" {
			var values map[string]any
			if err := json.Unmarshal([]byte(r.ValuesJSON), &values); err != nil || values["达标人数"] != "9" {
				t.Fatalf("row 1 values=%v err=%v", values, err)
			}
		}
	}
	// Same version pair re-delivered: no duplicate report rows.
	if _, err := IngestWorkbook(ctx, s, 1, "kb", "cfg-2", "new.xlsx", bytes.NewReader(cfg("9")), "挑战奖励", "C"); err != nil {
		t.Fatal(err)
	}
	reports, err := s.ListReports(ctx, 1, "kb", 10)
	if err != nil || len(reports) != 1 {
		t.Fatalf("reports=%d err=%v", len(reports), err)
	}
}

// PRD without test points: feature stays listed, status must be needs_review.
func TestIngestMissingTestsNeedsReview(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	header := []string{"规则ID", "配置表.字段", "业务ID", "功能点", "测试点", "证据Sheet", "证据单元格"}
	prd := workbookBytes(t, map[string][][]string{
		"基础逻辑":         {{"原文"}},
		referenceSheet: {header, {"R1", "T.x", "", "功能A", "", "基础逻辑", "A1"}},
	})
	if _, err := IngestWorkbook(ctx, s, 1, "kb", "prd-1", "prd.xlsx", bytes.NewReader(prd), "", ""); err != nil {
		t.Fatal(err)
	}
	cfg := func(v string) []byte {
		return workbookBytes(t, map[string][][]string{"T": {{"ID", "x"}, {"1", v}}})
	}
	if _, err := IngestWorkbook(ctx, s, 1, "kb", "c1", "a.xlsx", bytes.NewReader(cfg("1")), "T", "B"); err != nil {
		t.Fatal(err)
	}
	res, err := IngestWorkbook(ctx, s, 1, "kb", "c2", "b.xlsx", bytes.NewReader(cfg("2")), "T", "B")
	if err != nil || len(res.Reports) != 1 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	rep := res.Reports[0]
	if rep.Status != "needs_review" || !slices.Equal(rep.Scope.Features, []string{"功能A"}) || len(rep.Scope.Tests) != 0 {
		t.Fatalf("rep=%+v", rep)
	}
}

// No references at all: change still listed, needs_review, never "no regression".
func TestIngestNoReferences(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	cfg := func(v string) []byte {
		return workbookBytes(t, map[string][][]string{"T": {{"ID", "x"}, {"1", v}}})
	}
	if _, err := IngestWorkbook(ctx, s, 1, "kb", "c1", "a.xlsx", bytes.NewReader(cfg("1")), "T", "B"); err != nil {
		t.Fatal(err)
	}
	res, err := IngestWorkbook(ctx, s, 1, "kb", "c2", "b.xlsx", bytes.NewReader(cfg("2")), "T", "B")
	if err != nil || len(res.Reports) != 1 || res.Reports[0].Status != "needs_review" ||
		len(res.Reports[0].Scope.Changes) != 1 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

// Full rebuild vs incremental: same change values and evidence for the target version.
func TestFullRebuildMatchesIncremental(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	header := []string{"规则ID", "配置表.字段", "业务ID", "功能点", "测试点", "证据Sheet", "证据单元格"}
	prd := workbookBytes(t, map[string][][]string{
		"基础逻辑":         {{"原文"}},
		referenceSheet: {header, {"R1", "T.x", "1", "F", "t1\nt2", "基础逻辑", "A1"}},
	})
	if _, err := IngestWorkbook(ctx, s, 1, "kb", "p", "prd.xlsx", bytes.NewReader(prd), "", ""); err != nil {
		t.Fatal(err)
	}
	cfg := func(v string) []byte {
		return workbookBytes(t, map[string][][]string{"T": {{"ID", "x"}, {"1", v}, {"2", "7"}}})
	}
	if _, err := IngestWorkbook(ctx, s, 1, "kb", "c1", "a.xlsx", bytes.NewReader(cfg("1")), "T", "B"); err != nil {
		t.Fatal(err)
	}
	inc, err := IngestWorkbook(ctx, s, 1, "kb", "c2", "b.xlsx", bytes.NewReader(cfg("2")), "T", "B")
	if err != nil {
		t.Fatal(err)
	}
	full, err := RebuildFull(ctx, s, 1, "kb", "c2", "b.xlsx", bytes.NewReader(cfg("2")), "T", "B")
	if err != nil {
		t.Fatal(err)
	}
	ir, fr := inc.Reports[0], full.Reports[0]
	// Full mode also lists the untouched row 2 as added; without a reference
	// for it the whole report is honestly needs_review, so compare per-change.
	if fr.Mode != "full" || ir.Status != "needs_review" || fr.Status != "needs_review" {
		t.Fatalf("inc=%+v full=%+v", ir, fr)
	}
	if !slices.Equal(ir.Scope.Features, fr.Scope.Features) || !slices.Equal(ir.Scope.Tests, fr.Scope.Tests) {
		t.Fatalf("scope mismatch")
	}
	// The incremental change on row 1 must appear in the full report with the same after value.
	var found bool
	for _, c := range fr.Scope.Changes {
		if c.Change.RowID == "1" && c.Change.After == "2" && c.Change.Kind == "added" {
			found = true
			if c.Matches[0].Rule.Source != ir.Scope.Changes[0].Matches[0].Rule.Source {
				t.Fatalf("evidence mismatch")
			}
		}
	}
	if !found {
		t.Fatalf("full report missing row 1: %+v", fr.Scope.Changes)
	}
	// Persisted snapshot after rebuild equals the new file exactly.
	snap, err := s.LoadSnapshot(ctx, 1, "kb", "c2", "T")
	if err != nil || len(snap.Rows) != 2 || snap.Rows[0].Values["x"] != "2" {
		t.Fatalf("snap=%+v err=%v", snap, err)
	}
}

// Tenant/KB isolation: another KB never sees this KB's rows, rules or reports.
func TestStoreScopeIsolation(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	cfg := workbookBytes(t, map[string][][]string{"T": {{"ID", "x"}, {"1", "1"}}})
	if _, err := IngestWorkbook(ctx, s, 1, "kb", "c1", "a.xlsx", bytes.NewReader(cfg), "T", "B"); err != nil {
		t.Fatal(err)
	}
	snap, err := s.LoadSnapshot(ctx, 1, "other", "c1", "T")
	if err != nil || len(snap.Rows) != 0 {
		t.Fatalf("leak=%+v", snap)
	}
	snap, err = s.LoadSnapshot(ctx, 2, "kb", "c1", "T")
	if err != nil || len(snap.Rows) != 0 {
		t.Fatalf("tenant leak=%+v", snap)
	}
}

var _ = filepath.Join

// Two workbooks may own a sheet with the same name: storage is partitioned by
// knowledge, so neither delivery is rejected (the old KB-wide ownership
// conflict made 37 workbooks fail per round with "配置表已由其他文档管理").
func TestApplyConfigWorkbookSameSheetNameAcrossWorkbooks(t *testing.T) {
	s := newTestStore(t)
	rows := [][]string{{"ID", "名称"}, {"1", "a"}}
	sheetsA, err := ReadConfigWorkbook(bytes.NewReader(workbookBytes(t, map[string][][]string{"共享表": rows})))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := s.ApplyConfigWorkbook(ctx, 1, "kb", "doc-a", sheetsA); err != nil {
		t.Fatal(err)
	}
	sheetsB, err := ReadConfigWorkbook(bytes.NewReader(workbookBytes(t, map[string][][]string{"共享表": rows})))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyConfigWorkbook(ctx, 1, "kb", "doc-b", sheetsB); err != nil {
		t.Fatalf("same-named sheet in another workbook must not conflict: %v", err)
	}
	snap, err := s.LoadSnapshot(ctx, 1, "kb", "doc-a", "共享表")
	if err != nil || len(snap.Rows) != 1 {
		t.Fatalf("doc-a rows=%+v err=%v", snap, err)
	}
	snap, err = s.LoadSnapshot(ctx, 1, "kb", "doc-b", "共享表")
	if err != nil || len(snap.Rows) != 1 {
		t.Fatalf("doc-b rows=%+v err=%v", snap, err)
	}
}
