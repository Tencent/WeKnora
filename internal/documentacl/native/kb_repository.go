package native

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

// KnowledgeBaseRepository reads native knowledge base records for the authorization adapter.
type KnowledgeBaseRepository interface {
	GetKnowledgeBaseByID(context.Context, string) (*types.KnowledgeBase, error)
}

// KnowledgeBaseRepositoryReader adapts the native repository to the knowledge base lookup interface.
type KnowledgeBaseRepositoryReader struct{ repository KnowledgeBaseRepository }

// NewKnowledgeBaseRepositoryReader wraps the native knowledge base repository for use by ACL checks.
func NewKnowledgeBaseRepositoryReader(repository KnowledgeBaseRepository) *KnowledgeBaseRepositoryReader {
	return &KnowledgeBaseRepositoryReader{repository: repository}
}

// GetKnowledgeBaseByIDOnly resolves the knowledge base before authorization.
func (r *KnowledgeBaseRepositoryReader) GetKnowledgeBaseByIDOnly(
	ctx context.Context,
	id string,
) (*types.KnowledgeBase, error) {
	if r == nil || r.repository == nil {
		return nil, ErrRetrievalUnavailable
	}
	return r.repository.GetKnowledgeBaseByID(ctx, id)
}
