package chatpipeline

import (
	"testing"
)

func TestParseDataAnalysisPlanAcceptsWrappedJSON(t *testing.T) {
	const object = `{"needs_analysis":true,"query":{"aggregates":[{"fn":"count"}]}}`

	for _, tt := range []struct {
		name    string
		content string
	}{
		{name: "plain object", content: object},
		{name: "json fence", content: "```json\n" + object + "\n```"},
		{name: "unlabelled fence", content: "```\n" + object + "\n```"},
		{name: "uppercase language tag", content: "```JSON\n" + object + "\n```"},
		{name: "space before language tag", content: "``` json\n" + object + "\n```"},
		{name: "prose before the object", content: "Here is the plan:\n" + object},
		{name: "prose around the object", content: "Sure.\n" + object + "\nLet me know if you need anything else."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			plan, err := parseDataAnalysisPlan(tt.content)
			if err != nil {
				t.Fatalf("parseDataAnalysisPlan(%q) returned %v", tt.content, err)
			}
			if !plan.NeedsAnalysis {
				t.Errorf("needs_analysis = false, want true")
			}
			if plan.Query == nil || len(plan.Query.Aggregates) != 1 || plan.Query.Aggregates[0].Fn != "count" {
				t.Errorf("expected count, got %+v", plan.Query)
			}
		})
	}
}

func TestParseDataAnalysisPlanKeepsTheNoAnalysisAnswer(t *testing.T) {
	plan, err := parseDataAnalysisPlan("```json\n{\"needs_analysis\": false}\n```")
	if err != nil {
		t.Fatalf("parseDataAnalysisPlan returned %v", err)
	}
	if plan.NeedsAnalysis {
		t.Error("needs_analysis = true, want false")
	}
	if plan.Query != nil {
		t.Errorf("query = %+v, want empty", plan.Query)
	}
}

func TestParseDataAnalysisPlanRejectsContentWithoutJSON(t *testing.T) {
	if _, err := parseDataAnalysisPlan("I cannot answer that from this table."); err == nil {
		t.Fatal("expected an error when the response carries no JSON object")
	}
}

func TestParseDataAnalysisPlanSkipsAnExampleObjectInProse(t *testing.T) {
	// The example object is not a plan; the parser must keep looking.
	content := "For example {\"note\": \"just an example\"} — the plan is:\n" +
		"{\"needs_analysis\": true, \"query\":{\"limit\":1}}"

	plan, err := parseDataAnalysisPlan(content)
	if err != nil {
		t.Fatalf("parseDataAnalysisPlan returned %v", err)
	}
	if plan.Query == nil || plan.Query.Limit != 1 {
		t.Errorf("query = %+v, want the object that carries the plan fields", plan.Query)
	}
}

func TestParseDataAnalysisPlanKeepsAnEmptyObjectAnswer(t *testing.T) {
	plan, err := parseDataAnalysisPlan("{}")
	if err != nil {
		t.Fatalf("parseDataAnalysisPlan returned %v", err)
	}
	if plan.NeedsAnalysis || plan.Query != nil {
		t.Errorf("plan = %+v, want the zero plan an empty object expressed", plan)
	}
}

func TestParseDataAnalysisPlanIgnoresBracketProseBeforeTheObject(t *testing.T) {
	// A bracketed aside before the answer must not become the payload.
	content := "Looking at [table 1] first.\n{\"needs_analysis\": true, \"query\":{\"limit\":1}}"

	plan, err := parseDataAnalysisPlan(content)
	if err != nil {
		t.Fatalf("parseDataAnalysisPlan returned %v", err)
	}
	if plan.Query == nil || plan.Query.Limit != 1 {
		t.Errorf("query = %+v, want the object that follows the aside", plan.Query)
	}
}

func TestDataAnalysisPlanRejectsLegacySQLAndSourceOverrides(t *testing.T) {
	for _, raw := range []string{
		`{"needs_analysis":true,"sql":"SELECT 1"}`,
		`{"needs_analysis":true,"query":{"sql":"SELECT 1"}}`,
		`{"needs_analysis":true,"knowledge_id":"other","query":{"fields":["amount"]}}`,
		`{"needs_analysis":true,"query":{"fields":["amount"],"table":"other"}}`,
		`{"needs_analysis":true}`,
	} {
		if _, err := parseDataAnalysisPlan(raw); err == nil {
			t.Errorf("accepted an invalid plan: %s", raw)
		}
	}
}
