package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/types"
)

type suggestionSearchEvidence struct {
	ChunkID     string  `json:"chunk_id"`
	FAQID       string  `json:"faq_id"`
	KnowledgeID string  `json:"knowledge_id"`
	BaseID      string  `json:"knowledge_base_id"`
	Title       string  `json:"knowledge_title"`
	Content     string  `json:"content"`
	Matched     string  `json:"match_snippet"`
	Score       float64 `json:"score"`
}

type suggestionReadEvidence struct {
	docID, baseID, title string
	tenantID             uint64
}

func (s *messageSuggestionService) scopedAgentSuggestionReferences(
	ctx context.Context, message *types.Message,
) (types.References, error) {
	if message == nil {
		return nil, nil
	}
	targets := followUpDocumentTargets(ctx)
	if len(targets) == 0 {
		return nil, nil
	}
	basesByDocument := followUpDocumentBases(targets)
	ownerByDocument := make(map[string]uint64, len(basesByDocument))
	for _, target := range targets {
		for _, id := range target.KnowledgeIDs {
			ownerByDocument[id] = target.TenantID
		}
	}

	var refs types.References
	reads := make(map[string]suggestionReadEvidence)
	var readIDs []string
	for _, step := range message.AgentSteps {
		for _, call := range step.ToolCalls {
			if call.Result == nil || !call.Result.Success {
				continue
			}
			data := call.Result.Data
			switch call.Name {
			case agenttools.ToolSearchKnowledge:
				var rows []suggestionSearchEvidence
				if !decodeSuggestionToolField(data["results"], &rows) {
					continue
				}
				for _, row := range rows {
					base, ok := basesByDocument[row.KnowledgeID]
					chunkID := firstNonEmptyString(row.ChunkID, row.FAQID)
					if !ok || base != row.BaseID || chunkID == "" ||
						strings.TrimSpace(firstNonEmptyString(row.Content, row.Matched)) == "" {
						continue
					}
					refs = append(refs, &types.SearchResult{
						ID: chunkID, KnowledgeID: row.KnowledgeID, KnowledgeBaseID: base,
						KnowledgeTitle: row.Title, Content: row.Content, MatchedContent: row.Matched, Score: row.Score,
					})
				}
			case agenttools.ToolReadDocument:
				docID, _ := data["knowledge_id"].(string)
				baseID, _ := data["knowledge_base_id"].(string)
				title, _ := data["knowledge_title"].(string)
				base, ok := basesByDocument[docID]
				if !ok || base != baseID {
					continue
				}
				var ids []string
				if !decodeSuggestionToolField(data["chunk_ids"], &ids) {
					continue
				}
				for _, id := range ids {
					if _, present := reads[id]; id != "" && !present {
						reads[id] = suggestionReadEvidence{docID, baseID, title, ownerByDocument[docID]}
						readIDs = append(readIDs, id)
					}
				}
			}
		}
	}

	// AgentSteps keeps read_document's chunk IDs, but storage strips the bodies.
	// Re-read only those exact chunks, grouped by their verified owning tenant.
	if len(reads) > 0 {
		idsByTenant := make(map[uint64][]string)
		for _, id := range readIDs {
			tenant := reads[id].tenantID
			idsByTenant[tenant] = append(idsByTenant[tenant], id)
		}
		resolved := make(map[string]*types.SearchResult, len(reads))
		for tenant, ids := range idsByTenant {
			chunks, err := s.chunkRepo.ListChunksByID(ctx, tenant, ids)
			if err != nil {
				return nil, fmt.Errorf("load scoped follow-up passages: %w", err)
			}
			for _, chunk := range chunks {
				if chunk == nil {
					continue
				}
				expected, ok := reads[chunk.ID]
				if !ok || expected.tenantID != tenant || chunk.TenantID != tenant ||
					chunk.KnowledgeID != expected.docID || chunk.KnowledgeBaseID != expected.baseID ||
					!chunk.IsEnabled || strings.TrimSpace(chunk.Content) == "" {
					continue
				}
				resolved[chunk.ID] = &types.SearchResult{
					ID: chunk.ID, ChunkIndex: chunk.ChunkIndex, KnowledgeID: expected.docID,
					KnowledgeBaseID: expected.baseID, KnowledgeTitle: expected.title, Content: chunk.Content,
				}
			}
		}
		for _, id := range readIDs {
			if ref := resolved[id]; ref != nil {
				refs = append(refs, ref)
			}
		}
	}
	return refs, nil
}

// AgentSteps can be used before storage or after a JSON round trip.
func decodeSuggestionToolField(value any, dest any) bool {
	if value == nil {
		return false
	}
	data, err := json.Marshal(value)
	return err == nil && json.Unmarshal(data, dest) == nil
}
