package service

import (
	"context"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// listingKnowledgeService serves canned knowledge lists for
// buildKBDocumentListing tests.
type listingKnowledgeService struct {
	interfaces.KnowledgeService
	byKB map[string][]*types.Knowledge
}

func (k *listingKnowledgeService) ListKnowledgeByKnowledgeBaseID(
	_ context.Context, kbID string,
) ([]*types.Knowledge, error) {
	return k.byKB[kbID], nil
}

func enabledKnowledge(id string) *types.Knowledge {
	return &types.Knowledge{ID: id, KnowledgeBaseID: "kb-1", EnableStatus: "enabled", Title: "doc " + id}
}

func TestBuildKBDocumentListingFollowsDocumentScope(t *testing.T) {
	svc := &sessionService{knowledgeService: &listingKnowledgeService{byKB: map[string][]*types.Knowledge{
		"kb-1": {
			enabledKnowledge("doc-1"),
			enabledKnowledge("doc-2"),
		},
	}}}
	cm := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			SearchTargets: types.SearchTargets{
				{
					Type:            types.SearchTargetTypeKnowledge,
					KnowledgeBaseID: "kb-1",
					KnowledgeIDs:    []string{"doc-2"},
				},
			},
			KnowledgeBaseIDs: []string{"kb-1"},
		},
	}
	got := svc.buildKBDocumentListing(context.Background(), cm)
	if got == "" {
		t.Fatal("listing must not be empty for an in-scope document")
	}
	if containsLine(got, "doc-1") {
		t.Fatalf("out-of-scope document must not be listed, got:\n%s", got)
	}
	if !containsLine(got, "doc-2") {
		t.Fatalf("selected document must be listed, got:\n%s", got)
	}
}

func TestBuildKBDocumentListingFullKBListsEverything(t *testing.T) {
	svc := &sessionService{knowledgeService: &listingKnowledgeService{byKB: map[string][]*types.Knowledge{
		"kb-1": {
			enabledKnowledge("doc-1"),
			enabledKnowledge("doc-2"),
		},
	}}}
	cm := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			SearchTargets: types.SearchTargets{
				{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1"},
			},
		},
	}
	got := svc.buildKBDocumentListing(context.Background(), cm)
	if !containsLine(got, "doc-1") || !containsLine(got, "doc-2") {
		t.Fatalf("whole-KB scope must list every enabled document, got:\n%s", got)
	}
}

func TestBuildKBDocumentListingWithoutTargetsFallsBackToRawKBList(t *testing.T) {
	svc := &sessionService{knowledgeService: &listingKnowledgeService{byKB: map[string][]*types.Knowledge{
		"kb-1": {enabledKnowledge("doc-1")},
	}}}
	cm := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			KnowledgeBaseIDs: []string{"kb-1"},
		},
	}
	got := svc.buildKBDocumentListing(context.Background(), cm)
	if !containsLine(got, "doc-1") {
		t.Fatalf("legacy whole-KB listing must be kept without search targets, got:\n%s", got)
	}
}

func TestBuildKBDocumentListingIgnoresKBTargetsExclude(t *testing.T) {
	// kb-1 appears in KnowledgeBaseIDs but is not covered by any search
	// target, so its documents must not be advertised to the model.
	svc := &sessionService{knowledgeService: &listingKnowledgeService{byKB: map[string][]*types.Knowledge{
		"kb-1": {enabledKnowledge("doc-1")},
	}}}
	cm := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			SearchTargets: types.SearchTargets{
				{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-2"},
			},
			KnowledgeBaseIDs: []string{"kb-1", "kb-2"},
		},
	}
	got := svc.buildKBDocumentListing(context.Background(), cm)
	if containsLine(got, "doc-1") {
		t.Fatalf("KB excluded by the search targets must not be listed, got:\n%s", got)
	}
}

func TestBuildKBDocumentListingTagScopeResolvesEmptyListsNothing(t *testing.T) {
	// kb-1 is the only selected KB and its tag scope resolved to no
	// documents, so the only search target is the empty document marker.
	// The listing must be empty instead of falling back to the whole KB.
	svc := &sessionService{knowledgeService: &listingKnowledgeService{byKB: map[string][]*types.Knowledge{
		"kb-1": {enabledKnowledge("doc-1")},
	}}}
	cm := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			SearchTargets: types.SearchTargets{
				{
					Type:            types.SearchTargetTypeKnowledge,
					KnowledgeBaseID: "kb-1",
					ScopeTagIDs:     []string{"tag-a"},
				},
			},
			KnowledgeBaseIDs: []string{"kb-1"},
		},
	}
	if got := svc.buildKBDocumentListing(context.Background(), cm); got != "" {
		t.Fatalf("a KB whose tag scope resolves to no documents must not be listed, got:\n%s", got)
	}
}

func TestBuildKBDocumentListingTaggedFAQDocTargetListsNothing(t *testing.T) {
	// FAQ base with an explicit document plus a chunk-level tag scope: no
	// document of that base may be listed, not even the selected one.
	svc := &sessionService{knowledgeService: &listingKnowledgeService{byKB: map[string][]*types.Knowledge{
		"kb-faq": {enabledKnowledge("doc-faq")},
	}}}
	cm := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			SearchTargets: types.SearchTargets{
				{
					Type:            types.SearchTargetTypeKnowledge,
					KnowledgeBaseID: "kb-faq",
					KnowledgeIDs:    []string{"doc-faq"},
					TagIDs:          []string{"tag-1"},
				},
			},
			KnowledgeBaseIDs: []string{"kb-faq"},
		},
	}
	if got := svc.buildKBDocumentListing(context.Background(), cm); got != "" {
		t.Fatalf("a tagged FAQ doc target must not list documents, got:\n%s", got)
	}
}

func TestBuildKBDocumentListingEmptyTagMarkerWithOtherFullKB(t *testing.T) {
	// kb-1's tag scope resolved to nothing while kb-2 is a whole-KB target:
	// kb-1 lists nothing, kb-2 lists its documents.
	svc := &sessionService{knowledgeService: &listingKnowledgeService{byKB: map[string][]*types.Knowledge{
		"kb-1": {enabledKnowledge("doc-1")},
		"kb-2": {enabledKnowledge("doc-2")},
	}}}
	cm := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			SearchTargets: types.SearchTargets{
				{
					Type:            types.SearchTargetTypeKnowledge,
					KnowledgeBaseID: "kb-1",
					ScopeTagIDs:     []string{"tag-a"},
				},
				{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-2"},
			},
			KnowledgeBaseIDs: []string{"kb-1", "kb-2"},
		},
	}
	got := svc.buildKBDocumentListing(context.Background(), cm)
	if containsLine(got, "doc-1") {
		t.Fatalf("the KB whose tag scope resolves to nothing must not be listed, got:\n%s", got)
	}
	if !containsLine(got, "doc-2") {
		t.Fatalf("the whole-KB target's documents must still be listed, got:\n%s", got)
	}
}

func containsLine(s, substr string) bool {
	return strings.Contains(s, substr)
}
