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

func TestCreateWikiPageUsesAuthorizedContextForMissingTenant(t *testing.T) {
	repo := &wikiPageCreateRepoStub{}
	svc := NewWikiPageService(repo, nil, nil, nil, nil, nil, nil)
	page := &types.WikiPage{
		KnowledgeBaseID: "foreign-kb",
		Slug:            "concept/new",
		Title:           "New",
		Summary:         "Summary",
		Content:         "Content",
		PageType:        types.WikiPageTypeConcept,
	}
	ctx := types.WithExecutionTenant(context.Background(), 7)

	created, err := svc.CreatePage(ctx, page)

	require.NoError(t, err)
	require.Equal(t, uint64(7), created.TenantID)
	require.NotNil(t, repo.created)
	require.Equal(t, uint64(7), repo.created.TenantID)
}

func TestCreateWikiPageRejectsMissingContextTenant(t *testing.T) {
	repo := &wikiPageCreateRepoStub{}
	svc := NewWikiPageService(repo, nil, nil, nil, nil, nil, nil)
	page := &types.WikiPage{
		KnowledgeBaseID: "kb-1",
		Slug:            "concept/new",
		Title:           "New",
		Summary:         "Summary",
		Content:         "Content",
		PageType:        types.WikiPageTypeConcept,
	}

	created, err := svc.CreatePage(context.Background(), page)

	require.ErrorContains(t, err, "workspace context unavailable")
	require.Nil(t, created)
	require.Nil(t, repo.created)
}

func TestCreateWikiPageKeepsExplicitTenant(t *testing.T) {
	repo := &wikiPageCreateRepoStub{}
	svc := NewWikiPageService(repo, nil, nil, nil, nil, nil, nil)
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
}
