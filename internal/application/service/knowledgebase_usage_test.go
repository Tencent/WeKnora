package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// fakeRecorder captures what the retrieval path decided to report.
type fakeRecorder struct {
	calls []fakeRecording
}

type fakeRecording struct {
	tenantID  uint64
	documents []string
}

func (f *fakeRecorder) RecordRetrieval(
	_ context.Context, tenantID uint64, results []*types.SearchResult,
) {
	ids := make([]string, 0, len(results))
	for _, r := range results {
		if r != nil {
			ids = append(ids, r.KnowledgeID)
		}
	}
	f.calls = append(f.calls, fakeRecording{tenantID: tenantID, documents: ids})
}

// TestRecordRetrievalUsageHonoursCountFlag is the guard on the whole counting
// design: a retrieval that did not opt in must not be counted, no matter which
// path issued it. Query expansion, FAQ TopK growth and the chat-history search
// all reach HybridSearch without the flag and must stay invisible.
func TestRecordRetrievalUsageHonoursCountFlag(t *testing.T) {
	rec := &fakeRecorder{}
	s := &knowledgeBaseService{
		usageService: rec,
		repo: &usageStubRepo{kbs: map[string]*types.KnowledgeBase{
			"kb": {ID: "kb", TenantID: 7},
		}},
	}
	results := []*types.SearchResult{
		{KnowledgeID: "doc-a", KnowledgeBaseID: "kb"},
		{KnowledgeID: "doc-b", KnowledgeBaseID: "kb"},
	}

	s.recordRetrievalUsage(context.Background(), results, false)
	require.Empty(t, rec.calls, "an unmarked retrieval must not be counted")

	s.recordRetrievalUsage(context.Background(), results, true)
	require.Len(t, rec.calls, 1, "one retrieval is one recording, however many chunks")
	require.Equal(t, uint64(7), rec.calls[0].tenantID,
		"hits belong to the knowledge base owner, not the caller")
	require.ElementsMatch(t, []string{"doc-a", "doc-b"}, rec.calls[0].documents)
}

// TestRecordRetrievalUsageKeepsEachKBOnItsOwner covers the shared-KB case: one
// response can span a caller's own KB and a KB owned by another workspace, and
// each document's hit must land in its own owner's report.
func TestRecordRetrievalUsageKeepsEachKBOnItsOwner(t *testing.T) {
	rec := &fakeRecorder{}
	s := &knowledgeBaseService{
		usageService: rec,
		repo: &usageStubRepo{kbs: map[string]*types.KnowledgeBase{
			"own":    {ID: "own", TenantID: 7},
			"shared": {ID: "shared", TenantID: 42},
		}},
	}
	s.recordRetrievalUsage(context.Background(), []*types.SearchResult{
		{KnowledgeID: "a", KnowledgeBaseID: "own"},
		{KnowledgeID: "b", KnowledgeBaseID: "shared"},
	}, true)
	require.Len(t, rec.calls, 2, "one recording per owning workspace")
	owners := []uint64{rec.calls[0].tenantID, rec.calls[1].tenantID}
	require.ElementsMatch(t, []uint64{7, 42}, owners)
}

// TestRecordRetrievalUsageSkipsUnresolvableResults proves an unknown owner is
// dropped rather than guessed: crediting the caller would put a hit in a
// report that has nothing to do with the document.
func TestRecordRetrievalUsageSkipsUnresolvableResults(t *testing.T) {
	rec := &fakeRecorder{}
	s := &knowledgeBaseService{
		usageService: rec,
		repo:         &usageStubRepo{kbs: map[string]*types.KnowledgeBase{"kb": {ID: "kb", TenantID: 7}}},
	}
	s.recordRetrievalUsage(context.Background(), []*types.SearchResult{
		{KnowledgeID: "orphan", KnowledgeBaseID: "missing"},
	}, true)
	require.Empty(t, rec.calls)
}

// usageStubRepo answers the batch owner lookup and nothing else. The embedded
// interface keeps every other method nil, which is safe here because the code
// under test reaches only this one.
type usageStubRepo struct {
	interfaces.KnowledgeBaseRepository
	kbs map[string]*types.KnowledgeBase
}

func (r *usageStubRepo) GetKnowledgeBaseByIDs(
	_ context.Context, ids []string,
) ([]*types.KnowledgeBase, error) {
	got := make([]*types.KnowledgeBase, 0, len(ids))
	for _, id := range ids {
		if kb, ok := r.kbs[id]; ok {
			got = append(got, kb)
		}
	}
	return got, nil
}
