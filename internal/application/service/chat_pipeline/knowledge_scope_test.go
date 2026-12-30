package chatpipeline

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDeriveKnowledgeScope(t *testing.T) {
	t.Run("empty targets stay unrestricted", func(t *testing.T) {
		scope := DeriveKnowledgeScope(nil)
		assert.False(t, scope.Restricted())
		assert.True(t, scope.Allows("kb-1", "doc-1"))
	})

	t.Run("full KB target allows documents in that KB only", func(t *testing.T) {
		scope := DeriveKnowledgeScope(types.SearchTargets{
			{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1"},
		})
		assert.True(t, scope.Restricted())
		assert.True(t, scope.Allows("kb-1", "doc-any"))
		assert.False(t, scope.Allows("kb-2", "doc-other"))
	})

	t.Run("knowledge target allows only listed documents", func(t *testing.T) {
		scope := DeriveKnowledgeScope(types.SearchTargets{
			{
				Type:            types.SearchTargetTypeKnowledge,
				KnowledgeBaseID: "kb-1",
				KnowledgeIDs:    []string{"doc-2"},
			},
		})
		assert.True(t, scope.Restricted())
		assert.True(t, scope.Allows("kb-1", "doc-2"))
		assert.False(t, scope.Allows("kb-1", "doc-1"))
	})

	t.Run("empty document target and chunk-tag targets allow nothing", func(t *testing.T) {
		scope := DeriveKnowledgeScope(types.SearchTargets{
			{
				Type:            types.SearchTargetTypeKnowledge,
				KnowledgeBaseID: "kb-1",
				ScopeTagIDs:     []string{"tag-empty"},
			},
			{
				Type:            types.SearchTargetTypeKnowledgeBase,
				KnowledgeBaseID: "faq-kb",
				TagIDs:          []string{"faq-tag"},
			},
			{
				Type:            types.SearchTargetTypeKnowledge,
				KnowledgeBaseID: "faq-kb",
				KnowledgeIDs:    []string{"faq-doc"},
				TagIDs:          []string{"faq-tag"},
			},
		})
		assert.True(t, scope.Restricted())
		assert.False(t, scope.Allows("kb-1", "doc-1"))
		assert.False(t, scope.Allows("faq-kb", "faq-doc"))
	})
}

func TestFilterHistoryResultsEnforcesActiveScope(t *testing.T) {
	history := []*types.History{
		{
			Query: "previous turn",
			KnowledgeReferences: types.References{
				{
					ID:              "chunk-d1",
					KnowledgeBaseID: "kb-1",
					KnowledgeID:     "doc-1",
					Content:         "vector database indexing guide and deployment steps",
					Score:           0.9,
				},
				{
					ID:              "chunk-d2",
					KnowledgeBaseID: "kb-1",
					KnowledgeID:     "doc-2",
					Content:         "vector database indexing guide for second document",
					Score:           0.85,
				},
				{
					ID:              "chunk-web",
					KnowledgeID:     "https://example.com/vector-guide",
					ChunkType:       string(types.ChunkTypeWebSearch),
					Content:         "vector database indexing guide from web search",
					Score:           0.8,
				},
			},
		},
	}

	t.Run("narrowing KB to single document drops out-of-scope doc and web when web search off", func(t *testing.T) {
		cm := &types.ChatManage{
			PipelineRequest: types.PipelineRequest{
				Query:            "vector database indexing guide",
				WebSearchEnabled: false,
				SearchTargets: types.SearchTargets{
					{
						Type:            types.SearchTargetTypeKnowledge,
						KnowledgeBaseID: "kb-1",
						KnowledgeIDs:    []string{"doc-2"},
					},
				},
			},
			PipelineState: types.PipelineState{
				History: history,
			},
		}

		got := filterHistoryResults(context.Background(), cm, nil)
		require.Len(t, got, 1)
		assert.Equal(t, "chunk-d2", got[0].ID)
	})

	t.Run("preserves web search history reference when web search remains enabled", func(t *testing.T) {
		cm := &types.ChatManage{
			PipelineRequest: types.PipelineRequest{
				Query:            "vector database indexing guide",
				WebSearchEnabled: true,
				SearchTargets: types.SearchTargets{
					{
						Type:            types.SearchTargetTypeKnowledge,
						KnowledgeBaseID: "kb-1",
						KnowledgeIDs:    []string{"doc-2"},
					},
				},
			},
			PipelineState: types.PipelineState{
				History: history,
			},
		}

		got := filterHistoryResults(context.Background(), cm, nil)
		require.Len(t, got, 2)
		ids := []string{got[0].ID, got[1].ID}
		assert.ElementsMatch(t, []string{"chunk-d2", "chunk-web"}, ids)
	})

	t.Run("empty document scope drops all knowledge history references", func(t *testing.T) {
		cm := &types.ChatManage{
			PipelineRequest: types.PipelineRequest{
				Query:            "vector database indexing guide",
				WebSearchEnabled: false,
				SearchTargets: types.SearchTargets{
					{
						Type:            types.SearchTargetTypeKnowledge,
						KnowledgeBaseID: "kb-1",
						ScopeTagIDs:     []string{"tag-empty"},
					},
				},
			},
			PipelineState: types.PipelineState{
				History: history,
			},
		}

		got := filterHistoryResults(context.Background(), cm, nil)
		assert.Empty(t, got)
	})
}
