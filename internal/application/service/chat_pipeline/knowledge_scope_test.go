package chatpipeline

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestDeriveKnowledgeScopeEmptyTargetsAllowsEverything(t *testing.T) {
	scope := DeriveKnowledgeScope(nil)
	if scope.Restricted() {
		t.Fatal("empty targets must not restrict scope")
	}
	if !scope.Allows("kb-1", "doc-1") {
		t.Fatal("unrestricted scope must allow any reference")
	}
}

func TestDeriveKnowledgeScopeFullKBAllowsItsDocuments(t *testing.T) {
	scope := DeriveKnowledgeScope(types.SearchTargets{
		{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1"},
	})
	if !scope.Restricted() {
		t.Fatal("targets must restrict scope")
	}
	if !scope.Allows("kb-1", "doc-1") || !scope.Allows("kb-1", "doc-2") {
		t.Fatal("full-KB target must allow its documents")
	}
	if scope.Allows("kb-2", "doc-3") {
		t.Fatal("documents of other KBs must stay out of scope")
	}
	if scope.Allows("", "doc-1") {
		t.Fatal("unattributable references must stay out of a KB-scoped turn")
	}
}

func TestDeriveKnowledgeScopeDocSelectionOnlyAllowsSelectedDocs(t *testing.T) {
	scope := DeriveKnowledgeScope(types.SearchTargets{
		{
			Type:            types.SearchTargetTypeKnowledge,
			KnowledgeBaseID: "kb-1",
			KnowledgeIDs:    []string{"doc-2"},
		},
	})
	if !scope.Allows("kb-1", "doc-2") {
		t.Fatal("selected document must be in scope")
	}
	if scope.Allows("kb-1", "doc-1") {
		t.Fatal("unselected document of the same KB must stay out of scope")
	}
}

func TestDeriveKnowledgeScopeTaggedFAQBaseCannotWhitelistDocs(t *testing.T) {
	scope := DeriveKnowledgeScope(types.SearchTargets{
		{
			Type:            types.SearchTargetTypeKnowledgeBase,
			KnowledgeBaseID: "kb-faq",
			TagIDs:          []string{"tag-1"},
		},
	})
	if scope.Allows("kb-faq", "doc-faq") {
		t.Fatal("chunk-level tag scope cannot whitelist documents at document granularity")
	}
}

func TestDeriveKnowledgeScopeTaggedDocTargetCannotWhitelistDocs(t *testing.T) {
	// A FAQ base narrowed to explicit documents plus a chunk-level tag scope
	// produces a Knowledge target that still carries TagIDs. Chunk-level tag
	// membership cannot be verified at document granularity, so the target
	// must not whitelist its enumerated documents.
	scope := DeriveKnowledgeScope(types.SearchTargets{
		{
			Type:            types.SearchTargetTypeKnowledge,
			KnowledgeBaseID: "kb-faq",
			KnowledgeIDs:    []string{"doc-faq"},
			TagIDs:          []string{"tag-1"},
		},
	})
	if !scope.Restricted() {
		t.Fatal("a tagged document target must keep the scope restricted")
	}
	if scope.Allows("kb-faq", "doc-faq") {
		t.Fatal("chunk-level tag scope must not whitelist the enumerated document")
	}
	if scope.Allows("kb-faq", "doc-other") {
		t.Fatal("untagged documents of the same base must stay out of scope")
	}
}

func TestDeriveKnowledgeScopeEmptyDocTargetRestrictsScope(t *testing.T) {
	// A declared tag scope that resolved to no documents stays in the targets
	// as an empty Knowledge target carrying ScopeTagIDs. The scope is
	// restricted with nothing in scope, so callers must not fall back to
	// unrestricted whole-KB behavior.
	scope := DeriveKnowledgeScope(types.SearchTargets{
		{
			Type:            types.SearchTargetTypeKnowledge,
			KnowledgeBaseID: "kb-1",
			ScopeTagIDs:     []string{"tag-1"},
		},
	})
	if !scope.Restricted() {
		t.Fatal("an empty tag-resolved target must keep the scope restricted")
	}
	if scope.Allows("kb-1", "doc-1") {
		t.Fatal("nothing may be in scope when the tag scope resolves to no documents")
	}
}

func TestDeriveKnowledgeScopeMixedFullKBAndDocSelection(t *testing.T) {
	scope := DeriveKnowledgeScope(types.SearchTargets{
		{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1"},
		{Type: types.SearchTargetTypeKnowledge, KnowledgeBaseID: "kb-2", KnowledgeIDs: []string{"doc-2"}},
	})
	if !scope.Allows("kb-1", "doc-any") {
		t.Fatal("full-KB target must allow all of its documents")
	}
	if !scope.Allows("kb-2", "doc-2") {
		t.Fatal("selected document must be in scope")
	}
	if scope.Allows("kb-2", "doc-9") {
		t.Fatal("unselected document of the doc-scoped KB must stay out of scope")
	}
}

func TestFilterHistoryResultsDropsReferencesOutsideCurrentScope(t *testing.T) {
	// Turn 1 answered from doc-1 of kb-1; turn 2 narrows the scope to doc-2
	// of the same KB. The turn-1 reference is topically similar but out of
	// scope and must not enter the evidence.
	longChunk := "refund policy: customers may request a refund within seven days of delivery. " +
		"unrelated operational detail about warehouses and shipping partners."
	cm := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			SearchTargets: types.SearchTargets{
				{
					Type:                    types.SearchTargetTypeKnowledge,
					KnowledgeBaseID:         "kb-1",
					KnowledgeIDs:            []string{"doc-2"},
					DisableRecallThresholds: true,
				},
			},
		},
		PipelineState: types.PipelineState{
			RewriteQuery: "refund within seven days delivery",
			History: []*types.History{{
				KnowledgeReferences: []*types.SearchResult{
					{ID: "ref-old", Content: longChunk, Score: 0.8, KnowledgeID: "doc-1", KnowledgeBaseID: "kb-1"},
				},
			}},
		},
	}
	if got := filterHistoryResults(t.Context(), cm, nil); len(got) != 0 {
		t.Fatalf("out-of-scope history references kept = %d, want 0", len(got))
	}
}

func TestFilterHistoryResultsKeepsInScopeReferences(t *testing.T) {
	longChunk := "refund policy: customers may request a refund within seven days of delivery. " +
		"unrelated operational detail about warehouses and shipping partners. "
	cm := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			SearchTargets: types.SearchTargets{
				{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1"},
			},
		},
		PipelineState: types.PipelineState{
			RewriteQuery: "refund within seven days delivery",
			History: []*types.History{{
				KnowledgeReferences: []*types.SearchResult{
					{ID: "ref-1", Content: longChunk, Score: 0.8, KnowledgeID: "doc-1", KnowledgeBaseID: "kb-1"},
				},
			}},
		},
	}
	got := filterHistoryResults(t.Context(), cm, nil)
	if len(got) != 1 || got[0].ID != "ref-1" {
		t.Fatalf("in-scope history references kept = %v, want [ref-1]", got)
	}
}

func TestFilterHistoryResultsDropsHistoryWhenTagScopeResolvesEmpty(t *testing.T) {
	// The turn narrowed kb-1 to a tag scope that resolved to no documents,
	// which leaves the empty document target in SearchTargets. The previous
	// turn's wider kb-1 references must not re-enter the evidence.
	longChunk := "refund policy: customers may request a refund within seven days of delivery. " +
		"unrelated operational detail about warehouses and shipping partners."
	cm := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			SearchTargets: types.SearchTargets{
				{
					Type:                    types.SearchTargetTypeKnowledge,
					KnowledgeBaseID:         "kb-1",
					ScopeTagIDs:             []string{"tag-a"},
					DisableRecallThresholds: true,
				},
			},
		},
		PipelineState: types.PipelineState{
			RewriteQuery: "refund within seven days delivery",
			History: []*types.History{{
				KnowledgeReferences: []*types.SearchResult{
					{ID: "ref-old", Content: longChunk, Score: 0.8, KnowledgeID: "doc-1", KnowledgeBaseID: "kb-1"},
				},
			}},
		},
	}
	if got := filterHistoryResults(t.Context(), cm, nil); len(got) != 0 {
		t.Fatalf("history references under an empty tag scope kept = %d, want 0", len(got))
	}
}

func TestFilterHistoryResultsKeepsWebReferencesWhileWebSearchEnabled(t *testing.T) {
	// Web search results are stored in KnowledgeReferences with a page URL as
	// KnowledgeID and no knowledge base. They must stay eligible in a
	// knowledge-scoped turn while web search is still enabled.
	longChunk := "refund policy: customers may request a refund within seven days of delivery. " +
		"unrelated operational detail about warehouses and shipping partners."
	cm := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			WebSearchEnabled: true,
			SearchTargets: types.SearchTargets{
				{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1"},
			},
		},
		PipelineState: types.PipelineState{
			RewriteQuery: "refund within seven days delivery",
			History: []*types.History{{
				KnowledgeReferences: []*types.SearchResult{
					{
						ID:          "web-1",
						Content:     longChunk,
						Score:       0.8,
						KnowledgeID: "https://example.com/refund",
						ChunkType:   string(types.ChunkTypeWebSearch),
					},
					{
						ID:              "ref-old",
						Content:         longChunk,
						Score:           0.8,
						KnowledgeID:     "doc-other",
						KnowledgeBaseID: "kb-2",
					},
				},
			}},
		},
	}
	got := filterHistoryResults(t.Context(), cm, nil)
	if len(got) != 1 || got[0].ID != "web-1" {
		ids := make([]string, 0, len(got))
		for _, r := range got {
			ids = append(ids, r.ID)
		}
		t.Fatalf("history references kept = %v, want [web-1]", ids)
	}
}

func TestFilterHistoryResultsDropsWebReferencesWhenWebSearchDisabled(t *testing.T) {
	longChunk := "refund policy: customers may request a refund within seven days of delivery. " +
		"unrelated operational detail about warehouses and shipping partners."
	cm := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			WebSearchEnabled: false,
			SearchTargets: types.SearchTargets{
				{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1"},
			},
		},
		PipelineState: types.PipelineState{
			RewriteQuery: "refund within seven days delivery",
			History: []*types.History{{
				KnowledgeReferences: []*types.SearchResult{
					{
						ID:          "web-1",
						Content:     longChunk,
						Score:       0.8,
						KnowledgeID: "https://example.com/refund",
						ChunkType:   string(types.ChunkTypeWebSearch),
					},
				},
			}},
		},
	}
	if got := filterHistoryResults(t.Context(), cm, nil); len(got) != 0 {
		t.Fatalf("web history references kept with web search disabled = %d, want 0", len(got))
	}
}

func TestFilterHistoryResultsDropsHistoryForTaggedFAQDocTarget(t *testing.T) {
	// FAQ base with an explicit document plus a chunk-level tag scope: the
	// document target carries TagIDs, so it whitelists no document and the
	// reference to that very document must stay out of the evidence.
	longChunk := "refund policy: customers may request a refund within seven days of delivery. " +
		"unrelated operational detail about warehouses and shipping partners."
	cm := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			SearchTargets: types.SearchTargets{
				{
					Type:                    types.SearchTargetTypeKnowledge,
					KnowledgeBaseID:         "kb-faq",
					KnowledgeIDs:            []string{"doc-faq"},
					TagIDs:                  []string{"tag-1"},
					DisableRecallThresholds: true,
				},
			},
		},
		PipelineState: types.PipelineState{
			RewriteQuery: "refund within seven days delivery",
			History: []*types.History{{
				KnowledgeReferences: []*types.SearchResult{
					{ID: "ref-faq", Content: longChunk, Score: 0.8, KnowledgeID: "doc-faq", KnowledgeBaseID: "kb-faq"},
				},
			}},
		},
	}
	if got := filterHistoryResults(t.Context(), cm, nil); len(got) != 0 {
		t.Fatalf("history references of a tagged FAQ doc target kept = %d, want 0", len(got))
	}
}
