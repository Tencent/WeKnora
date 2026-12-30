package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestWikiDurablePlanDocSummaryCompaction(t *testing.T) {
	summary := strings.Repeat("文档综合摘要段落。", 8000)
	plan := wikiDurablePlan{
		Version: wikiIngestPlanVersion,
		Updates: []SlugUpdate{
			{Slug: "entity/a", KnowledgeID: "k1", DocSummary: summary},
			{Slug: "entity/b", KnowledgeID: "k1", DocSummary: summary},
			{Slug: "entity/c", KnowledgeID: "k1", DocSummary: summary},
		},
	}
	compact := compactWikiDurablePlan(plan)
	raw, err := json.Marshal(compact)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) >= 2*len(summary) {
		t.Fatalf("compacted plan too large: %d bytes", len(raw))
	}
	for _, u := range plan.Updates {
		if u.DocSummary != summary {
			t.Fatal("caller's in-memory plan was mutated")
		}
	}
	restored, err := decodeWikiDurablePlan(&types.WikiIngestPlanState{
		Plan: &types.WikiIngestPlan{Payload: raw},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range restored.Updates {
		if u.DocSummary != summary {
			t.Fatalf("DocSummary not restored for slug %s", u.Slug)
		}
	}
}
