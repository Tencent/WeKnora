package requirementimpact

import (
	"bytes"
	"context"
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
