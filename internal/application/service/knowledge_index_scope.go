package service

import (
	"context"

	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	"github.com/Tencent/WeKnora/internal/types"
)

// knowledgeIndexEngines separates future writes from obsolete-index cleanup.
// An ordinary KB may have disabled a previously active engine: reprocessing
// must still clean its old document rows after all requested capabilities are
// validated. Evaluation cleanup keeps its existing isolated routing contract.
func knowledgeIndexEngines(
	ctx context.Context, kb *types.KnowledgeBase, engine *retriever.CompositeRetrieveEngine,
) (index, cleanup *retriever.CompositeRetrieveEngine, err error) {
	if evaluationBinding(ctx) != nil {
		index, err = evaluationIndexEngine(ctx, engine)
		return index, index, err
	}
	var requested types.RetrieverType
	switch {
	case kb.IsKeywordEnabled() && !kb.IsVectorEnabled():
		requested = types.KeywordsRetrieverType
	case kb.IsVectorEnabled() && !kb.IsKeywordEnabled():
		requested = types.VectorRetrieverType
	default:
		return engine, engine, nil
	}
	index, err = engine.WithRetrieverTypes(requested)
	return index, engine, err
}
