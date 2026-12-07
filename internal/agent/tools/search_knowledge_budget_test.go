package tools

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestFormatWithinBudgetKeepsLargestRankedPrefix(t *testing.T) {
	tool := &SearchKnowledgeTool{}
	results := make([]*searchResultWithMeta, 3)
	for i, size := range []int{240, 140, 8000} {
		results[i] = &searchResultWithMeta{
			SearchResult: &types.SearchResult{
				ID: fmt.Sprintf("c%d", i), KnowledgeID: "doc", Content: strings.Repeat("文", size),
			},
			KnowledgeBaseID: "kb",
		}
	}
	ctx := WithOutputBudget(context.Background(), 2500)
	budget := OutputBudget(ctx) * 4 / 5
	firstTwo := tool.formatOutput(ctx, results[:2], []string{"kb"}, "q", SearchModeHybrid)
	if size := utf8.RuneCountInString(firstTwo.Output); size > budget {
		t.Fatalf("test fixture: the first two rows take %d runes, over budget %d", size, budget)
	}
	res, omitted := tool.formatWithinBudget(ctx, results, []string{"kb"}, "q", SearchModeHybrid)
	rows, _ := res.Data["results"].([]map[string]interface{})
	if len(rows) != 2 || omitted != 1 {
		t.Fatalf("shown=%d omitted=%d, want 2 shown and 1 omitted", len(rows), omitted)
	}
	if rows[0]["chunk_id"] != "c0" || rows[1]["chunk_id"] != "c1" {
		t.Fatalf("unexpected ranked rows: %v", rows)
	}
}

func TestDeduplicateBeforeRerankKeepsDistinctImageCaptions(t *testing.T) {
	tool := &SearchKnowledgeTool{}
	in := []*searchResultWithMeta{
		{SearchResult: &types.SearchResult{
			ID: "img-1", KnowledgeID: "d1", ChunkType: string(types.ChunkTypeImageCaption),
			Content: "same caption", Score: 0.9,
		}},
		{SearchResult: &types.SearchResult{
			ID: "img-2", KnowledgeID: "d1", ChunkType: string(types.ChunkTypeImageCaption),
			Content: "same caption", Score: 0.8,
		}},
	}
	before := tool.deduplicateResultsForRerank(in)
	if len(before) != 2 {
		t.Fatalf("before rerank = %d image hits, want 2", len(before))
	}
	after := tool.deduplicateResults(in)
	if len(after) != 1 || after[0].ID != "img-1" {
		t.Fatalf("after rerank = %d (%v), want the higher-scored caption only", len(after), after)
	}
}
