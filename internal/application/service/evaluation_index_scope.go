package service

import (
	"context"
	"fmt"

	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	"github.com/Tencent/WeKnora/internal/types"
)

func evaluationIndexEngine(
	ctx context.Context, engine *retriever.CompositeRetrieveEngine,
) (*retriever.CompositeRetrieveEngine, error) {
	binding := evaluationBinding(ctx)
	if binding == nil {
		return engine, nil
	}
	switch binding.config.Mode {
	case "bm25":
		return engine.WithRetrieverTypes(types.KeywordsRetrieverType)
	case "vector":
		return engine.WithRetrieverTypes(types.VectorRetrieverType)
	case "hybrid", "rerank", "rag":
		return engine, nil
	default:
		return nil, fmt.Errorf("unsupported evaluation indexing mode")
	}
}
