package chatpipeline

import (
	"context"
	"sync"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/searchutil"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// PluginSearch implements search functionality for chat pipeline
type PluginSearchEntity struct {
	graphRepo     interfaces.RetrieveGraphRepository
	chunkRepo     interfaces.ChunkRepository
	knowledgeRepo interfaces.KnowledgeRepository
}

// NewPluginSearchEntity creates a new plugin search entity
func NewPluginSearchEntity(
	eventManager *EventManager,
	graphRepository interfaces.RetrieveGraphRepository,
	chunkRepository interfaces.ChunkRepository,
	knowledgeRepository interfaces.KnowledgeRepository,
) *PluginSearchEntity {
	res := &PluginSearchEntity{
		graphRepo:     graphRepository,
		chunkRepo:     chunkRepository,
		knowledgeRepo: knowledgeRepository,
	}
	eventManager.Register(res)
	return res
}

// ActivationEvents returns the list of event types this plugin responds to
func (p *PluginSearchEntity) ActivationEvents() []types.EventType {
	return []types.EventType{types.ENTITY_SEARCH}
}

// OnEvent processes triggered events
func (p *PluginSearchEntity) OnEvent(ctx context.Context,
	eventType types.EventType, chatManage *types.ChatManage, next func() *PluginError,
) *PluginError {
	entity := chatManage.Entity
	if len(entity) == 0 {
		logger.Infof(ctx, "No entity found")
		return next()
	}

	// Use EntityKBIDs (knowledge bases with ExtractConfig enabled)
	knowledgeBaseIDs := chatManage.EntityKBIDs
	// Use EntityKnowledge (KnowledgeID -> KnowledgeBaseID mapping for graph-enabled files)
	entityKnowledge := chatManage.EntityKnowledge

	if len(knowledgeBaseIDs) == 0 && len(entityKnowledge) == 0 {
		logger.Warnf(ctx, "No knowledge base IDs or knowledge IDs with ExtractConfig enabled for entity search")
		return next()
	}

	// Parallel search across multiple knowledge bases and individual files
	var wg sync.WaitGroup
	var mu sync.Mutex
	var allNodes []*types.GraphNode
	var allRelations []*types.GraphRelation

	// If specific KnowledgeIDs are provided, search by individual files
	if len(entityKnowledge) > 0 {
		logger.Infof(ctx, "Searching entities across %d knowledge file(s)", len(entityKnowledge))
		for knowledgeID, kbID := range entityKnowledge {
			wg.Add(1)
			go func(knowledgeBaseID, knowledgeID string) {
				defer wg.Done()
				if gate, ok := p.knowledgeRepo.(interface {
					CheckLegacyKBRead(context.Context, string) error
				}); ok {
					if err := gate.CheckLegacyKBRead(ctx, knowledgeBaseID); err != nil {
						return
					}
				}

				graph, err := p.graphRepo.SearchNode(ctx, types.NameSpace{
					KnowledgeBase: knowledgeBaseID,
					Knowledge:     knowledgeID,
				}, entity)
				if err != nil {
					logger.Errorf(ctx, "Failed to search entity in Knowledge %s: %v", knowledgeID, err)
					return
				}

				logger.Infof(
					ctx,
					"Knowledge %s entity search result count: %d nodes, %d relations",
					knowledgeID,
					len(graph.Node),
					len(graph.Relation),
				)

				mu.Lock()
				allNodes = append(allNodes, graph.Node...)
				allRelations = append(allRelations, graph.Relation...)
				mu.Unlock()
			}(kbID, knowledgeID)
		}
	} else {
		// Otherwise, search by knowledge base
		logger.Infof(ctx, "Searching entities across %d knowledge base(s): %v", len(knowledgeBaseIDs), knowledgeBaseIDs)
		for _, kbID := range knowledgeBaseIDs {
			wg.Add(1)
			go func(knowledgeBaseID string) {
				defer wg.Done()
				if gate, ok := p.knowledgeRepo.(interface {
					CheckLegacyKBRead(context.Context, string) error
				}); ok {
					if err := gate.CheckLegacyKBRead(ctx, knowledgeBaseID); err != nil {
						return
					}
				}

				graph, err := p.graphRepo.SearchNode(ctx, types.NameSpace{KnowledgeBase: knowledgeBaseID}, entity)
				if err != nil {
					logger.Errorf(ctx, "Failed to search entity in KB %s: %v", knowledgeBaseID, err)
					return
				}

				logger.Infof(
					ctx,
					"KB %s entity search result count: %d nodes, %d relations",
					knowledgeBaseID,
					len(graph.Node),
					len(graph.Relation),
				)

				mu.Lock()
				allNodes = append(allNodes, graph.Node...)
				allRelations = append(allRelations, graph.Relation...)
				mu.Unlock()
			}(kbID)
		}
	}

	wg.Wait()

	// Merge graph data
	chatManage.GraphResult = &types.GraphData{
		Node:     allNodes,
		Relation: allRelations,
	}
	logger.Infof(ctx, "Total entity search result: %d nodes, %d relations", len(allNodes), len(allRelations))

	chunkIDs := filterSeenChunk(ctx, chatManage.GraphResult, chatManage.SearchResult)
	if len(chunkIDs) == 0 {
		logger.Infof(ctx, "No new chunk found")
		return next()
	}
	// Graph hits from an org-shared KB belong to the sharing workspace, so
	// the lookups are not tenant scoped (as for parents, #3342). The graph
	// namespaces are the KBs in this turn's scope; a chunk is only used when
	// its row belongs to one of them.
	allowedKBs := make(map[string]bool, len(knowledgeBaseIDs)+len(entityKnowledge))
	for _, id := range knowledgeBaseIDs {
		allowedKBs[id] = true
	}
	for _, kbID := range entityKnowledge {
		allowedKBs[kbID] = true
	}
	listed, err := p.chunkRepo.ListChunksByIDOnly(ctx, chunkIDs)
	if err != nil {
		logger.Errorf(ctx, "Failed to list chunks, session_id: %s, error: %v", chatManage.SessionID, err)
		return next()
	}
	chunks := make([]*types.Chunk, 0, len(listed))
	knowledgeIDs := []string{}
	for _, chunk := range listed {
		if chunk == nil || !allowedKBs[chunk.KnowledgeBaseID] {
			continue
		}
		chunks = append(chunks, chunk)
		knowledgeIDs = append(knowledgeIDs, chunk.KnowledgeID)
	}
	knowledges, err := p.knowledgeRepo.GetKnowledgeBatchByIDOnly(ctx, knowledgeIDs)
	if err != nil {
		logger.Errorf(ctx, "Failed to list knowledge, session_id: %s, error: %v", chatManage.SessionID, err)
		return next()
	}

	knowledgeMap := map[string]*types.Knowledge{}
	for _, knowledge := range knowledges {
		knowledgeMap[knowledge.ID] = knowledge
	}
	var entityResults []*types.SearchResult
	for _, chunk := range chunks {
		// A chunk can outlive its soft-deleted document, and a disabled
		// chunk must not come back through the graph either.
		knowledge := knowledgeMap[chunk.KnowledgeID]
		if knowledge == nil || !chunk.IsEnabled {
			continue
		}
		entityResults = append(entityResults, chunk2SearchResult(chunk, knowledge))
	}
	searchutil.EnrichSearchResultsImageInfoOnly(ctx, p.chunkRepo, entityResults)
	chatManage.SearchResult = append(chatManage.SearchResult, entityResults...)
	// remove duplicate results
	chatManage.SearchResult = removeDuplicateResults(chatManage.SearchResult)
	if len(chatManage.SearchResult) == 0 {
		logger.Infof(ctx, "No new search result, session_id: %s", chatManage.SessionID)
		return ErrSearchNothing
	}
	logger.Infof(
		ctx,
		"search entity result count: %d, session_id: %s",
		len(chatManage.SearchResult),
		chatManage.SessionID,
	)
	return next()
}

// maxEntityChunks bounds the chunks graph entity search adds to a turn.
const maxEntityChunks = 30

// filterSeenChunk filters seen chunks from the graph
func filterSeenChunk(ctx context.Context, graph *types.GraphData, searchResult []*types.SearchResult) []string {
	seen := map[string]bool{}
	for _, chunk := range searchResult {
		seen[chunk.ID] = true
	}
	logger.Infof(ctx, "filterSeenChunk: seen count: %d", len(seen))

	chunkIDs := []string{}
	for _, node := range graph.Node {
		for _, chunkID := range node.Chunks {
			// Every chunk of every matched node was fetched and passed on;
			// entity search runs on an empty result list, so nothing was
			// ever filtered as seen. Cap it.
			if len(chunkIDs) >= maxEntityChunks {
				break
			}
			if seen[chunkID] {
				continue
			}
			seen[chunkID] = true
			chunkIDs = append(chunkIDs, chunkID)
		}
	}
	logger.Infof(ctx, "filterSeenChunk: new chunkIDs count: %d", len(chunkIDs))
	return chunkIDs
}

// chunk2SearchResult converts a chunk to a search result.
//
// Graph hits come from entity lookups, not similarity search, so they have no
// retrieval score. They used to carry a fixed 1.0, which ranked them above
// every scored hit whenever rerank did not run. With 0 they fill the slots
// scored hits leave; when rerank runs, CompositeScore substitutes the model
// score for the missing retrieval score.
func chunk2SearchResult(chunk *types.Chunk, knowledge *types.Knowledge) *types.SearchResult {
	return &types.SearchResult{
		ID:                      chunk.ID,
		Content:                 chunk.Content,
		ContentRevision:         chunk.ContentRevision,
		KnowledgeID:             chunk.KnowledgeID,
		ChunkIndex:              chunk.ChunkIndex,
		KnowledgeTitle:          knowledge.Title,
		StartAt:                 chunk.StartAt,
		EndAt:                   chunk.EndAt,
		Seq:                     chunk.ChunkIndex,
		Score:                   0,
		MatchType:               types.MatchTypeGraph,
		Metadata:                knowledge.GetMetadata(),
		ChunkType:               string(chunk.ChunkType),
		ParentChunkID:           chunk.ParentChunkID,
		ImageInfo:               chunk.ImageInfo,
		KnowledgeFilename:       knowledge.FileName,
		KnowledgeSource:         knowledge.Source,
		KnowledgeChannel:        knowledge.Channel,
		KnowledgeDescription:    knowledge.Description,
		KnowledgeCustomMetadata: knowledge.CustomMetadataText(),
		ChunkMetadata:           chunk.Metadata,
		KnowledgeBaseID:         knowledge.KnowledgeBaseID,
		SourceLocators:          chunk.SourceLocators,
	}
}
