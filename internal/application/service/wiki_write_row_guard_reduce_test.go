package service

import (
	"context"
	"os"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/models/chat"
	fixture "github.com/Tencent/WeKnora/internal/testutil/documentaccess"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type wikiRowGuardChatModel struct {
	templateCaptureChatModel
	calls int
}

func (m *wikiRowGuardChatModel) Chat(
	ctx context.Context, messages []chat.Message, opts *chat.ChatOptions,
) (*types.ChatResponse, error) {
	m.calls++
	return m.templateCaptureChatModel.Chat(ctx, messages, opts)
}

func TestWikiTableGuardReducerPreservesUnappliedBody(t *testing.T) {
	testWikiTableGuardReducer(t, false)
}

func TestWikiTableGuardPostgres(t *testing.T) {
	if os.Getenv("WIKI_HISTORY_POSTGRES_DSN") == "" {
		t.Skip("requires the isolated PostgreSQL Wiki recovery fixture")
	}
	testWikiTableGuardReducer(t, true)
}

func testWikiTableGuardReducer(t *testing.T, realPostgres bool) {
	t.Helper()
	f := fixture.New(t)
	if realPostgres {
		f = wikiPendingRegenerationFixture(t)
	}
	f.PreparePublished(t)
	require.NoError(t, f.DB.AutoMigrate(&types.WikiPageRevision{}))
	repo := repository.NewWikiPageRepository(f.DB)
	ctx, err := repository.BeginWikiMCPGeneration(t.Context(), repo, "public-two")
	require.NoError(t, err)
	pages := NewWikiPageService(repo, nil, nil, nil, nil, nil)
	page := &types.WikiPage{
		ID: "table-canary", TenantID: 1, KnowledgeBaseID: "public-two", Slug: "concept/table-canary",
		Title: "table canary", PageType: types.WikiPageTypeConcept, Status: types.WikiPageStatusDraft,
		Content:    ledger("canary", "RowA", "RowB", "RowC", "RowD"),
		SourceRefs: types.StringArray{"public-two-doc"},
	}
	_, err = pages.CreatePage(ctx, page)
	require.NoError(t, err)
	store := &wikiConflictTestPages{WikiPageService: pages}
	svc := &wikiIngestService{
		wikiService: store, knowledgeSvc: mvpLiveKnowledge{repo: repository.NewKnowledgeRepository(f.DB)},
	}
	model := &wikiRowGuardChatModel{templateCaptureChatModel: templateCaptureChatModel{
		response: "SUMMARY: table canary\n" + ledger("canary", "RowA", "RowB", "RowC"),
	}}
	changed, _, _, reduceErr := svc.reduceSlugUpdates(ctx, model, page.KnowledgeBaseID, page.Slug, []SlugUpdate{{
		Slug: page.Slug, Type: types.WikiPageTypeConcept, KnowledgeID: "public-two-doc",
		SourceRef: "public-two-doc", DocTitle: "canary", Item: extractedItem{Name: "canary", Details: "new fact"},
	}}, 1, &WikiBatchContext{
		SlugTitleMany: func(context.Context, []string) map[string]string { return nil },
	}, nil)
	require.ErrorIs(t, reduceErr, ErrWikiWriteDroppedTableRows,
		"the owning batch must receive failure rather than acknowledge an unapplied contribution")
	require.False(t, changed)
	require.Equal(t, 1, store.writes, "row refusal must not use the page-conflict retry loop")
	require.Equal(t, 1, model.calls, "no transparent second model call after refusal")
	actual, err := pages.GetPageBySlug(ctx, page.KnowledgeBaseID, page.Slug)
	require.NoError(t, err)
	require.Equal(t, page.Content, actual.Content)
	require.Equal(t, page.Version, actual.Version)
	require.Equal(t, page.SourceRefs, actual.SourceRefs)
	var revisions int64
	require.NoError(t, f.DB.Model(&types.WikiPageRevision{}).Where("page_id = ?", page.ID).Count(&revisions).Error)
	require.Zero(t, revisions, "a refused write must not create a revision")
}
