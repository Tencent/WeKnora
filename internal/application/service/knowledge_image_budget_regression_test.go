package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// This file deliberately calls only existing APIs, so it can run unchanged on
// the baseline. Baseline writes the batch and reaches the fake physical engine.
type imageBudgetEngine struct {
	parentChildRetrieveEngine
	deletes, batches, embeds int
}

func (e *imageBudgetEngine) DeleteByChunkIDList(context.Context, []string, int, string) error {
	e.deletes++
	return nil
}

func (e *imageBudgetEngine) BatchIndex(
	ctx context.Context, model embedding.Embedder, infos []*types.IndexInfo, _ []types.RetrieverType,
) error {
	e.batches++
	texts := make([]string, len(infos))
	for i, info := range infos {
		texts[i] = info.Content
	}
	e.embeds++
	_, err := model.BatchEmbed(ctx, texts)
	return err
}

func TestUpdateImageInfoRejectsWholeBatchBeforeWrites(t *testing.T) {
	for _, oversized := range []string{"caption", "new_ocr", "parent_context"} {
		t.Run(oversized, func(t *testing.T) {
			f := newDocumentWriteFixture(t)
			kb := f.kbs.values["kb"]
			kb.IndexingStrategy = types.IndexingStrategy{VectorEnabled: true}
			kb.EmbeddingModelID = "fake"
			kb.ChunkingConfig.TokenLimit = 32
			kb.ChunkingConfig.Languages = []string{"en"}
			original := `[{'original_url':'image','caption':'old'}]`
			original = strings.ReplaceAll(original, "'", "\"")
			require.NoError(t, f.db.Model(&types.Chunk{}).Where("id = ?", "chunk").
				Updates(map[string]interface{}{"image_info": original, "is_enabled": true}).Error)
			child := &types.Chunk{
				ID: "caption", TenantID: 7, KnowledgeID: "doc", KnowledgeBaseID: "kb",
				ParentChunkID: "chunk", ChunkType: types.ChunkTypeImageCaption, Content: "old",
				ImageInfo: original, IsEnabled: true,
			}
			require.NoError(t, f.db.Create(child).Error)
			image := &types.ImageInfo{OriginalURL: "image", Caption: "new", OCRText: "new ocr"}
			switch oversized {
			case "caption":
				image.Caption = strings.Repeat("x", 1000)
			case "new_ocr":
				image.OCRText = strings.Repeat("x", 1000)
			case "parent_context":
				require.NoError(t, f.db.Model(&types.Chunk{}).Where("id = ?", "chunk").
					Update("context_header", strings.Repeat("x", 1000)).Error)
			}
			var beforeParent, beforeChild types.Chunk
			require.NoError(t, f.db.First(&beforeParent, "id = ?", "chunk").Error)
			require.NoError(t, f.db.First(&beforeChild, "id = ?", "caption").Error)
			engine := &imageBudgetEngine{}
			f.svc.retrieveEngine = parentChildRetrieveRegistry{engine: engine}
			f.svc.modelService = parentChildModelService{embedder: parentChildEmbedder{}}
			tenant := &types.Tenant{
				ID: 7, RetrieverEngines: types.RetrieverEngines{Engines: []types.RetrieverEngineParams{{
					RetrieverType:       types.VectorRetrieverType,
					RetrieverEngineType: types.PostgresRetrieverEngineType,
				}}},
			}
			ctx := context.WithValue(f.ctx, types.TenantInfoContextKey, tenant)
			payload, err := json.Marshal([]*types.ImageInfo{image})
			require.NoError(t, err)
			err = f.svc.UpdateImageInfo(ctx, "doc", "chunk", string(payload))
			// Check writes first: a baseline late error must not pass this test.
			f.requireNoWrites(t)
			require.ErrorContains(t, err, "embedding character allowance exceeded")
			require.ErrorContains(t, err, "model tokenizer not verified")
			require.Zero(t, engine.deletes)
			require.Zero(t, engine.batches)
			require.Zero(t, engine.embeds)
			var afterParent, afterChild types.Chunk
			require.NoError(t, f.db.First(&afterParent, "id = ?", "chunk").Error)
			require.NoError(t, f.db.First(&afterChild, "id = ?", "caption").Error)
			require.Equal(t, beforeParent, afterParent)
			require.Equal(t, beforeChild, afterChild)
			var count int64
			require.NoError(t, f.db.Model(&types.Chunk{}).
				Where("parent_chunk_id = ?", "chunk").Count(&count).Error)
			require.EqualValues(t, 1, count)
		})
	}
}
