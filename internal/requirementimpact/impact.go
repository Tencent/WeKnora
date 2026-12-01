// Package requirementimpact computes configuration changes and their known impacts.
// Callers must supply complete, authorized snapshots and relation sets.
package requirementimpact

import (
	"fmt"
	"reflect"
	"sort"
)

type Row struct {
	ID     string
	Values map[string]any
}
type Snapshot struct {
	Table    string
	Rows     []Row
	Complete bool
}
type Rule struct {
	ID, Field, Feature, Source string
	RowID                      *string
	Tests                      []string
	SourceKnowledgeID          string `json:",omitempty"`
}
type Change struct {
	Field, RowID, Kind string
	Before, After      any
}
type Match struct {
	Rule    Rule
	Version string
}
type Impact struct {
	Change      Change
	Matches     []Match
	NeedsReview bool
}
type Report struct {
	Changes     []Impact
	NeedsReview bool
}

// Compare identifies row and field changes. A failed or partial read must not
// be supplied as complete, since doing so would turn missing data into deletions.
func Compare(before, after Snapshot) ([]Change, error) {
	if !before.Complete || !after.Complete || before.Table == "" || before.Table != after.Table {
		return nil, fmt.Errorf("snapshots must be complete and belong to the same named table")
	}
	index := func(rows []Row) (map[string]Row, error) {
		m := make(map[string]Row, len(rows))
		for _, r := range rows {
			if r.ID == "" {
				return nil, fmt.Errorf("empty row ID")
			}
			if _, ok := m[r.ID]; ok {
				return nil, fmt.Errorf("duplicate row ID %q", r.ID)
			}
			m[r.ID] = r
		}
		return m, nil
	}
	a, err := index(before.Rows)
	if err != nil {
		return nil, err
	}
	b, err := index(after.Rows)
	if err != nil {
		return nil, err
	}
	ids := map[string]bool{}
	for id := range a {
		ids[id] = true
	}
	for id := range b {
		ids[id] = true
	}
	var changes []Change
	for id := range ids {
		fields := map[string]bool{}
		for k := range a[id].Values {
			fields[k] = true
		}
		for k := range b[id].Values {
			fields[k] = true
		}
		for k := range fields {
			av, aok := a[id].Values[k]
			bv, bok := b[id].Values[k]
			if aok && bok && reflect.DeepEqual(av, bv) {
				continue
			}
			kind := "modified"
			if !aok {
				kind = "added"
			}
			if !bok {
				kind = "deleted"
			}
			changes = append(changes, Change{Field: before.Table + "." + k, RowID: id, Kind: kind, Before: av, After: bv})
		}
	}
	sort.Slice(changes, func(i, j int) bool {
		if changes[i].RowID != changes[j].RowID {
			return changes[i].RowID < changes[j].RowID
		}
		return changes[i].Field < changes[j].Field
	})
	return changes, nil
}

// Analyze performs an exhaustive scan of both versioned rule sets. Complete
// must indicate the caller has verified visibility and completeness of both.
func Analyze(changes []Change, oldRules, newRules []Rule, complete bool) Report {
	report := Report{NeedsReview: !complete}
	for _, change := range changes {
		impact := Impact{Change: change}
		for _, set := range []struct {
			version string
			rules   []Rule
		}{{"before", oldRules}, {"after", newRules}} {
			for _, r := range set.rules {
				if r.Field != change.Field || (r.RowID != nil && *r.RowID != change.RowID) {
					continue
				}
				impact.Matches = append(impact.Matches, Match{Rule: r, Version: set.version})
				if r.ID == "" || r.Feature == "" || r.Source == "" || len(r.Tests) == 0 {
					impact.NeedsReview = true
				}
				for _, t := range r.Tests {
					if t == "" {
						impact.NeedsReview = true
					}
				}
			}
		}
		if len(impact.Matches) == 0 || !complete {
			impact.NeedsReview = true
		}
		report.NeedsReview = report.NeedsReview || impact.NeedsReview
		report.Changes = append(report.Changes, impact)
	}
	return report
}
