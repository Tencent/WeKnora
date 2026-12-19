package native

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

type fakeKBRepository struct{}

func (fakeKBRepository) GetKnowledgeBaseByID(_ context.Context, id string) (*types.KnowledgeBase, error) {
	return &types.KnowledgeBase{ID: id, TenantID: 1}, nil
}

func TestKnowledgeBaseRepositoryReader(t *testing.T) {
	kb, err := NewKnowledgeBaseRepositoryReader(fakeKBRepository{}).GetKnowledgeBaseByIDOnly(context.Background(), "kb")
	if err != nil || kb == nil || kb.ID != "kb" {
		t.Fatalf("KB: %#v %v", kb, err)
	}
}
