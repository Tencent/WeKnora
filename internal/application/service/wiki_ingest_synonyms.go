package service

import (
	"context"
	"fmt"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// applyWikiSynonymTitles runs after both discovery passes, once citation handles
// have been resolved and before the final title-to-slug claims.
func applyWikiSynonymTitles(items []extractedItem, titles map[string]string) map[string]string {
	if len(titles) == 0 {
		return nil
	}
	names := make(map[string]string)
	for i := range items {
		item := &items[i]
		if title := titles[types.WikiSynonymKey(item.Name)]; title != "" {
			names[item.Slug] = title
			item.Name = title
		}
	}
	return names
}

func remapWikiSynonymLinks(
	content string, entityNames, conceptNames map[string]string, entities, concepts []extractedItem,
) string {
	if len(entityNames)+len(conceptNames) == 0 {
		return content
	}
	redirects := make(map[string]string)
	for _, group := range []struct {
		names map[string]string
		items []extractedItem
	}{{entityNames, entities}, {conceptNames, concepts}} {
		finalSlugs := make(map[string]string, len(group.items))
		for _, item := range group.items {
			finalSlugs[item.Name] = item.Slug
		}
		for slug, title := range group.names {
			if target := finalSlugs[title]; target != "" && target != slug {
				redirects[slug] = target
			}
		}
	}
	updated, _ := rewriteDeadWikiLinks(content, func(slug, _ string) (string, bool) {
		target, ok := redirects[slug]
		return target, ok
	})
	return updated
}

// NormalizeManualWikiSynonym applies explicit topic names to manual Wiki writes.
// The page slug stays the caller's link identity. A different live page with
// that title must be edited explicitly; a write never merges their bodies.
func NormalizeManualWikiSynonym(
	ctx context.Context, wiki interfaces.WikiPageService, config *types.WikiConfig, page *types.WikiPage,
) error {
	if page.PageType != types.WikiPageTypeEntity && page.PageType != types.WikiPageTypeConcept {
		return nil
	}
	group := config.WikiSynonymGroupForTitle(page.Title)
	if group == nil {
		return nil
	}
	identity := normalizeWikiIdentityTitle(group.Canonical)
	for _, pageType := range []string{page.PageType, otherWikiPageType(page.PageType)} {
		pages, err := wiki.FindPagesByNormalizedTitle(ctx, page.KnowledgeBaseID, pageType, identity)
		if err != nil {
			return fmt.Errorf("find Wiki synonym topic: %w", err)
		}
		for _, existing := range pages {
			if page.ID == "" || existing.Slug != page.Slug {
				return apperrors.NewConflictError("A Wiki page already uses this canonical name").
					WithDetails(existing.Slug)
			}
		}
	}
	page.Title = group.Canonical
	return nil
}
