package service

import (
	"fmt"
	"testing"

	chatpipeline "github.com/Tencent/WeKnora/internal/application/service/chat_pipeline"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestKnowledgeSearchFAQCut(t *testing.T) {
	const question = "How do refunds work?"
	for _, tc := range []struct {
		name         string
		docs, hybrid bool
		keep         bool
		query        string
		k            int
		wantRank     int
		wantScore    float64
	}{
		{"faq alone", false, false, false, question, 10, 1, 1},
		{"vector only", true, false, false, question, 10, 1, 1},
		{"mixed", true, true, false, question, 12, 11, 0.7},
		{"mixed truncated", true, true, false, question, 10, 0, 0.7},
		{"protect exact", true, true, true, "  " + question, 10, 10, 0.7},
		{"one slot", true, true, true, question, 1, 1, 0.7},
		{"already retained", true, true, true, question, 12, 11, 0.7},
		{"different question", true, true, true, "How do refunds work", 10, 0, 0.7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			vectors := []*types.IndexWithScore{{ChunkID: "faq", Score: 1}}
			var keywords [][]*types.IndexWithScore
			if tc.docs {
				var docs []*types.IndexWithScore
				for i := 1; i <= 10; i++ {
					id := fmt.Sprintf("doc-%02d", i)
					vectors = append(vectors, &types.IndexWithScore{ChunkID: id, Score: 1 - float64(i)/100})
					docs = append(docs, &types.IndexWithScore{ChunkID: id, Score: float64(11 - i)})
				}
				if tc.hybrid {
					keywords = append(keywords, docs)
				}
			}
			hits := fuseOrDeduplicate(ctx, [][]*types.IndexWithScore{vectors}, keywords, nil)
			cm := &types.ChatManage{}
			cm.Query = tc.query
			cm.RewriteQuery = tc.query
			disabled := false
			applyKnowledgeSearchOverrides(cm, &types.KnowledgeSearchOptions{
				KeepExactFAQ: tc.keep, MatchCount: tc.k,
				Rerank: &types.RerankOptions{Enabled: &disabled},
			})
			for _, h := range hits {
				r := &types.SearchResult{
					ID: h.ChunkID, KnowledgeID: h.ChunkID, Content: h.ChunkID, Score: h.Score,
					ChunkType: string(types.ChunkTypeText),
				}
				if h.ChunkID == "faq" {
					require.InDelta(t, tc.wantScore, h.Score, 1e-9)
					r.ChunkType = string(types.ChunkTypeFAQ)
					r.Content = question
					r.ChunkMetadata = types.JSON(`{"standard_question":"How do refunds work?"}`)
				}
				cm.SearchResult = append(cm.SearchResult, r)
			}
			next := func() *chatpipeline.PluginError { return nil }
			require.Nil(t, (&chatpipeline.PluginRerank{}).OnEvent(ctx, types.CHUNK_RERANK, cm, next))
			require.Nil(t, (&chatpipeline.PluginMerge{}).OnEvent(ctx, types.CHUNK_MERGE, cm, next))
			require.Nil(t, (&chatpipeline.PluginFilterTopK{}).OnEvent(ctx, types.FILTER_TOP_K, cm, next))
			require.Len(t, cm.MergeResult, min(tc.k, len(hits)))
			rank := 0
			for i, r := range cm.MergeResult {
				if r.ID == "faq" {
					rank = i + 1
					require.InDelta(t, tc.wantScore, r.Score, 1e-9)
				} else if tc.hybrid {
					require.Equal(t, fmt.Sprintf("doc-%02d", i+1), r.ID)
				}
			}
			require.Equal(t, tc.wantRank, rank)
		})
	}
}
