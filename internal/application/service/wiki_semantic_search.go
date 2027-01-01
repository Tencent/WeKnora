package service

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"

	"github.com/Tencent/WeKnora/internal/types"
)

// SearchSemanticPages uses the same authorized vector retrieval as document search.
// Older pages can be found through their cited document chunks, so enabling it
// does not require re-embedding the Wiki or creating a second vector store.
func (s *wikiPageService) SearchSemanticPages(
	ctx context.Context, kbID, query string, limit int,
) ([]*types.WikiPage, error) {
	if limit <= 0 {
		return nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	kb, err := s.kbService.GetKnowledgeBaseByIDOnly(ctx, kbID)
	if err != nil {
		return nil, err
	}
	if kb == nil || kb.ID != kbID || !kb.IsWikiSemanticSearchEnabled() {
		return nil, nil
	}
	if !hasEmbeddingModel(kb) {
		return nil, errors.New("wiki vector index is not configured")
	}

	var config *types.RetrievalConfig
	if tenant, ok := types.TenantInfoFromContext(ctx); ok && tenant != nil {
		config = tenant.RetrievalConfig
	}
	anchors, err := s.kbService.RecallWikiAnchors(ctx, kbID, types.SearchParams{
		QueryText: query, VectorThreshold: config.GetEffectiveVectorThreshold(),
		MatchCount: min(3*min(limit, 100), 100), DisableKeywordsMatch: true,
	})
	if err != nil {
		return nil, err
	}
	return s.repo.PagesForSearchAnchors(ctx, kb.TenantID, kbID, anchors, limit)
}

// RecallWikiAnchors shares document search's permission checks, query embedding and store selection.
// A derived Wiki chunk belongs to a page and intentionally has no parent document.
func (s *knowledgeBaseService) RecallWikiAnchors(
	ctx context.Context, kbID string, params types.SearchParams,
) ([]types.WikiSearchAnchor, error) {
	candidates, err := s.hybridSearchCandidates(ctx, kbID, params)
	if err != nil || len(candidates) == 0 {
		return nil, err
	}
	var ids []string
	for _, c := range candidates {
		if c != nil && c.KnowledgeBaseID == kbID && c.ChunkID != "" {
			ids = append(ids, c.ChunkID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	tenantID := types.MustTenantIDFromContext(ctx)
	chunks, err := s.listChunksByIDWithShared(ctx, tenantID, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]*types.Chunk, len(chunks))
	docIDs := map[string]bool{}
	for _, chunk := range chunks {
		if !isCurrentSearchChunk(chunk) || chunk.KnowledgeBaseID != kbID {
			continue
		}
		if chunk.ChunkType != types.ChunkTypeWikiPage {
			if !s.isSearchableChunk(chunk) {
				continue
			}
			docIDs[chunk.KnowledgeID] = true
		}
		byID[chunk.ID] = chunk
	}
	var docs map[string]*types.Knowledge
	if len(docIDs) > 0 {
		docs, err = s.fetchKnowledgeDataWithShared(ctx, tenantID, slices.Collect(maps.Keys(docIDs)))
		if err != nil {
			return nil, err
		}
	}
	var anchors []types.WikiSearchAnchor
	seen := map[types.WikiSearchAnchor]bool{}
	for _, id := range ids {
		chunk := byID[id]
		if chunk == nil {
			continue
		}
		var anchor types.WikiSearchAnchor
		if chunk.ChunkType == types.ChunkTypeWikiPage {
			var meta struct {
				PageID string `json:"wiki_page_id"`
			}
			if json.Unmarshal(chunk.Metadata, &meta) != nil || meta.PageID == "" {
				continue
			}
			anchor.PageID = meta.PageID
		} else {
			doc := docs[chunk.KnowledgeID]
			if doc == nil || doc.KnowledgeBaseID != kbID || doc.TenantID != chunk.TenantID ||
				doc.ParseStatus == types.ParseStatusCancelled {
				continue
			}
			anchor.ChunkID = chunk.ID
		}
		if !seen[anchor] {
			seen[anchor] = true
			anchors = append(anchors, anchor)
			if len(anchors) >= params.MatchCount {
				break
			}
		}
	}
	return anchors, nil
}
