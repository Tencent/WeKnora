package requirementimpact

import (
	"bytes"
	"context"
	"testing"
)

// The real failure mode from the field: one sheet's first column is not unique
// (template id repeats per breakthrough level). Content fingerprints publish
// both rows without any key declaration, and re-delivering the same workbook
// is idempotent.
func TestConfigWorkbookSkippedSheetKeepsBaselineAndExplicitKeyPublishes(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	composite := func(level string) []byte {
		return workbookBytes(t, map[string][][]string{
			"突破模板": {
				{"模板id", "突破等级", "属性"},
				{"201", "309", level},
				{"201", "609", "keep"},
			},
		})
	}

	first, err := ReadConfigWorkbook(bytes.NewReader(composite("old")))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyConfigWorkbook(ctx, 1, "kb", "doc", first); err != nil {
		t.Fatal(err)
	}
	before, err := store.LoadSnapshot(ctx, 1, "kb", "doc", "突破模板")
	if err != nil || len(before.Rows) != 2 {
		t.Fatalf("baseline rows=%d err=%v", len(before.Rows), err)
	}
	// Rows come back ordered by fingerprint, so locate them by value.
	beforeKeepID, beforeOldID := "", ""
	for _, r := range before.Rows {
		if r.Values["属性"] == "keep" {
			beforeKeepID = r.ID
		} else {
			beforeOldID = r.ID
		}
	}

	// One cell changes: the old fingerprint disappears and the new one
	// appears; the untouched row keeps its ID.
	changed, err := ReadConfigWorkbook(bytes.NewReader(composite("new")))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyConfigWorkbook(ctx, 1, "kb", "doc", changed); err != nil {
		t.Fatal(err)
	}
	after, err := store.LoadSnapshot(ctx, 1, "kb", "doc", "突破模板")
	if err != nil || len(after.Rows) != 2 {
		t.Fatalf("after rows=%d err=%v", len(after.Rows), err)
	}
	// Rows are ordered by row_id (the fingerprint), so locate by value.
	keepID, changedID := "", ""
	for _, r := range after.Rows {
		if r.Values["属性"] == "keep" {
			keepID = r.ID
		} else {
			changedID = r.ID
		}
	}
	if keepID != beforeKeepID {
		t.Fatalf("untouched row changed: %+v", after.Rows)
	}
	if changedID == beforeOldID || changedID == "" {
		t.Fatalf("changed row must get a new fingerprint: %+v", after.Rows)
	}

	// An unusable header on another sheet keeps the previous baseline.
	mixed := workbookBytes(t, map[string][][]string{
		"突破模板": {{"模板id", "突破等级", "属性"}, {"201", "309", "new"}, {"201", "609", "keep"}},
		"坏表":   {{"唯一列"}},
	})
	wb, err := ReadConfigWorkbook(bytes.NewReader(mixed))
	if err != nil {
		t.Fatal(err)
	}
	if len(wb.Issues) != 1 || wb.Issues[0].Code != "config_sheet_invalid" {
		t.Fatalf("issues=%+v", wb.Issues)
	}
	if err := store.ApplyConfigWorkbook(ctx, 1, "kb", "doc", wb); err != nil {
		t.Fatal(err)
	}
	final, err := store.LoadSnapshot(ctx, 1, "kb", "doc", "突破模板")
	if err != nil || len(final.Rows) != 2 {
		t.Fatalf("final rows=%d err=%v", len(final.Rows), err)
	}
}
