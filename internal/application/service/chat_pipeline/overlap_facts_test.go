package chatpipeline

import (
	"strconv"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestMergeKeepsDistinctFacts(t *testing.T) {
	// With enough boilerplate a single differing number falls below the
	// shorter-only token threshold even when both numbers survive tokenization.
	var template strings.Builder
	for i := range 55 {
		template.WriteString(" clause" + strconv.Itoa(i))
	}
	for _, tt := range []struct {
		name, a, b string
	}{
		{"single digit in Chinese", "商品签收后支持3天无理由退货。", "商品签收后支持7天无理由退货。"},
		{"single digit in English", "Free returns within 3 days", "Free returns within 7 days"},
		{"reversed payment", "甲方应当向乙方支付合同约定的服务费用。", "乙方应当向甲方支付合同约定的服务费用。"},
		{"reversed roles", "The buyer pays the seller", "The seller pays the buyer"},
		{"swapped limits", "Standard 14 days, premium 30 days", "Standard 30 days, premium 14 days"},
		{"number inside a longer number", "Warranty: 3", "Warranty: 30"},
		{"partial number in longer clause", "Warranty: 3", "Warranty: 30 days, exchanges within 7 days"},
		{"partial number at the start", "3 days to return", "Allow 13 days to return"},
		{"number also appears elsewhere", "Warranty: 3", "Warranty: 30 days, exchanges within 3 days"},
		{"word-level negation", "Returns are permitted", "Returns are not permitted"},
		{"negated substring", "支持退款", "不支持退款"},
		{"spaced minus", "Temperature limit is - 3", "Temperature limit is 3"},
		{"spaced percent", "Rate is 5 %", "Rate is 5"},
		{"different signs", "Temperature limit is -3", "Temperature limit is 3"},
		{"different rates in long forms", template.String() + " rate 12.5%", template.String() + " rate 12.7%"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, pair := range [][2]string{{tt.a, tt.b}, {tt.b, tt.a}} {
				// Separate documents rule out neighbor expansion and sequential merging.
				chat := &types.ChatManage{}
				chat.RerankResult = []*types.SearchResult{
					{ID: "a", KnowledgeID: "doc-a", ChunkType: "text", Content: pair[0], Score: 0.95},
					{ID: "b", KnowledgeID: "doc-b", ChunkType: "text", Content: pair[1], Score: 0.8},
				}
				plugin := &PluginMerge{}
				err := plugin.OnEvent(t.Context(), types.CHUNK_MERGE, chat, func() *PluginError { return nil })
				if err != nil {
					t.Fatal(err)
				}
				assertResultIDs(t, chat.MergeResult, "a", "b")
			}
		})
	}
}

func TestRemovePartialOverlapsStillCollapsesCoveredFacts(t *testing.T) {
	for _, tt := range []struct {
		name, a, b string
	}{
		{"formatting", "Free returns within 7 days", "  FREE   returns within 7 days  "},
		{"same limit with punctuation", "Returns within 7 days : free", "Returns within 7 days — free"},
		{"whole number after a partial match", "Warranty: 3", "Warranty: 30, or warranty: 3"},
		{"covered clause", "Returns within 7 days", "Policy: returns within 7 days and exchanges within 30 days"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := removePartialOverlaps(t.Context(), []*types.SearchResult{
				{ID: "a", Content: tt.a, Score: 0.8},
				{ID: "b", Content: tt.b, Score: 0.95},
			})
			assertResultIDs(t, got, "b")
		})
	}
}
