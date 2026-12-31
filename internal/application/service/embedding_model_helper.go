package service

import (
	"context"

	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// getEmbeddingModelForTenant resolves an embedding model owned by ownerTenantID.
// When ctx carries a different execution tenant than ownerTenantID (e.g. a
// shared knowledge base accessed cross-tenant), it delegates to
// GetEmbeddingModelForTenant so model lookup and credentials use the owner
// tenant. Same-tenant calls and contexts without a tenant ID continue through
// GetEmbeddingModel directly.
func getEmbeddingModelForTenant(
	ctx context.Context,
	modelService interfaces.ModelService,
	modelID string,
	ownerTenantID uint64,
) (embedding.Embedder, error) {
	if currentTenantID, ok := types.TenantIDFromContext(ctx); ok &&
		ownerTenantID != 0 && ownerTenantID != currentTenantID {
		return modelService.GetEmbeddingModelForTenant(ctx, modelID, ownerTenantID)
	}
	return modelService.GetEmbeddingModel(ctx, modelID)
}
