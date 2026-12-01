package service

import (
	"context"
	"errors"
	"sort"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/searchutil"
	"github.com/Tencent/WeKnora/internal/types"
)

type exactSearchFanoutBypassKey struct{}

// Each recovered file is searched through the ordinary pipeline with its own
// proof. Combining results never combines those proofs into a KB-wide grant.
// Unreceipted healthy documents retain the ordinary pipeline and source gate.
func (s *knowledgeBaseService) exactRecoveryHybridSearch(
	ctx context.Context, kbID string, params types.SearchParams,
) (bool, []*types.SearchResult, error) {
	if ordinaryLocalSourceRead(ctx) {
		return false, nil, nil
	}
	_, _, _, _, alreadyExact := types.ExactPublishedDocumentIdentity(ctx)
	if !alreadyExact && s.personalRecovery != nil && len(params.KnowledgeBaseIDs) > 1 &&
		ctx.Value(exactSearchFanoutBypassKey{}) == nil {
		return s.exactPublishedMultiKBSearch(ctx, params)
	}
	if s.personalRecovery == nil || len(params.KnowledgeIDs) == 1 ||
		ctx.Value(exactSearchFanoutBypassKey{}) != nil {
		return false, nil, nil
	}
	if _, _, _, _, exact := types.ExactPublishedDocumentIdentity(ctx); exact {
		return false, nil, nil
	}
	if len(params.KnowledgeBaseIDs) != 0 &&
		(len(params.KnowledgeBaseIDs) != 1 || params.KnowledgeBaseIDs[0] != kbID) {
		return false, nil, nil // Multi-KB requests keep their existing strict path.
	}
	p := s.personalRecovery
	var live int64
	if err := p.liveExactSearchReceipts(ctx, []string{kbID}, params.KnowledgeIDs).Count(&live).Error; err != nil {
		return true, nil, err
	}
	if live == 0 {
		return false, nil, nil
	}
	// Do not enumerate another user's private KB or its receipt metadata.
	kb, err := p.loadAuthorizationKB(ctx, kbID)
	if err != nil {
		return true, nil, err
	}
	if _, err = p.checkExactPublishedViewer(ctx, types.PersonalExactReceipt{
		TenantID: kb.TenantID, KnowledgeBaseID: kb.ID,
	}); err != nil {
		return true, nil, err
	}
	grant, err := access.ResolveKB(ctx, access.KBRequest{Caller: types.CallerFromContext(ctx)},
		kb, types.OrgRoleViewer, p.shares, nil)
	if err != nil {
		return true, nil, err
	}
	read := types.WithExecutionTenant(grant.Context(ctx), kb.TenantID)
	query := p.liveExactSearchReceipts(read, []string{kbID}, params.KnowledgeIDs)
	var ids []string
	if err := query.Order("receipts.id").Limit(257).Pluck("receipts.scope_id", &ids).Error; err != nil {
		return true, nil, err
	}
	if len(ids) == 0 {
		return false, nil, nil
	}
	if len(ids) > 256 {
		return true, nil, errors.New("exact_document_search_scope_requires_narrowing")
	}
	params.MatchCount = normalizedMatchCount(params.MatchCount)
	ordinary := context.WithValue(ctx, exactSearchFanoutBypassKey{}, true)
	var combined []*types.SearchResult
	// Never submit the receipted documents to an unscoped ordinary search and
	// hope to filter them afterwards. Only independent local upload IDs enter it.
	var ordinaryIDs []string
	ordinaryQuery := p.service.db.WithContext(read).
		Table("knowledges").
		Where("knowledge_base_id=? AND tenant_id=? AND deleted_at IS NULL AND id NOT IN ? AND channel IN ?",
			kbID, kb.TenantID, ids, []string{"web", "api", "manual", ""})
	if len(params.KnowledgeIDs) > 0 {
		ordinaryQuery = ordinaryQuery.Where("id IN ?", params.KnowledgeIDs)
	}
	if err := ordinaryQuery.Limit(4097).Pluck("id", &ordinaryIDs).Error; err != nil {
		return true, nil, err
	}
	if len(ordinaryIDs) > 4096 {
		return true, nil, errors.New("exact_document_search_scope_requires_narrowing")
	}
	if len(ordinaryIDs) > 0 && (s.documentACL == nil || !s.documentACL.enabled) {
		target := params
		target.KnowledgeIDs = ordinaryIDs
		results, err := s.HybridSearch(ordinary, kbID, target)
		if err != nil {
			return true, nil, err
		}
		combined = append(combined, results...)
	}
	verified := make(map[string]context.Context)
	for _, id := range ids {
		scope, err := p.exactPublishedReadContext(ctx, id)
		if err != nil {
			if errors.Is(err, errPersonalExactDocument) {
				continue // An invalid file must not authorize or block other files.
			}
			return true, nil, err
		}
		target := params
		target.KnowledgeIDs = []string{id}
		results, err := s.HybridSearch(scope, kbID, target)
		if err != nil {
			return true, nil, err
		}
		verified[id] = scope
		combined = append(combined, results...)
	}
	// Revalidate every released recovered document after the complete fan-out.
	// Any revocation during another document's query discards the response.
	for _, scope := range verified {
		if _, err := types.CheckExactPublishedDocumentRead(scope); err != nil {
			return true, nil, err
		}
	}
	return true, mergeExactPublishedSearchResultsSelected(combined, params.MatchCount, searchSelection(params)), nil
}

func mergeExactPublishedSearchResultsSelected(
	combined []*types.SearchResult, limit int, selection searchResultSelection,
) []*types.SearchResult {
	limit = normalizedMatchCount(limit)
	sort.SliceStable(combined, func(i, j int) bool { return combined[i].Score > combined[j].Score })
	if selection == aggregateParentSlots {
		combined = searchutil.CollapseParentSlots(combined)
	} else if selection == diverseParentCandidates {
		combined = searchutil.DiversifyParentCandidates(combined)
	}
	out := make([]*types.SearchResult, 0, min(len(combined), limit))
	seen := make(map[string]bool)
	for _, result := range combined {
		if seen[result.ID] {
			continue
		}
		seen[result.ID] = true
		out = append(out, result)
		if len(out) == limit {
			break
		}
	}
	return out
}

func (s *knowledgeBaseService) exactPublishedMultiKBSearch(
	ctx context.Context,
	params types.SearchParams,
) (bool, []*types.SearchResult, error) {
	p := s.personalRecovery
	var count int64
	if err := p.liveExactSearchReceipts(ctx, params.KnowledgeBaseIDs, params.KnowledgeIDs).
		Count(&count).Error; err != nil {
		return true, nil, err
	}
	if count == 0 {
		return false, nil, nil
	}
	if len(params.KnowledgeBaseIDs) > 64 {
		return true, nil, errors.New("exact_document_search_scope_requires_narrowing")
	}
	var combined []*types.SearchResult
	seen := make(map[string]bool)
	for _, kbID := range params.KnowledgeBaseIDs {
		if seen[kbID] {
			continue
		}
		seen[kbID] = true
		kb, err := p.loadAuthorizationKB(ctx, kbID)
		if err != nil {
			return true, nil, err
		}
		if _, err = p.checkExactPublishedViewer(ctx, types.PersonalExactReceipt{
			TenantID: kb.TenantID, KnowledgeBaseID: kb.ID,
		}); err != nil {
			return true, nil, err
		}
		target := params
		target.KnowledgeBaseIDs = []string{kbID}
		if len(params.KnowledgeIDs) > 0 {
			var ids []string
			if err := p.service.db.WithContext(ctx).Table("knowledges").
				Where("knowledge_base_id=? AND id IN ? AND deleted_at IS NULL", kbID, params.KnowledgeIDs).
				Pluck("id", &ids).Error; err != nil {
				return true, nil, err
			}
			if len(ids) == 0 {
				continue
			}
			target.KnowledgeIDs = ids
		}
		rows, err := s.HybridSearch(ctx, kbID, target)
		if errors.Is(err, errPersonalExactDocument) {
			continue
		}
		if err != nil {
			return true, nil, err
		}
		combined = append(combined, rows...)
	}
	// Every KB and each released publication is checked again after fan-out.
	for kbID := range seen {
		kb, err := p.loadAuthorizationKB(ctx, kbID)
		if err != nil {
			return true, nil, err
		}
		if _, err = p.checkExactPublishedViewer(ctx, types.PersonalExactReceipt{
			TenantID: kb.TenantID, KnowledgeBaseID: kb.ID,
		}); err != nil {
			return true, nil, err
		}
	}
	checked := make(map[string]bool)
	for _, row := range combined {
		if checked[row.KnowledgeID] {
			continue
		}
		checked[row.KnowledgeID] = true
		var receipts int64
		if err := p.service.db.WithContext(ctx).Table("task_pending_ops").
			Where("scope=? AND scope_id=?", types.PersonalExactReceiptScope, row.KnowledgeID).
			Count(&receipts).Error; err != nil {
			return true, nil, err
		}
		if receipts > 0 {
			if _, err := p.exactPublishedReadContext(ctx, row.KnowledgeID); err != nil {
				return true, nil, err
			}
		}
	}
	return true, mergeExactPublishedSearchResultsSelected(combined, params.MatchCount, searchSelection(params)), nil
}
