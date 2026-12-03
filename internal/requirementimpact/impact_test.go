package requirementimpact

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"
)

func TestActivityGate(t *testing.T) {
	data, err := os.ReadFile("../../docs/reference/requirement-config-v1/activity-gate.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Table         string
		Before, After []map[string]any
		Rules         []struct {
			ID, Field, Feature, Source string
			Row                        *string
			Tests                      []string
		}
	}
	if err = json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	snapshot := func(rows []map[string]any) Snapshot {
		s := Snapshot{Table: f.Table, Complete: true}
		for _, r := range rows {
			id := r["id"].(string)
			delete(r, "id")
			s.Rows = append(s.Rows, Row{ID: id, Values: r})
		}
		return s
	}
	before, after := snapshot(f.Before), snapshot(f.After)
	var rules []Rule
	for _, r := range f.Rules {
		rules = append(rules, Rule{ID: r.ID, Field: r.Field, RowID: r.Row, Feature: r.Feature, Source: r.Source, Tests: r.Tests})
	}
	changes, err := Compare(before, after)
	if err != nil || len(changes) != 1 || changes[0].RowID != "A" || changes[0].Before != float64(10) || changes[0].After != float64(15) {
		t.Fatalf("changes=%+v err=%v", changes, err)
	}
	report := Analyze(changes, rules, rules, true)
	if report.NeedsReview || len(report.Changes[0].Matches) != 4 {
		t.Fatalf("report=%+v", report)
	}
	rules[1].Tests = nil
	report = Analyze(changes, rules, rules, true)
	if !report.NeedsReview || len(report.Changes[0].Matches) != 4 {
		t.Fatalf("missing tests: %+v", report)
	}
	unchanged, err := Compare(before, before)
	if err != nil || len(unchanged) != 0 {
		t.Fatalf("unchanged: %+v %v", unchanged, err)
	}
}
func TestSafety(t *testing.T) {
	s := Snapshot{Table: "t", Complete: true, Rows: []Row{{ID: "1", Values: map[string]any{"v": 1}}}}
	partial := s
	partial.Complete = false
	if _, err := Compare(s, partial); err == nil {
		t.Fatal("partial snapshot accepted")
	}
	duplicate := s
	duplicate.Rows = append(duplicate.Rows, duplicate.Rows[0])
	if _, err := Compare(s, duplicate); err == nil {
		t.Fatal("duplicate accepted")
	}
	c := []Change{{Field: "t.v", RowID: "1"}}
	if !Analyze(c, nil, nil, true).NeedsReview || !Analyze(c, []Rule{{ID: "r", Field: "t.v", Feature: "f", Source: "s", Tests: []string{"test"}}}, nil, false).NeedsReview {
		t.Fatal("incomplete impact reported complete")
	}
}

func TestRemovedRuleAndNoTopK(t *testing.T) {
	c := []Change{{Field: "activity.min_level", RowID: "A", Kind: "deleted"}}
	rules := make([]Rule, 150)
	for i := range rules {
		rules[i] = Rule{ID: fmt.Sprint(i), Field: c[0].Field, Feature: "feature", Source: "source", Tests: []string{"test"}}
	}
	report := Analyze(c, rules, nil, true)
	if report.NeedsReview || len(report.Changes[0].Matches) != 150 {
		t.Fatalf("lost old references: %+v", report)
	}
}
