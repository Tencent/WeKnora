package requirementimpact

import (
	"maps"
	"slices"
)

// RegressionScope keeps version-specific evidence separate from the unique work list.
type RegressionScope struct {
	Report
	Features []string
	Tests    []string
}

// BuildScope accepts only authorized snapshots. relationsComplete must be false
// when the caller cannot establish coverage of both versions.
func BuildScope(before, after Snapshot, oldRules, newRules []Rule, relationsComplete bool) (RegressionScope, error) {
	changes, err := Compare(before, after)
	if err != nil {
		return RegressionScope{}, err
	}
	r := Analyze(changes, oldRules, newRules, relationsComplete)
	features, tests := map[string]bool{}, map[string]bool{}
	for _, c := range r.Changes {
		for _, m := range c.Matches {
			if m.Rule.Feature != "" {
				features[m.Rule.Feature] = true
			}
			for _, t := range m.Rule.Tests {
				if t != "" {
					tests[t] = true
				}
			}
		}
	}
	return RegressionScope{Report: r, Features: slices.Sorted(maps.Keys(features)), Tests: slices.Sorted(maps.Keys(tests))}, nil
}
