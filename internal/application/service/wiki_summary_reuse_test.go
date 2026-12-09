package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestWikiInputTraceSummaryReuseRequiresCurrentFullProof(t *testing.T) {
	f := prepareWikiSelectionFixture(t)
	repo := repository.NewWikiPageRepository(f.DB)
	work, _, err := repository.BeginWikiDocumentRefreshGeneration(context.Background(), repo, "public-two")
	require.NoError(t, err)
	trace, _ := repository.StartWikiInputTrace(work, "public-two-doc")
	page := &types.WikiPage{
		ID:              "reused-summary",
		TenantID:        1,
		KnowledgeBaseID: "public-two",
		Slug:            "summary/public-two-doc",
		Title:           "Summary",
		Content:         "| Module | Count |\n| --- | --- |\n| network | 18 |",
		Summary:         "Current source summary",
		PageType:        types.WikiPageTypeSummary,
		Status:          types.WikiPageStatusDraft,
		Version:         1,
		LastEditSource:  types.WikiEditSourcePipeline,
		SourceRefs:      types.StringArray{"public-two-doc"},
	}
	require.NoError(t, repo.Create(trace, page))
	reused, err := repository.ReusableWikiSummary(trace, repo, "public-two", "public-two-doc", page.Slug)
	require.NoError(t, err)
	require.NotNil(t, reused)
	require.Equal(t, page.Content, reused.Content)
	reused, err = repository.ReusableWikiSummary(context.Background(), repo, "public-two", "public-two-doc", page.Slug)
	require.NoError(t, err)
	require.Nil(t, reused, "no generation proof must not authorize reuse")
	reused, err = repository.ReusableWikiSummary(trace, repo, "public-two", "different-source", page.Slug)
	require.NoError(t, err)
	require.Nil(t, reused)
	require.NoError(
		t,
		f.DB.Exec("UPDATE chunks SET content=content || ' changed' WHERE knowledge_id='public-two-doc'").Error,
	)
	reused, err = repository.ReusableWikiSummary(trace, repo, "public-two", "public-two-doc", page.Slug)
	// A concurrent source change may be rejected by the guarded read or by
	// the later proof comparison. It must never produce a reusable body.
	require.Nil(t, reused)
	if err != nil {
		require.ErrorIs(t, err, repository.ErrWikiMCPInputsChanged)
	}
}
