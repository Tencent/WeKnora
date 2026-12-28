package retriever

import (
	"context"
	"fmt"
	"slices"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// replaceEmbedWindow is how many rows are embedded per call, the same window
// BatchIndex works through.
const replaceEmbedWindow = 200

// ReplaceByChunkIDList rebuilds the index entries of chunkIDList from
// indexInfoList: the old entries are deleted and the new rows are written in
// their place. It embeds first and deletes only once every vector is in hand,
// so a failed embedding call leaves the current entries untouched and the
// caller's retry starts from the same state. Deleting before embedding left a
// document without its entries as soon as the embedding call failed once,
// while its parse status still read completed.
//
// Only the embedding call moves ahead of the delete. The delete and the writes
// are still separate storage operations, in that order. Because all vectors
// for the call are collected before deleting old entries, callers should keep
// each batch bounded (for example, reembedWindow).
func (c *CompositeRetrieveEngine) ReplaceByChunkIDList(ctx context.Context,
	model embedding.Embedder, chunkIDList []string, dimension int, knowledgeType string,
	indexInfoList []*types.IndexInfo,
) error {
	return c.replace(ctx, model, indexInfoList, func(
		ctx context.Context, engine interfaces.RetrieveEngineService,
	) error {
		if err := engine.DeleteByChunkIDList(ctx, chunkIDList, dimension, knowledgeType); err != nil {
			logger.GetLogger(ctx).Errorf("Repository %s failed to delete chunk ID list: %v",
				engine.EngineType(), err)
			return err
		}
		return nil
	})
}

// ReplaceBySourceIDList is ReplaceByChunkIDList for callers that rebuild only
// some of a chunk's entries, such as an FAQ edit that changed a few of its
// similar questions: only the entries of sourceIDList are deleted, and the
// chunk's other entries stay as they are. It embeds before deleting, with the
// same guarantees and the same bound on the batch size.
func (c *CompositeRetrieveEngine) ReplaceBySourceIDList(ctx context.Context,
	model embedding.Embedder, sourceIDList []string, dimension int, knowledgeType string,
	indexInfoList []*types.IndexInfo,
) error {
	return c.replace(ctx, model, indexInfoList, func(
		ctx context.Context, engine interfaces.RetrieveEngineService,
	) error {
		if err := engine.DeleteBySourceIDList(ctx, sourceIDList, dimension, knowledgeType); err != nil {
			logger.GetLogger(ctx).Errorf("Repository %s failed to delete source ID list: %v",
				engine.EngineType(), err)
			return err
		}
		return nil
	})
}

// replace embeds indexInfoList, then on every engine runs deleteOld followed
// by the write of the new rows. A failed embedding returns before deleteOld
// runs on any engine.
func (c *CompositeRetrieveEngine) replace(ctx context.Context,
	model embedding.Embedder, indexInfoList []*types.IndexInfo,
	deleteOld func(ctx context.Context, engine interfaces.RetrieveEngineService) error,
) error {
	indexInfoList = dedupeBySourceID(indexInfoList)
	var (
		embeddable []*types.IndexInfo
		vectors    [][]float32
	)
	if c.SupportRetriever(types.VectorRetrieverType) {
		// The blank-input filter and the embedding call BatchIndex would make,
		// done here so that a provider failure returns before the delete.
		embeddable = filterEmbeddable(ctx, indexInfoList)
		for window := range slices.Chunk(embeddable, replaceEmbedWindow) {
			if err := ctx.Err(); err != nil {
				return err
			}
			texts := make([]string, len(window))
			for i, info := range window {
				texts[i] = sanitizeForEmbedding(ctx, info.Content)
			}
			embeddings, err := batchEmbedWithBackoff(ctx, model, texts)
			if err != nil {
				return err
			}
			if len(embeddings) != len(window) {
				return fmt.Errorf("embedding model returned %d embeddings for %d inputs", len(embeddings), len(window))
			}
			vectors = append(vectors, embeddings...)
		}
	}

	return c.concurrentExecWithError(ctx, func(ctx context.Context, info *engineInfo) error {
		// Run delete + write per engine once vectors are ready so a delete
		// failure on one engine cannot leave another healthy engine empty.
		if err := deleteOld(ctx, info.retrieveEngine); err != nil {
			return err
		}
		// A keyword-only engine never embeds, so it still takes the model and
		// the full row list. Engines that serve vector recall get the rows
		// that were embedded, paired with their vectors.
		embedder, rows := embedding.Embedder(model), indexInfoList
		if slices.Contains(info.retrieverType, types.VectorRetrieverType) {
			embedder, rows = &precomputedEmbedder{Embedder: model, vectors: vectors}, embeddable
		}
		if err := info.retrieveEngine.BatchIndex(ctx, embedder, rows, info.retrieverType); err != nil {
			logger.Errorf(ctx, "Repository %s failed to batch save: %v", info.retrieveEngine.EngineType(), err)
			return err
		}
		return nil
	})
}

// dedupeBySourceID keeps one row per SourceID, in list order. BatchIndex
// de-duplicates too, but through a map, which loses the order the vectors are
// paired with.
func dedupeBySourceID(list []*types.IndexInfo) []*types.IndexInfo {
	seen := make(map[string]struct{}, len(list))
	kept := make([]*types.IndexInfo, 0, len(list))
	for _, info := range list {
		if _, dup := seen[info.SourceID]; dup {
			continue
		}
		seen[info.SourceID] = struct{}{}
		kept = append(kept, info)
	}
	return kept
}
