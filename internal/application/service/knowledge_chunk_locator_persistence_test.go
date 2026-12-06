package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestProcessChunksPreservesOriginalSourceLocators(t *testing.T) {
	for _, tc := range []struct {
		name    string
		locator types.SourceLocator
	}{
		{"text", types.SourceLocator{Type: types.SourceLocatorText, Start: 3, End: 42}},
		{"sheet", types.SourceLocator{Type: types.SourceLocatorSheet, Sheet: "SPEC", RowStart: 2, RowEnd: 2}},
		{"pdf", types.SourceLocator{Type: types.SourceLocatorPDF, Page: 2, BBox: []float64{0.1, 0.2, 0.8, 0.9}}},
		{"docx", types.SourceLocator{Type: types.SourceLocatorDocx, Block: 3}},
	} {
		for _, parent := range []bool{false, true} {
			name := tc.name + "/flat"
			if parent {
				name = tc.name + "/parent-child"
			}
			t.Run(name, func(t *testing.T) {
				model := &evaluationScopeEmbedder{}
				storage := &evaluationScopeRepository{}
				engine := retriever.NewKVHybridRetrieveEngine(storage, types.PostgresRetrieverEngineType)
				registry := evaluationScopeRegistry{parentChildRetrieveRegistry{engine: engine}}
				tenant := &types.Tenant{ID: 1}
				tenant.RetrieverEngines = types.RetrieverEngines{Engines: []types.RetrieverEngineParams{
					{
						RetrieverEngineType: types.PostgresRetrieverEngineType,
						RetrieverType:       types.KeywordsRetrieverType,
					},
					{RetrieverEngineType: types.PostgresRetrieverEngineType, RetrieverType: types.VectorRetrieverType},
				}}
				ctx := context.WithValue(context.Background(), types.TenantInfoContextKey, tenant)
				knowledge := &types.Knowledge{
					ID: "doc", TenantID: 1, KnowledgeBaseID: "kb", FileHash: "exact-source-revision",
					ParseStatus: types.ParseStatusProcessing,
				}
				chunks := &evaluationScopeChunks{}
				svc := &knowledgeService{
					repo: &parentChildKnowledgeRepo{knowledge: knowledge}, chunkRepo: chunks,
					modelService: parentChildModelService{embedder: model}, retrieveEngine: registry,
					ownership: evaluationScopeOwnership{}, graphEngine: parentChildGraphRepo{},
					tenantRepo: parentChildTenantRepo{}, task: parentChildTaskEnqueuer{},
				}
				kb := &types.KnowledgeBase{
					ID: "kb", TenantID: 1, EmbeddingModelID: "model",
					IndexingStrategy: types.IndexingStrategy{KeywordEnabled: true},
				}
				const text = "record R1 | ID 00123 | rate 12.50% | NTOS_01::read();"
				locator := tc.locator
				locator.SourceHash, locator.SourceID, locator.Quote = knowledge.FileHash, "original-block", text
				locators := types.SourceLocators{locator}
				parsed := []types.ParsedChunk{{
					Content: text, Seq: 0, Start: 0, End: len(text), ParentIndex: -1,
					SourceLocators: locators, Metadata: map[string]string{"parser.row": "2"},
				}}
				opts := ProcessChunksOptions{}
				if parent {
					parsed[0].ParentIndex = 0
					opts.ParentChunks = []types.ParsedParentChunk{{
						Content: text, Seq: 0, Start: 0, End: len(text), SourceLocators: locators,
					}}
				}
				require.NoError(t, svc.processChunks(ctx, kb, knowledge, parsed, opts))
				require.Zero(t, model.calls.Load(), "keyword-only locator persistence must not call embeddings")
				expected := 1
				if parent {
					expected++
				}
				require.Len(t, chunks.created, expected)
				for _, saved := range chunks.created {
					require.Equal(t, locators, saved.SourceLocators,
						"both parent and child retain exact original positions")
					require.Equal(t, text, saved.Content)
					require.Equal(t, knowledge.ID, saved.KnowledgeID)
					if saved.ChunkType == types.ChunkTypeText {
						metadata, err := saved.Metadata.Map()
						require.NoError(t, err)
						require.Equal(t, "2", metadata["parser.row"])
					}
				}
				require.Len(t, storage.rows, 1, "parents remain context, not extra keyword index rows")
			})
		}
	}
}
