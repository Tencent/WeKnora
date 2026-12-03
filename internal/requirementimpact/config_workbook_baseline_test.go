package requirementimpact

import (
	"bytes"
	"context"
	"testing"
)

// The real failure mode from the field: one sheet's first column is not unique
// (template id repeats per breakthrough level). Without a declaration the sheet
// is skipped with a diagnostic and its previous baseline survives; with the
// composite key declared, both rows publish and the baseline advances.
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

	first, err := ReadConfigWorkbook(bytes.NewReader(composite("old")), map[string][]string{"突破模板": {"模板id", "突破等级"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyConfigWorkbook(ctx, 1, "kb", "doc", first); err != nil {
		t.Fatal(err)
	}
	before, err := store.LoadSnapshot(ctx, 1, "kb", "突破模板")
	if err != nil || len(before.Rows) != 2 {
		t.Fatalf("baseline rows=%d err=%v", len(before.Rows), err)
	}

	// Same knowledge ID re-delivers the workbook WITHOUT the key declaration:
	// the sheet cannot establish identity, so it must be skipped and its own
	// previous baseline must survive.
	undoc, err := ReadConfigWorkbook(bytes.NewReader(composite("new")), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(undoc.Sheets) != 0 || len(undoc.Issues) != 1 || undoc.Issues[0].Code != "config_key_required" {
		t.Fatalf("workbook=%+v", undoc)
	}
	if err := store.ApplyConfigWorkbook(ctx, 1, "kb", "doc", undoc); err != nil {
		t.Fatal(err)
	}
	after, err := store.LoadSnapshot(ctx, 1, "kb", "突破模板")
	if err != nil || len(after.Rows) != 2 {
		t.Fatalf("skipped sheet wiped baseline: rows=%d err=%v", len(after.Rows), err)
	}
	for _, row := range after.Rows {
		if row.Values["属性"] == "new" {
			t.Fatalf("skipped sheet still published: %+v", row)
		}
	}

	// Declaring the composite key publishes both rows under stable IDs.
	documented, err := ReadConfigWorkbook(bytes.NewReader(composite("new")), map[string][]string{"突破模板": {"模板id", "突破等级"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyConfigWorkbook(ctx, 1, "kb", "doc", documented); err != nil {
		t.Fatal(err)
	}
	final, err := store.LoadSnapshot(ctx, 1, "kb", "突破模板")
	if err != nil || len(final.Rows) != 2 {
		t.Fatalf("final rows=%d err=%v", len(final.Rows), err)
	}
	seen := map[string]string{}
	for _, row := range final.Rows {
		seen[row.ID] = row.Values["属性"].(string)
	}
	if seen[`{"模板id":"201","突破等级":"309"}`] != "new" || seen[`{"模板id":"201","突破等级":"609"}`] != "keep" {
		t.Fatalf("composite key rows = %+v", final.Rows)
	}
}
