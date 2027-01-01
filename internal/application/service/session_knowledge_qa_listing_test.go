package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/assert"
)

type listingKnowledgeService struct {
	interfaces.KnowledgeService
	byKB map[string][]*types.Knowledge
}

func (s *listingKnowledgeService) ListKnowledgeByKnowledgeBaseID(
	_ context.Context,
	kbID string,
) ([]*types.Knowledge, error) {
	return s.byKB[kbID], nil
}

func TestBuildKBDocumentListingEnforcesActiveScope(t *testing.T) {
	svc := &sessionService{
		knowledgeService: &listingKnowledgeService{
			byKB: map[string][]*types.Knowledge{
				"kb-1": {
					{
						ID:              "doc-1",
						KnowledgeBaseID: "kb-1",
						Title:           "Alpha Guide",
						FileType:        "pdf",
						EnableStatus:    "enabled",
					},
					{
						ID:              "doc-2",
						KnowledgeBaseID: "kb-1",
						Title:           "Beta Guide",
						FileType:        "md",
						EnableStatus:    "enabled",
					},
					{
						ID:              "doc-3",
						KnowledgeBaseID: "kb-1",
						Title:           "Disabled Doc",
						FileType:        "txt",
						EnableStatus:    "disabled",
					},
				},
				"kb-2": {
					{
						ID:              "doc-4",
						KnowledgeBaseID: "kb-2",
						Title:           "Other KB Guide",
						FileType:        "pdf",
						EnableStatus:    "enabled",
					},
				},
			},
		},
	}

	t.Run("narrowed single document target lists only that document", func(t *testing.T) {
		cm := &types.ChatManage{
			PipelineRequest: types.PipelineRequest{
				KnowledgeBaseIDs: []string{"kb-1", "kb-2"},
				SearchTargets: types.SearchTargets{
					{
						Type:            types.SearchTargetTypeKnowledge,
						KnowledgeBaseID: "kb-1",
						KnowledgeIDs:    []string{"doc-2"},
					},
				},
			},
		}

		listing := svc.buildKBDocumentListing(context.Background(), cm)
		assert.Contains(t, listing, "Beta Guide")
		assert.NotContains(t, listing, "Alpha Guide")
		assert.NotContains(t, listing, "Other KB Guide")
		assert.NotContains(t, listing, "Disabled Doc")
	})

	t.Run("empty document scope lists nothing even with raw KnowledgeBaseIDs", func(t *testing.T) {
		cm := &types.ChatManage{
			PipelineRequest: types.PipelineRequest{
				KnowledgeBaseIDs: []string{"kb-1"},
				SearchTargets: types.SearchTargets{
					{
						Type:            types.SearchTargetTypeKnowledge,
						KnowledgeBaseID: "kb-1",
						ScopeTagIDs:     []string{"tag-none"},
					},
				},
			},
		}

		listing := svc.buildKBDocumentListing(context.Background(), cm)
		assert.Empty(t, listing)
	})

	t.Run("full KB target lists all enabled documents in that KB", func(t *testing.T) {
		cm := &types.ChatManage{
			PipelineRequest: types.PipelineRequest{
				SearchTargets: types.SearchTargets{
					{
						Type:            types.SearchTargetTypeKnowledgeBase,
						KnowledgeBaseID: "kb-1",
					},
				},
			},
		}

		listing := svc.buildKBDocumentListing(context.Background(), cm)
		assert.Contains(t, listing, "Alpha Guide")
		assert.Contains(t, listing, "Beta Guide")
		assert.NotContains(t, listing, "Disabled Doc")
		assert.NotContains(t, listing, "Other KB Guide")
	})

	t.Run("legacy caller without search targets falls back to KnowledgeBaseIDs", func(t *testing.T) {
		cm := &types.ChatManage{
			PipelineRequest: types.PipelineRequest{
				KnowledgeBaseIDs: []string{"kb-2"},
			},
		}

		listing := svc.buildKBDocumentListing(context.Background(), cm)
		assert.Contains(t, listing, "Other KB Guide")
	})
}
