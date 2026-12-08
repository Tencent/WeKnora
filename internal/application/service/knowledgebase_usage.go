package service

import (
	"context"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

// recordRetrievalUsage attributes a completed retrieval to the documents it
// returned, so the knowledge owner can tell used documents from dead weight.
//
// It runs after results are final, and never fails the call: usage reporting is
// observability, and a search that already produced a correct answer must not
// break because a counter could not be written.
//
// Attribution goes to the owning workspace of each result's knowledge base,
// not to the caller. A guest searching a shared knowledge base is consuming the
// owner's document, and the owner is the one whose report has to show it.
//
// Results are grouped per owner and handed over as a whole, not one at a time:
// RecordRetrieval dedupes by document, so passing each chunk separately would
// turn one retrieval into as many requests as there were chunks.
//
// A request that fans out over several targets reaches this method once per
// target, and the same document can match more than one. types.FirstSeenInScope
// drops those repeats so one document counts one request per logical question
// rather than one per sub-query; the scope is opened by the fan-out caller, so a
// plain single-target search keeps counting every call as before.
func (s *knowledgeBaseService) recordRetrievalUsage(
	ctx context.Context, results []*types.SearchResult, count bool,
) {
	if !count || s.usageService == nil || len(results) == 0 {
		return
	}

	kbIDs := make([]string, 0, 4)
	seen := make(map[string]struct{}, 4)
	for _, r := range results {
		if r == nil || r.KnowledgeBaseID == "" {
			continue
		}
		// Claim the document under this request's scope. A document already
		// counted by an earlier sub-query is skipped here, before the owner
		// lookup, so a repeat never reaches the recorder at all.
		if !types.FirstSeenInScope(ctx, r.KnowledgeID) {
			continue
		}
		if _, ok := seen[r.KnowledgeBaseID]; ok {
			continue
		}
		seen[r.KnowledgeBaseID] = struct{}{}
		kbIDs = append(kbIDs, r.KnowledgeBaseID)
	}
	if len(kbIDs) == 0 {
		return
	}

	ownerByKB := make(map[string]uint64, len(kbIDs))
	kbs, err := s.repo.GetKnowledgeBaseByIDs(ctx, kbIDs)
	if err != nil {
		// Without the owner there is no correct bucket to write to; skip rather
		// than guess, so the report never credits the wrong workspace.
		logger.Warnf(ctx, "knowledge usage: resolve owners of %d KB(s) failed: %v", len(kbIDs), err)
		return
	}
	for _, kb := range kbs {
		if kb != nil {
			ownerByKB[kb.ID] = kb.TenantID
		}
	}

	groupByOwner := make(map[uint64][]*types.SearchResult, len(ownerByKB))
	for _, r := range results {
		if r == nil {
			continue
		}
		owner := ownerByKB[r.KnowledgeBaseID]
		if owner == 0 {
			continue
		}
		groupByOwner[owner] = append(groupByOwner[owner], r)
	}
	for owner, group := range groupByOwner {
		s.usageService.RecordRetrieval(ctx, owner, group)
	}
}
