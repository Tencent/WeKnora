package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/models/physicalcall"
	fixture "github.com/Tencent/WeKnora/internal/testutil/documentaccess"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type wikiConflictTestPages struct {
	interfaces.WikiPageService
	writes int
	before func(context.Context, *types.WikiPage) error
}

func (s *wikiConflictTestPages) UpdatePage(ctx context.Context, p *types.WikiPage) (*types.WikiPage, error) {
	s.writes++
	if s.before != nil {
		if err := s.before(ctx, p); err != nil {
			return nil, err
		}
	}
	return s.WikiPageService.UpdatePage(ctx, p)
}

type wikiConflictChatAPI = chat.Chat

type wikiConflictTestModel struct {
	wikiConflictChatAPI
	prompts []string
	after   func()
	err     error
}

type wikiConflictTestKnowledge struct {
	interfaces.KnowledgeService
	deleted bool
}

func (s *wikiConflictTestKnowledge) GetKnowledgeByIDOnly(ctx context.Context, id string) (*types.Knowledge, error) {
	if s.deleted {
		return nil, repository.ErrKnowledgeNotFound
	}
	return s.KnowledgeService.GetKnowledgeByIDOnly(ctx, id)
}

func (*wikiConflictTestModel) GetModelID() string   { return "wiki-conflict-fixture" }
func (*wikiConflictTestModel) GetModelName() string { return "wiki-conflict-fixture" }

func (m *wikiConflictTestModel) Chat(
	_ context.Context, messages []chat.Message, _ *chat.ChatOptions,
) (*types.ChatResponse, error) {
	var b strings.Builder
	for _, message := range messages {
		b.WriteString(message.Content)
	}
	prompt := b.String()
	m.prompts = append(m.prompts, prompt)
	if m.after != nil {
		m.after()
	}
	if m.err != nil {
		return nil, m.err
	}
	content := "SUMMARY: canary\nORIGINAL VERIFIED BODY\nNEW CONTRIBUTION"
	if strings.Contains(prompt, "HUMAN_EDIT") {
		content += "\nHUMAN_EDIT"
	}
	return &types.ChatResponse{Content: content, FinishReason: "stop"}, nil
}

func wikiConflictFixture(t *testing.T) (
	context.Context, *wikiIngestService, *wikiConflictTestPages, *wikiConflictTestModel, *types.WikiPage,
) {
	t.Helper()
	f := fixture.New(t)
	f.PreparePublished(t)
	repo := repository.NewWikiPageRepository(f.DB)
	ctx, err := repository.BeginWikiMCPGeneration(t.Context(), repo, "public-two")
	require.NoError(t, err)
	pages := NewWikiPageService(repo, nil, nil, nil, nil, nil)
	p := &types.WikiPage{
		ID: "conflict-canary", TenantID: 1, KnowledgeBaseID: "public-two",
		Slug: "concept/conflict", Title: "canary", Content: "ORIGINAL VERIFIED BODY",
		PageType: types.WikiPageTypeConcept, Status: types.WikiPageStatusDraft,
		SourceRefs: types.StringArray{"public-two-doc"},
	}
	_, err = pages.CreatePage(ctx, p)
	require.NoError(t, err)
	store := &wikiConflictTestPages{WikiPageService: pages}
	svc := &wikiIngestService{
		wikiService: store, knowledgeSvc: mvpLiveKnowledge{repo: repository.NewKnowledgeRepository(f.DB)},
	}
	return ctx, svc, store, &wikiConflictTestModel{}, p
}

func runWikiConflictFixture(
	ctx context.Context, svc *wikiIngestService, model *wikiConflictTestModel, p *types.WikiPage,
) (bool, error) {
	changed, _, _, err := svc.reduceSlugUpdates(ctx, model, p.KnowledgeBaseID, p.Slug, []SlugUpdate{{
		Slug: p.Slug, Type: types.WikiPageTypeConcept, KnowledgeID: "public-two-doc",
		SourceRef: "public-two-doc", DocTitle: "canary", Item: extractedItem{Name: "canary", Details: "new fact"},
	}}, 1, &WikiBatchContext{
		SlugTitleMany: func(context.Context, []string) map[string]string { return map[string]string{} },
	}, nil)
	return changed, err
}

func TestWikiPageConflictRetryRereadsActualConcurrentWrite(t *testing.T) {
	ctx, svc, store, model, page := wikiConflictFixture(t)
	model.after = func() {
		model.after = nil
		fresh, err := store.GetPageBySlug(ctx, page.KnowledgeBaseID, page.Slug)
		require.NoError(t, err)
		fresh.Content += "\nHUMAN_EDIT"
		_, err = store.WikiPageService.UpdatePage(ctx, fresh)
		require.NoError(t, err)
	}
	changed, err := runWikiConflictFixture(ctx, svc, model, page)
	require.NoError(t, err)
	require.True(t, changed)
	require.Equal(t, 2, store.writes, "one real stale write, then one fresh merge")
	require.Len(t, model.prompts, 2)
	require.NotContains(t, model.prompts[0], "HUMAN_EDIT")
	require.Contains(t, model.prompts[1], "HUMAN_EDIT")
	actual, err := store.GetPageBySlug(ctx, page.KnowledgeBaseID, page.Slug)
	require.NoError(t, err)
	require.Contains(t, actual.Content, "HUMAN_EDIT")
	require.Contains(t, actual.Content, "NEW CONTRIBUTION")
	require.Equal(t, page.SourceRefs, actual.SourceRefs)
}

func TestWikiPageConflictRetryDoesNotRetryOtherFailures(t *testing.T) {
	for _, tc := range []struct {
		name     string
		err      error
		attempts int
	}{
		{"conflict cap", repository.ErrWikiPageConflict, 3},
		{"database error", errors.New("database unavailable"), 1},
		{"unknown billed outcome", physicalcall.ErrOutcomeUnknown, 1},
		{"billing ledger unavailable", physicalcall.ErrLedgerUnavailable, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, svc, store, model, page := wikiConflictFixture(t)
			store.before = func(context.Context, *types.WikiPage) error { return tc.err }
			changed, err := runWikiConflictFixture(ctx, svc, model, page)
			require.ErrorIs(t, err, tc.err)
			require.False(t, changed)
			require.Equal(t, tc.attempts, store.writes)
			require.Len(t, model.prompts, tc.attempts)
			actual, err := store.GetPageBySlug(ctx, page.KnowledgeBaseID, page.Slug)
			require.NoError(t, err)
			require.Equal(t, page.Content, actual.Content)
		})
	}
}

func TestWikiPageConflictRetryStopsOnCancellation(t *testing.T) {
	for _, phase := range []string{"before model", "after model", "after conflict"} {
		t.Run(phase, func(t *testing.T) {
			base, svc, store, model, page := wikiConflictFixture(t)
			ctx, cancel := context.WithCancel(base)
			defer cancel()
			wantModels, wantWrites := 0, 0
			switch phase {
			case "before model":
				cancel()
			case "after model":
				model.after = cancel
				wantModels = 1
			case "after conflict":
				store.before = func(context.Context, *types.WikiPage) error {
					cancel()
					return repository.ErrWikiPageConflict
				}
				wantModels, wantWrites = 1, 1
			}
			changed, err := runWikiConflictFixture(ctx, svc, model, page)
			require.ErrorIs(t, err, context.Canceled)
			require.False(t, changed)
			require.Len(t, model.prompts, wantModels)
			require.Equal(t, wantWrites, store.writes)
			actual, err := store.GetPageBySlug(base, page.KnowledgeBaseID, page.Slug)
			require.NoError(t, err)
			require.Equal(t, page.Content, actual.Content)
		})
	}
}

func TestWikiPageConflictRetrySourceGoneAfterModelCannotWrite(t *testing.T) {
	ctx, svc, store, model, page := wikiConflictFixture(t)
	knowledge := &wikiConflictTestKnowledge{KnowledgeService: svc.knowledgeSvc}
	svc.knowledgeSvc = knowledge
	model.after = func() { knowledge.deleted = true }
	changed, err := runWikiConflictFixture(ctx, svc, model, page)
	require.ErrorIs(t, err, errWikiPageSourceChanged)
	require.False(t, changed)
	require.Len(t, model.prompts, 1)
	require.Zero(t, store.writes)
	actual, err := store.GetPageBySlug(ctx, page.KnowledgeBaseID, page.Slug)
	require.NoError(t, err)
	require.Equal(t, page.Content, actual.Content)
}
