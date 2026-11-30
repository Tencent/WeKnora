package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type wikiPageCreateRepoStub struct {
	interfaces.WikiPageRepository
	created *types.WikiPage
}

func (s *wikiPageCreateRepoStub) Create(_ context.Context, page *types.WikiPage) error {
	created := *page
	s.created = &created
	return nil
}

type wikiPageCreateKBServiceStub struct {
	interfaces.KnowledgeBaseService
	kb    *types.KnowledgeBase
	calls int
}

func (s *wikiPageCreateKBServiceStub) GetKnowledgeBaseByIDOnly(
	_ context.Context, _ string,
) (*types.KnowledgeBase, error) {
	s.calls++
	return s.kb, nil
}

func TestCreateWikiPageResolvesMissingTenantFromKnowledgeBase(t *testing.T) {
	repo := &wikiPageCreateRepoStub{}
	kbService := &wikiPageCreateKBServiceStub{
		kb: &types.KnowledgeBase{ID: "kb-1", TenantID: 42},
	}
	svc := NewWikiPageService(repo, nil, kbService, nil, nil, nil)
	page := &types.WikiPage{
		KnowledgeBaseID: "kb-1",
		Slug:            "concept/new",
		Title:           "New",
		Summary:         "Summary",
		Content:         "Content",
		PageType:        types.WikiPageTypeConcept,
	}

	created, err := svc.CreatePage(context.Background(), page)

	require.NoError(t, err)
	require.Equal(t, uint64(42), created.TenantID)
	require.NotNil(t, repo.created)
	require.Equal(t, uint64(42), repo.created.TenantID)
	require.Equal(t, 1, kbService.calls)
}

func TestCreateWikiPageKeepsExplicitTenant(t *testing.T) {
	repo := &wikiPageCreateRepoStub{}
	kbService := &wikiPageCreateKBServiceStub{
		kb: &types.KnowledgeBase{ID: "kb-1", TenantID: 42},
	}
	svc := NewWikiPageService(repo, nil, kbService, nil, nil, nil)
	page := &types.WikiPage{
		TenantID:        7,
		KnowledgeBaseID: "kb-1",
		Slug:            "concept/existing-tenant",
		Title:           "Existing tenant",
		Summary:         "Summary",
		Content:         "Content",
		PageType:        types.WikiPageTypeConcept,
	}

	created, err := svc.CreatePage(context.Background(), page)

	require.NoError(t, err)
	require.Equal(t, uint64(7), created.TenantID)
	require.Equal(t, 0, kbService.calls)
}
