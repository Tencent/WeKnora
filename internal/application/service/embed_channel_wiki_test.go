package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type stubWikiForEmbed struct {
	interfaces.WikiPageService
	pages map[string]*types.WikiPage
	err   error
}

func (s *stubWikiForEmbed) GetPageBySlug(_ context.Context, kbID, slug string) (*types.WikiPage, error) {
	if s.err != nil {
		return nil, s.err
	}
	page, ok := s.pages[kbID+"/"+slug]
	if !ok {
		return nil, repository.ErrWikiPageNotFound
	}
	return page, nil
}

func newEmbedWikiService(agent *types.CustomAgent, pages map[string]*types.WikiPage) *embedChannelService {
	return &embedChannelService{
		agentService: &stubAgentForEmbed{agent: agent},
		wikiService:  &stubWikiForEmbed{pages: pages},
	}
}

func TestEmbedWikiPageAllowedKB(t *testing.T) {
	svc := newEmbedWikiService(
		&types.CustomAgent{TenantID: 5, Config: types.CustomAgentConfig{
			KBSelectionMode: "selected",
			KnowledgeBases:  []string{"kb-allowed"},
		}},
		map[string]*types.WikiPage{
			"kb-allowed/entity/acme": {
				ID: "page-1", TenantID: 5, KnowledgeBaseID: "kb-allowed", Slug: "entity/acme",
				Status: types.WikiPageStatusPublished,
			},
		},
	)
	ch := &types.EmbedChannel{ID: "ch-1", TenantID: 5, AgentID: "agent-1"}

	page, err := svc.EmbedWikiPage(context.Background(), ch, "kb-allowed", "entity/acme")
	if err != nil {
		t.Fatalf("EmbedWikiPage() = %v", err)
	}
	if page == nil || page.ID != "page-1" {
		t.Fatalf("unexpected page: %#v", page)
	}
}

func TestEmbedWikiPageAllModeAllowed(t *testing.T) {
	svc := newEmbedWikiService(
		&types.CustomAgent{TenantID: 5, Config: types.CustomAgentConfig{KBSelectionMode: "all"}},
		map[string]*types.WikiPage{
			"kb-1/entity/acme": {
				ID: "page-1", TenantID: 5, KnowledgeBaseID: "kb-1", Slug: "entity/acme",
				Status: types.WikiPageStatusPublished,
			},
		},
	)
	ch := &types.EmbedChannel{ID: "ch-1", TenantID: 5, AgentID: "agent-1"}

	if _, err := svc.EmbedWikiPage(context.Background(), ch, "kb-1", "entity/acme"); err != nil {
		t.Fatalf("EmbedWikiPage() = %v", err)
	}
}

func TestEmbedWikiPageRequiresChannelScope(t *testing.T) {
	ch := &types.EmbedChannel{ID: "ch-1", TenantID: 5, AgentID: "agent-1"}
	for name, agent := range map[string]*types.CustomAgent{
		"unset mode":   {TenantID: 5},
		"other tenant": {TenantID: 6, Config: types.CustomAgentConfig{KBSelectionMode: "all"}},
	} {
		t.Run(name, func(t *testing.T) {
			svc := newEmbedWikiService(agent, map[string]*types.WikiPage{
				"kb-1/entity/acme": {TenantID: 5, KnowledgeBaseID: "kb-1", Status: types.WikiPageStatusPublished},
			})
			page, err := svc.EmbedWikiPage(context.Background(), ch, "kb-1", "entity/acme")
			if page != nil || !errors.Is(err, ErrEmbedWikiPageForbidden) {
				t.Fatalf("EmbedWikiPage() = (%v, %v), want (nil, ErrEmbedWikiPageForbidden)", page, err)
			}
		})
	}
}

func TestEmbedWikiPageKBNotAllowed(t *testing.T) {
	svc := newEmbedWikiService(
		&types.CustomAgent{TenantID: 5, Config: types.CustomAgentConfig{
			KBSelectionMode: "selected",
			KnowledgeBases:  []string{"kb-allowed"},
		}},
		map[string]*types.WikiPage{
			"kb-other/entity/acme": {
				ID: "page-2", TenantID: 5, KnowledgeBaseID: "kb-other", Slug: "entity/acme",
				Status: types.WikiPageStatusPublished,
			},
		},
	)
	ch := &types.EmbedChannel{ID: "ch-1", TenantID: 5, AgentID: "agent-1"}

	_, err := svc.EmbedWikiPage(context.Background(), ch, "kb-other", "entity/acme")
	if !errors.Is(err, ErrEmbedWikiPageForbidden) {
		t.Fatalf("EmbedWikiPage() = %v, want ErrEmbedWikiPageForbidden", err)
	}
}

func TestEmbedWikiPageCrossTenantDenied(t *testing.T) {
	// KBSelectionMode "all" passes the KB check unconditionally, so the
	// explicit tenant re-check must catch the cross-tenant page.
	svc := newEmbedWikiService(
		&types.CustomAgent{TenantID: 5, Config: types.CustomAgentConfig{KBSelectionMode: "all"}},
		map[string]*types.WikiPage{
			"kb-1/entity/acme": {
				ID: "page-3", TenantID: 999, KnowledgeBaseID: "kb-1", Slug: "entity/acme",
				Status: types.WikiPageStatusPublished,
			},
		},
	)
	ch := &types.EmbedChannel{ID: "ch-1", TenantID: 5, AgentID: "agent-1"}

	_, err := svc.EmbedWikiPage(context.Background(), ch, "kb-1", "entity/acme")
	if !errors.Is(err, ErrEmbedWikiPageForbidden) {
		t.Fatalf("EmbedWikiPage() = %v, want ErrEmbedWikiPageForbidden", err)
	}
}

func TestEmbedWikiPageMismatchedKnowledgeBaseNotFound(t *testing.T) {
	svc := newEmbedWikiService(
		&types.CustomAgent{TenantID: 5, Config: types.CustomAgentConfig{KBSelectionMode: "all"}},
		map[string]*types.WikiPage{
			"kb-1/entity/acme": {
				ID: "page-5", TenantID: 5, KnowledgeBaseID: "kb-other", Slug: "entity/acme",
				Status: types.WikiPageStatusPublished,
			},
		},
	)
	ch := &types.EmbedChannel{ID: "ch-1", TenantID: 5, AgentID: "agent-1"}

	_, err := svc.EmbedWikiPage(context.Background(), ch, "kb-1", "entity/acme")
	if !errors.Is(err, ErrEmbedWikiPageNotFound) {
		t.Fatalf("EmbedWikiPage() = %v, want ErrEmbedWikiPageNotFound", err)
	}
}

func TestEmbedWikiPageNotFound(t *testing.T) {
	svc := newEmbedWikiService(
		&types.CustomAgent{TenantID: 5, Config: types.CustomAgentConfig{KBSelectionMode: "all"}},
		map[string]*types.WikiPage{},
	)
	ch := &types.EmbedChannel{ID: "ch-1", TenantID: 5, AgentID: "agent-1"}

	_, err := svc.EmbedWikiPage(context.Background(), ch, "kb-1", "entity/missing")
	if !errors.Is(err, ErrEmbedWikiPageNotFound) {
		t.Fatalf("EmbedWikiPage() = %v, want ErrEmbedWikiPageNotFound", err)
	}
	_, err = svc.EmbedWikiPage(context.Background(), ch, "", "entity/acme")
	if !errors.Is(err, ErrEmbedWikiPageNotFound) {
		t.Fatalf("empty kbID: EmbedWikiPage() = %v, want ErrEmbedWikiPageNotFound", err)
	}
	_, err = svc.EmbedWikiPage(context.Background(), ch, "kb-1", "  ")
	if !errors.Is(err, ErrEmbedWikiPageNotFound) {
		t.Fatalf("blank slug: EmbedWikiPage() = %v, want ErrEmbedWikiPageNotFound", err)
	}
}

func TestEmbedWikiPageHidesUnpublishedPages(t *testing.T) {
	for _, status := range []string{
		types.WikiPageStatusDraft,
		types.WikiPageStatusArchived,
		"",
	} {
		svc := newEmbedWikiService(
			&types.CustomAgent{TenantID: 5, Config: types.CustomAgentConfig{KBSelectionMode: "all"}},
			map[string]*types.WikiPage{
				"kb-1/entity/acme": {
					ID: "page-4", TenantID: 5, KnowledgeBaseID: "kb-1", Slug: "entity/acme",
					Status: status,
				},
			},
		)
		ch := &types.EmbedChannel{ID: "ch-1", TenantID: 5, AgentID: "agent-1"}

		page, err := svc.EmbedWikiPage(context.Background(), ch, "kb-1", "entity/acme")
		if !errors.Is(err, ErrEmbedWikiPageNotFound) {
			t.Fatalf("status %q: EmbedWikiPage() = (%#v, %v), want ErrEmbedWikiPageNotFound", status, page, err)
		}
	}
}

func TestEmbedWikiPagePropagatesLookupErrors(t *testing.T) {
	dbErr := errors.New("database is down")
	svc := &embedChannelService{
		agentService: &stubAgentForEmbed{agent: &types.CustomAgent{
			TenantID: 5,
			Config:   types.CustomAgentConfig{KBSelectionMode: "all"},
		}},
		wikiService: &stubWikiForEmbed{err: dbErr},
	}
	ch := &types.EmbedChannel{ID: "ch-1", TenantID: 5, AgentID: "agent-1"}

	_, err := svc.EmbedWikiPage(context.Background(), ch, "kb-1", "entity/acme")
	if !errors.Is(err, dbErr) {
		t.Fatalf("EmbedWikiPage() = %v, want wrapped %v", err, dbErr)
	}
	if errors.Is(err, ErrEmbedWikiPageNotFound) {
		t.Fatalf("EmbedWikiPage() = %v, must not be translated to ErrEmbedWikiPageNotFound", err)
	}
}
