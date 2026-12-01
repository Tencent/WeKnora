package service

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestSearchHydratesEligibleHitsBeforePrimaryLimit(t *testing.T) {
	svc, db := newKnowledgeSharedAccessService(t, nil)
	require.NoError(t, db.AutoMigrate(&types.Chunk{}))
	search := &knowledgeBaseService{kgRepo: svc.repo, chunkRepo: repository.NewChunkRepository(db)}
	var candidates []*types.IndexWithScore
	for _, name := range []string{
		"cancelled", "disabled-document", "disabled-chunk", "stale-edit", "missing", "ready",
	} {
		knowledge := &types.Knowledge{
			ID: name, TenantID: 1, KnowledgeBaseID: "kb", Type: "file",
			ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled",
		}
		if name == "cancelled" {
			knowledge.ParseStatus = types.ParseStatusCancelled
		}
		if name == "disabled-document" {
			knowledge.EnableStatus = "disabled"
		}
		seedKnowledge(t, db, knowledge)
		chunk := &types.Chunk{
			ID: name + "-chunk", TenantID: 1, KnowledgeBaseID: "kb", KnowledgeID: name,
			Content: name, ChunkType: types.ChunkTypeText, IsEnabled: name != "disabled-chunk",
			ContentRevision: 2,
		}
		if name == "stale-edit" {
			chunk.IndexStatus = "processing"
		}
		if name == "ready" {
			chunk.NextChunkID = "cancelled-chunk"
		}
		if name != "missing" {
			require.NoError(t, db.Create(chunk).Error)
			if name == "disabled-chunk" {
				// Chunk's GORM default is true; model a persisted disable update.
				require.NoError(t, db.Model(chunk).UpdateColumn("is_enabled", false).Error)
			}
		}
		candidates = append(candidates, &types.IndexWithScore{ChunkID: chunk.ID, KnowledgeID: name, Score: 0.9})
	}
	for _, skipEnrichment := range []bool{true, false} {
		results, err := search.processSearchResults(newSharedAccessContext(), candidates, 1, skipEnrichment)
		require.NoError(t, err)
		require.Len(t, results, 1)
		require.Equal(t, "ready-chunk", results[0].ID)
	}
	results, err := search.processSearchResultsAtRevisions(newSharedAccessContext(), candidates, 1, false,
		map[string]int{"ready-chunk": 1})
	require.NoError(t, err)
	require.Empty(t, results, "changed revision must not seed enrichment")

	pool := []*types.IndexWithScore{{ChunkID: "ready-chunk", KnowledgeID: "ready", Score: 0.9}}
	scored := []*types.SearchResult{{ID: "ready-chunk", KnowledgeID: "ready", ContentRevision: 2, Score: 0.8}}
	results, err = search.refreshRerankedResults(newSharedAccessContext(), pool, scored, true)
	require.NoError(t, err)
	require.Len(t, results, 1)
	require.Equal(t, 0.8, results[0].Score)
	for _, status := range []string{types.ParseStatusCancelled, types.ParseStatusDeleting} {
		require.NoError(t, db.Model(&types.Knowledge{}).Where("id = ?", "ready").Update("parse_status", status).Error)
		results, err = search.refreshRerankedResults(newSharedAccessContext(), pool, scored, true)
		require.NoError(t, err)
		require.Empty(t, results, "status changed while rerank ran: %s", status)
	}
}

func TestSearchRejectsChunkDocumentIdentityMismatch(t *testing.T) {
	svc, db := newKnowledgeSharedAccessService(t, nil)
	require.NoError(t, db.AutoMigrate(&types.Chunk{}))
	search := &knowledgeBaseService{kgRepo: svc.repo, chunkRepo: repository.NewChunkRepository(db)}
	seedKnowledge(t, db, &types.Knowledge{
		ID: "document", TenantID: 1, KnowledgeBaseID: "kb", Type: "file", EnableStatus: "enabled",
	})
	require.NoError(t, db.Create(&types.Chunk{
		ID: "wrong-chunk", TenantID: 1, KnowledgeBaseID: "kb", KnowledgeID: "another-document",
		Content: "must not be returned", ChunkType: types.ChunkTypeText, IsEnabled: true,
	}).Error)
	results, err := search.processSearchResults(newSharedAccessContext(), []*types.IndexWithScore{
		{ChunkID: "wrong-chunk", KnowledgeID: "document"},
	}, 1, true)
	require.NoError(t, err)
	require.Empty(t, results)
}
