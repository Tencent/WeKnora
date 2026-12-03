package requirementimpact

import (
	"fmt"
	"reflect"
	"sort"
)

// Row is one configuration record. ID is the content fingerprint computed by
// rowFingerprint; Values holds every column including the first one.
type Row struct {
	ID     string
	Values map[string]any
}

// Snapshot is one sheet's complete row set for one knowledge version.
type Snapshot struct {
	Table    string
	Rows     []Row
	Complete bool
}

// Change describes one added, modified or deleted row between two snapshots
// of the same sheet.
type Change struct {
	RowID  string
	Kind   string
	Before any
	After  any
}

// Compare identifies row-level changes. A failed or partial read must not be
// supplied as complete, since doing so would turn missing data into deletions.
func Compare(before, after Snapshot) ([]Change, error) {
	if !before.Complete || !after.Complete || before.Table == "" || before.Table != after.Table {
		return nil, fmt.Errorf("snapshots must be complete and belong to the same named table")
	}
	a := make(map[string]Row, len(before.Rows))
	for _, r := range before.Rows {
		a[r.ID] = r
	}
	b := make(map[string]Row, len(after.Rows))
	for _, r := range after.Rows {
		b[r.ID] = r
	}
	ids := make([]string, 0, len(a)+len(b))
	for id := range a {
		ids = append(ids, id)
	}
	for id := range b {
		if _, exists := a[id]; !exists {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	var changes []Change
	for _, id := range ids {
		av, aok := a[id]
		bv, bok := b[id]
		switch {
		case aok && !bok:
			changes = append(changes, Change{RowID: id, Kind: "deleted", Before: av})
		case !aok && bok:
			changes = append(changes, Change{RowID: id, Kind: "added", After: bv})
		case aok && bok && !reflect.DeepEqual(av, bv):
			changes = append(changes, Change{RowID: id, Kind: "modified", Before: av, After: bv})
		}
	}
	return changes, nil
}
